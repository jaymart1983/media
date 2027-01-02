package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tmdbDefaultBaseURL = "https://api.themoviedb.org/3"
	tmdbImageBaseW500  = "https://image.tmdb.org/t/p/w500"
	tmdbImageBaseW1280 = "https://image.tmdb.org/t/p/w1280"
	tmdbImageBaseW185  = "https://image.tmdb.org/t/p/w185"
)

// Major US streaming providers with canonical TMDB Watch Provider IDs.
var defaultUSStreamingProviders = []StreamingProvider{
	{ID: 8, Slug: "netflix", Name: "Netflix", Color: "#e50914"},
	{ID: 9, Slug: "prime", Name: "Prime Video", Color: "#00a8e1"},
	{ID: 337, Slug: "disney-plus", Name: "Disney+", Color: "#113ccf"},
	{ID: 15, Slug: "hulu", Name: "Hulu", Color: "#1ce783"},
	{ID: 1899, Slug: "max", Name: "Max", Color: "#002be7"},
	{ID: 520, Slug: "discovery-plus", Name: "Discovery+", Color: "#0077c8"},
	{ID: 350, Slug: "apple-tv-plus", Name: "Apple TV+", Color: "#7c3aed"},
	{ID: 386, Slug: "peacock", Name: "Peacock", Color: "#eab308"},
	{ID: 531, Slug: "paramount-plus", Name: "Paramount+", Color: "#0064ff"},
}

type cacheEntry struct {
	expiresAt time.Time
	payload   []byte
}

// TMDBProvider implements CatalogProvider using TMDB v3 REST API.
type TMDBProvider struct {
	resolver   *SettingsResolver
	httpClient *http.Client
	baseURL    string

	mu    sync.RWMutex
	cache map[string]cacheEntry
}

// NewTMDBProvider creates a TMDB catalog provider.
func NewTMDBProvider(resolver *SettingsResolver, httpClient *http.Client) *TMDBProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 12 * time.Second}
	}
	return &TMDBProvider{
		resolver:   resolver,
		httpClient: httpClient,
		baseURL:    tmdbDefaultBaseURL,
		cache:      make(map[string]cacheEntry),
	}
}

// SetBaseURL overrides the TMDB base URL (used in unit tests).
func (p *TMDBProvider) SetBaseURL(u string) {
	p.baseURL = strings.TrimRight(u, "/")
}

func (p *TMDBProvider) Name() string { return "tmdb" }

func (p *TMDBProvider) Configured(ctx context.Context) bool {
	return p.resolver.Resolve(ctx).TMDBAPIKey != ""
}

func (p *TMDBProvider) Providers(_ context.Context) []StreamingProvider {
	out := make([]StreamingProvider, len(defaultUSStreamingProviders))
	copy(out, defaultUSStreamingProviders)
	return out
}

// isTMDBBearerToken returns true when the configured credential is a TMDB v4 JWT Read Access Token
// (contains '.' or exceeds 64 characters), so we authenticate via Authorization: Bearer instead of ?api_key=.
func isTMDBBearerToken(token string) bool {
	t := strings.TrimSpace(token)
	return strings.Contains(t, ".") || len(t) > 64
}

func (p *TMDBProvider) doGet(ctx context.Context, path string, params url.Values, ttl time.Duration) ([]byte, error) {
	cfg := p.resolver.Resolve(ctx)
	token := strings.TrimSpace(cfg.TMDBAPIKey)
	if token == "" {
		return nil, fmt.Errorf("TMDB API key not configured")
	}
	if params == nil {
		params = url.Values{}
	}
	cacheKey := path + "?" + params.Encode()
	if ttl > 0 {
		p.mu.RLock()
		if ent, ok := p.cache[cacheKey]; ok && time.Now().Before(ent.expiresAt) {
			p.mu.RUnlock()
			return ent.payload, nil
		}
		p.mu.RUnlock()
	}

	reqParams := url.Values{}
	for k, vals := range params {
		for _, v := range vals {
			reqParams.Add(k, v)
		}
	}
	useBearer := isTMDBBearerToken(token)
	if !useBearer {
		reqParams.Set("api_key", token)
	}
	endpoint := p.baseURL + path
	if encoded := reqParams.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if useBearer {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("tmdb HTTP %d on %s", resp.StatusCode, path)
	}
	var raw json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	if ttl > 0 {
		p.mu.Lock()
		p.cache[cacheKey] = cacheEntry{expiresAt: time.Now().Add(ttl), payload: raw}
		p.mu.Unlock()
	}
	return raw, nil
}

type tmdbListResponse struct {
	Page         int            `json:"page"`
	TotalPages   int            `json:"total_pages"`
	TotalResults int            `json:"total_results"`
	Results      []tmdbRawEntry `json:"results"`
}

type tmdbRawEntry struct {
	ID               int      `json:"id"`
	MediaType        string   `json:"media_type"`
	Title            string   `json:"title"`
	Name             string   `json:"name"`
	ReleaseDate      string   `json:"release_date"`
	FirstAirDate     string   `json:"first_air_date"`
	Overview         string   `json:"overview"`
	PosterPath       string   `json:"poster_path"`
	BackdropPath     string   `json:"backdrop_path"`
	VoteAverage      float64  `json:"vote_average"`
	VoteCount        int      `json:"vote_count"`
	Popularity       float64  `json:"popularity"`
	GenreIDs         []int    `json:"genre_ids"`
	OriginalLanguage string   `json:"original_language"`
	OriginCountry    []string `json:"origin_country"`
}

func (e tmdbRawEntry) toDiscoverItem(fallbackType string) DiscoverItem {
	mt := e.MediaType
	if mt == "" {
		mt = fallbackType
	}
	title := e.Title
	if title == "" {
		title = e.Name
	}
	date := e.ReleaseDate
	if date == "" {
		date = e.FirstAirDate
	}
	year := 0
	if len(date) >= 4 {
		year, _ = strconv.Atoi(date[:4])
	}
	poster := ""
	if e.PosterPath != "" {
		poster = tmdbImageBaseW500 + e.PosterPath
	}
	backdrop := ""
	if e.BackdropPath != "" {
		backdrop = tmdbImageBaseW1280 + e.BackdropPath
	}
	return DiscoverItem{
		TMDBID:           e.ID,
		MediaType:        mt,
		Title:            title,
		Year:             year,
		ReleaseDate:      date,
		Overview:         e.Overview,
		PosterURL:        poster,
		BackdropURL:      backdrop,
		VoteAverage:      e.VoteAverage,
		VoteCount:        e.VoteCount,
		Popularity:       e.Popularity,
		OriginalLanguage: e.OriginalLanguage,
		OriginCountry:    e.OriginCountry,
		GenreIDs:         e.GenreIDs,
		LocalStatus:      LocalStatusNotInLibrary,
	}
}

// tmdbGenreParamForMediaType translates movie<->TV TMDB genre IDs that differ
// (Action/Adventure <-> 10759, Sci-Fi/Fantasy <-> 10765, War <-> 10768) so
// Discover genre rows work seamlessly across All, Movies, and TV.
func tmdbGenreParamForMediaType(genreID int, mt string) string {
	if mt == "tv" {
		switch genreID {
		case 28, 12:
			return "10759"
		case 878, 14:
			return "10765"
		case 10752:
			return "10768"
		}
	} else if mt == "movie" {
		switch genreID {
		case 10759:
			return "28|12"
		case 10765:
			return "878|14"
		case 10768:
			return "10752"
		}
	}
	return strconv.Itoa(genreID)
}

func (p *TMDBProvider) Discover(ctx context.Context, req DiscoverQuery) (*DiscoverResult, error) {
	cfg := p.resolver.Resolve(ctx)
	region := strings.ToUpper(strings.TrimSpace(req.Region))
	if region == "" {
		region = cfg.TMDBRegion
	}
	if region == "" {
		region = "US"
	}
	page := req.Page
	if page < 1 {
		page = 1
	}
	section := strings.ToLower(strings.TrimSpace(req.Section))
	if section == "" {
		section = "trending"
	}

	if cfg.TMDBAPIKey == "" {
		return &DiscoverResult{
			Section:    section,
			Region:     region,
			Page:       page,
			Configured: false,
			Notice:     "Add your TMDB API key in Settings -> Integrations (or TMDB_API_KEY env var) to browse streaming platforms.",
			Items:      []DiscoverItem{},
		}, nil
	}

	if strings.TrimSpace(req.Query) != "" {
		return p.Search(ctx, req.Query, req.MediaType, page)
	}

	allProviderIDs := make([]string, 0, len(defaultUSStreamingProviders))
	for _, sp := range defaultUSStreamingProviders {
		allProviderIDs = append(allProviderIDs, strconv.Itoa(sp.ID))
	}
	providerFilter := strings.Join(allProviderIDs, "|")
	if req.ProviderID > 0 {
		providerFilter = strconv.Itoa(req.ProviderID)
	}

	params := url.Values{}
	params.Set("page", strconv.Itoa(page))
	params.Set("language", "en-US")

	// Current vs Future & Curated Sectioned Discover (supports all/movie/tv + region/language/major-budget filters)
	releaseFilter := strings.ToLower(strings.TrimSpace(req.ReleaseFilter))
	origLang := strings.ToLower(strings.TrimSpace(req.OrigLanguage))
	originCountry := strings.ToUpper(strings.TrimSpace(req.OriginCountry))
	if originCountry == "" && region != "" && region != "ALL" && req.MajorOnly {
		originCountry = region
	}
	isGlobalRegion := region == "ALL"
	tmdbRegion := region
	if isGlobalRegion {
		tmdbRegion = "US"
	}

	// Curated Trending section (supports orig_lang filtering + US/English major boost)
	if section == "trending" && req.ProviderID == 0 && req.GenreID == 0 && releaseFilter != "future" {
		reqMT := strings.ToLower(strings.TrimSpace(req.MediaType))
		endpoint := "/trending/all/week"
		fallbackType := "movie"
		if reqMT == "movie" {
			endpoint = "/trending/movie/week"
			fallbackType = "movie"
		} else if reqMT == "tv" {
			endpoint = "/trending/tv/week"
			fallbackType = "tv"
		}
		raw, err := p.doGet(ctx, endpoint, params, 10*time.Minute)
		if err != nil {
			return nil, err
		}
		var parsed tmdbListResponse
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, err
		}
		preferred := make([]DiscoverItem, 0, len(parsed.Results))
		secondary := make([]DiscoverItem, 0, len(parsed.Results))
		for _, r := range parsed.Results {
			if r.MediaType == "person" {
				continue
			}
			item := r.toDiscoverItem(fallbackType)
			langMatch := origLang == "" || origLang == "all" || strings.EqualFold(r.OriginalLanguage, origLang)
			if langMatch && (!req.MajorOnly || r.VoteCount >= 20 || r.Popularity >= 40) {
				preferred = append(preferred, item)
			} else if origLang == "" || origLang == "all" {
				secondary = append(secondary, item)
			}
		}
		items := append(preferred, secondary...)
		return &DiscoverResult{
			Section:      "trending",
			Region:       region,
			Page:         parsed.Page,
			TotalPages:   parsed.TotalPages,
			TotalResults: parsed.TotalResults,
			Configured:   true,
			Items:        items,
		}, nil
	}

	// Curated Discover queries: current, future, popular, recent, upcoming
	if releaseFilter == "current" || releaseFilter == "future" || section == "popular" || section == "recent" || section == "upcoming" {
		now := time.Now().UTC()
		today := now.Format("2006-01-02")
		recentCutoff := now.AddDate(0, 0, -120).Format("2006-01-02")
		tomorrow := now.AddDate(0, 0, 1).Format("2006-01-02")
		futureHorizon := now.AddDate(1, 0, 0).Format("2006-01-02")

		effectiveRelease := releaseFilter
		if section == "upcoming" {
			effectiveRelease = "future"
		} else if effectiveRelease == "" {
			effectiveRelease = "current"
		}

		fetchKind := func(mt string) (*tmdbListResponse, []DiscoverItem, error) {
			qp := url.Values{}
			qp.Set("page", strconv.Itoa(page))
			qp.Set("language", "en-US")
			if !isGlobalRegion && mt == "movie" {
				qp.Set("region", tmdbRegion)
			}
			if origLang != "" && origLang != "all" {
				qp.Set("with_original_language", origLang)
			}
			if originCountry != "" && originCountry != "ALL" {
				qp.Set("with_origin_country", originCountry)
			}
			if req.ProviderID > 0 {
				qp.Set("watch_region", tmdbRegion)
				qp.Set("with_watch_providers", strconv.Itoa(req.ProviderID))
				qp.Set("with_watch_monetization_types", "flatrate")
			} else if len(req.ProviderIDs) > 0 && effectiveRelease != "future" {
				// Enforce configured Streaming Sources from the Non-Library Catalog Flow!
				parts := make([]string, 0, len(req.ProviderIDs))
				for _, pid := range req.ProviderIDs {
					if pid > 0 {
						parts = append(parts, strconv.Itoa(pid))
					}
				}
				if len(parts) > 0 {
					qp.Set("watch_region", tmdbRegion)
					qp.Set("with_watch_providers", strings.Join(parts, "|"))
					qp.Set("with_watch_monetization_types", "flatrate")
				}
			}
			if req.GenreID > 0 {
				qp.Set("with_genres", tmdbGenreParamForMediaType(req.GenreID, mt))
			}
			qp.Set("sort_by", "popularity.desc")

			if effectiveRelease == "future" {
				if mt == "movie" {
					qp.Set("primary_release_date.gte", tomorrow)
					qp.Set("primary_release_date.lte", futureHorizon)
				} else {
					qp.Set("first_air_date.gte", tomorrow)
					qp.Set("first_air_date.lte", futureHorizon)
				}
			} else if section == "recent" {
				if mt == "movie" {
					qp.Set("primary_release_date.gte", recentCutoff)
					qp.Set("primary_release_date.lte", today)
					if req.MajorOnly {
						qp.Set("vote_count.gte", "35")
					} else {
						qp.Set("vote_count.gte", "10")
					}
				} else {
					qp.Set("first_air_date.gte", recentCutoff)
					qp.Set("first_air_date.lte", today)
					if req.MajorOnly {
						qp.Set("vote_count.gte", "15")
					} else {
						qp.Set("vote_count.gte", "5")
					}
				}
			} else {
				// Popular or Current browse/genre
				if mt == "movie" {
					qp.Set("primary_release_date.lte", today)
					if req.MajorOnly {
						qp.Set("vote_count.gte", "80")
					} else {
						qp.Set("vote_count.gte", "15")
					}
				} else {
					qp.Set("first_air_date.lte", today)
					if req.MajorOnly {
						qp.Set("vote_count.gte", "30")
					} else {
						qp.Set("vote_count.gte", "10")
					}
				}
			}
			raw, err := p.doGet(ctx, "/discover/"+mt, qp, 10*time.Minute)
			if err != nil {
				return nil, nil, err
			}
			var parsed tmdbListResponse
			if err := json.Unmarshal(raw, &parsed); err != nil {
				return nil, nil, err
			}
			items := make([]DiscoverItem, 0, len(parsed.Results))
			for _, r := range parsed.Results {
				items = append(items, r.toDiscoverItem(mt))
			}

			// When Cinema (Theatrical) is enabled alongside Streaming Providers on current movies (page 1),
			// merge US in-theaters titles so Discover shows configured streaming apps + US Cinema!
			if mt == "movie" && req.IncludeCinema && req.ProviderID == 0 && len(req.ProviderIDs) > 0 && effectiveRelease != "future" && page == 1 {
				cinQP := url.Values{}
				cinQP.Set("page", "1")
				cinQP.Set("language", "en-US")
				cinQP.Set("region", tmdbRegion)
				if origLang != "" && origLang != "all" {
					cinQP.Set("with_original_language", origLang)
				}
				if req.GenreID > 0 {
					cinQP.Set("with_genres", tmdbGenreParamForMediaType(req.GenreID, "movie"))
				}
				cinQP.Set("with_release_type", "3|2")
				cinQP.Set("primary_release_date.gte", now.AddDate(0, 0, -75).Format("2006-01-02"))
				cinQP.Set("primary_release_date.lte", today)
				cinQP.Set("vote_count.gte", "35")
				cinQP.Set("sort_by", "popularity.desc")
				if cinRaw, cinErr := p.doGet(ctx, "/discover/movie", cinQP, 15*time.Minute); cinErr == nil {
					var cinParsed tmdbListResponse
					if json.Unmarshal(cinRaw, &cinParsed) == nil {
						seen := make(map[int]bool, len(items))
						for _, it := range items {
							seen[it.TMDBID] = true
						}
						for _, r := range cinParsed.Results {
							if !seen[r.ID] {
								seen[r.ID] = true
								items = append(items, r.toDiscoverItem("movie"))
							}
						}
					}
				}
			}
			return &parsed, items, nil
		}

		reqMT := strings.ToLower(strings.TrimSpace(req.MediaType))
		if reqMT == "all" {
			var (
				mParsed, tParsed *tmdbListResponse
				mItems, tItems   []DiscoverItem
				mErr, tErr       error
				wg               sync.WaitGroup
			)
			wg.Add(2)
			go func() {
				defer wg.Done()
				mParsed, mItems, mErr = fetchKind("movie")
			}()
			go func() {
				defer wg.Done()
				tParsed, tItems, tErr = fetchKind("tv")
			}()
			wg.Wait()
			if mErr != nil && tErr != nil {
				return nil, mErr
			}
			merged := make([]DiscoverItem, 0, len(mItems)+len(tItems))
			merged = append(merged, mItems...)
			merged = append(merged, tItems...)
			for i := 0; i < len(merged); i++ {
				for j := i + 1; j < len(merged); j++ {
					if merged[j].Popularity > merged[i].Popularity {
						merged[i], merged[j] = merged[j], merged[i]
					}
				}
			}
			totalPages := 1
			totalResults := len(merged)
			if mParsed != nil {
				totalPages = mParsed.TotalPages
				totalResults = mParsed.TotalResults
			}
			if tParsed != nil {
				if tParsed.TotalPages > totalPages {
					totalPages = tParsed.TotalPages
				}
				totalResults += tParsed.TotalResults
			}
			return &DiscoverResult{
				Section:      effectiveRelease,
				Region:       region,
				Page:         page,
				TotalPages:   totalPages,
				TotalResults: totalResults,
				Configured:   true,
				Items:        merged,
			}, nil
		}

		mediaType := "movie"
		if section == "tv" || reqMT == "tv" {
			mediaType = "tv"
		}
		parsed, items, err := fetchKind(mediaType)
		if err != nil {
			return nil, err
		}
		return &DiscoverResult{
			Section:      effectiveRelease,
			Region:       region,
			Page:         parsed.Page,
			TotalPages:   parsed.TotalPages,
			TotalResults: parsed.TotalResults,
			Configured:   true,
			Items:        items,
		}, nil
	}

	// Blockbuster Watchlist Discovery: upcoming/theatrical major releases cross-referenced natively against local library.
	if section == "blockbusters" {
		now := time.Now().UTC()
		params.Set("region", region)
		params.Set("sort_by", "popularity.desc")
		params.Set("with_release_type", "2|3")
		params.Set("primary_release_date.gte", now.AddDate(0, 0, -21).Format("2006-01-02"))
		params.Set("primary_release_date.lte", now.AddDate(0, 5, 0).Format("2006-01-02"))
		params.Set("vote_count.gte", "10")
		if req.GenreID > 0 {
			params.Set("with_genres", strconv.Itoa(req.GenreID))
		}
		raw, err := p.doGet(ctx, "/discover/movie", params, 15*time.Minute)
		if err != nil {
			return nil, err
		}
		var parsed tmdbListResponse
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, err
		}
		items := make([]DiscoverItem, 0, len(parsed.Results))
		for _, r := range parsed.Results {
			items = append(items, r.toDiscoverItem("movie"))
		}
		return &DiscoverResult{
			Section:      "blockbusters",
			Region:       region,
			Page:         parsed.Page,
			TotalPages:   parsed.TotalPages,
			TotalResults: parsed.TotalResults,
			Configured:   true,
			Items:        items,
		}, nil
	}

	// When a specific provider or genre is chosen on trending/new, use /discover endpoint.
	if section == "trending" && req.ProviderID == 0 && req.GenreID == 0 {
		endpoint := "/trending/all/week"
		fallbackType := "movie"
		if req.MediaType == "movie" {
			endpoint = "/trending/movie/week"
			fallbackType = "movie"
		} else if req.MediaType == "tv" {
			endpoint = "/trending/tv/week"
			fallbackType = "tv"
		}
		raw, err := p.doGet(ctx, endpoint, params, 10*time.Minute)
		if err != nil {
			return nil, err
		}
		var parsed tmdbListResponse
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, err
		}
		items := make([]DiscoverItem, 0, len(parsed.Results))
		for _, r := range parsed.Results {
			if r.MediaType == "person" {
				continue
			}
			items = append(items, r.toDiscoverItem(fallbackType))
		}
		return &DiscoverResult{
			Section:      section,
			Region:       region,
			Page:         parsed.Page,
			TotalPages:   parsed.TotalPages,
			TotalResults: parsed.TotalResults,
			Configured:   true,
			Items:        items,
		}, nil
	}

	mediaType := "movie"
	if section == "tv" || req.MediaType == "tv" {
		mediaType = "tv"
	}
	params.Set("watch_region", region)
	params.Set("with_watch_providers", providerFilter)
	params.Set("with_watch_monetization_types", "flatrate")
	if req.GenreID > 0 {
		params.Set("with_genres", strconv.Itoa(req.GenreID))
	}
	if section == "new" {
		cutoff := time.Now().UTC().AddDate(0, -4, 0).Format("2006-01-02")
		if mediaType == "movie" {
			params.Set("sort_by", "primary_release_date.desc")
			params.Set("primary_release_date.gte", cutoff)
			params.Set("vote_count.gte", "20")
		} else {
			params.Set("sort_by", "first_air_date.desc")
			params.Set("first_air_date.gte", cutoff)
			params.Set("vote_count.gte", "15")
		}
	} else {
		params.Set("sort_by", "popularity.desc")
	}

	endpoint := "/discover/" + mediaType
	raw, err := p.doGet(ctx, endpoint, params, 10*time.Minute)
	if err != nil {
		return nil, err
	}
	var parsed tmdbListResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	items := make([]DiscoverItem, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		items = append(items, r.toDiscoverItem(mediaType))
	}
	return &DiscoverResult{
		Section:      section,
		Region:       region,
		Page:         parsed.Page,
		TotalPages:   parsed.TotalPages,
		TotalResults: parsed.TotalResults,
		Configured:   true,
		Items:        items,
	}, nil
}

func (p *TMDBProvider) Search(ctx context.Context, query string, mediaType string, page int) (*DiscoverResult, error) {
	cfg := p.resolver.Resolve(ctx)
	if cfg.TMDBAPIKey == "" {
		return &DiscoverResult{Section: "search", Region: cfg.TMDBRegion, Page: 1, Configured: false, Items: []DiscoverItem{}}, nil
	}
	if page < 1 {
		page = 1
	}
	params := url.Values{}
	params.Set("query", strings.TrimSpace(query))
	params.Set("page", strconv.Itoa(page))
	params.Set("include_adult", "false")
	params.Set("language", "en-US")

	endpoint := "/search/multi"
	fallbackType := "movie"
	if mediaType == "movie" {
		endpoint = "/search/movie"
		fallbackType = "movie"
	} else if mediaType == "tv" {
		endpoint = "/search/tv"
		fallbackType = "tv"
	}
	raw, err := p.doGet(ctx, endpoint, params, 3*time.Minute)
	if err != nil {
		return nil, err
	}
	var parsed tmdbListResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	items := make([]DiscoverItem, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		if r.MediaType == "person" {
			continue
		}
		items = append(items, r.toDiscoverItem(fallbackType))
	}
	return &DiscoverResult{
		Section:      "search",
		Region:       cfg.TMDBRegion,
		Page:         parsed.Page,
		TotalPages:   parsed.TotalPages,
		TotalResults: parsed.TotalResults,
		Configured:   true,
		Items:        items,
	}, nil
}

func (p *TMDBProvider) Details(ctx context.Context, mediaType string, tmdbID int) (*TitleDetails, error) {
	cfg := p.resolver.Resolve(ctx)
	region := cfg.TMDBRegion
	if region == "" {
		region = "US"
	}
	if mediaType != "tv" {
		mediaType = "movie"
	}
	params := url.Values{}
	if mediaType == "tv" {
		params.Set("append_to_response", "credits,watch/providers,external_ids,videos,similar,recommendations,content_ratings")
	} else {
		params.Set("append_to_response", "credits,watch/providers,external_ids,videos,similar,recommendations,release_dates")
	}
	params.Set("language", "en-US")
	raw, err := p.doGet(ctx, fmt.Sprintf("/%s/%d", mediaType, tmdbID), params, 15*time.Minute)
	if err != nil {
		return nil, err
	}

	var parsed struct {
		ID               int     `json:"id"`
		Title            string  `json:"title"`
		Name             string  `json:"name"`
		Tagline          string  `json:"tagline"`
		Overview         string  `json:"overview"`
		ReleaseDate      string  `json:"release_date"`
		FirstAirDate     string  `json:"first_air_date"`
		PosterPath       string  `json:"poster_path"`
		BackdropPath     string  `json:"backdrop_path"`
		VoteAverage      float64 `json:"vote_average"`
		Runtime          int     `json:"runtime"`
		EpisodeRunTime   []int   `json:"episode_run_time"`
		NumberOfSeasons  int     `json:"number_of_seasons"`
		NumberOfEpisodes int     `json:"number_of_episodes"`
		Status           string  `json:"status"`
		Genres           []Genre `json:"genres"`
		BelongsToCollection *struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"belongs_to_collection"`
		ReleaseDates struct {
			Results []struct {
				ISO31661     string `json:"iso_3166_1"`
				ReleaseDates []struct {
					Certification string `json:"certification"`
					Type          int    `json:"type"`
				} `json:"release_dates"`
			} `json:"results"`
		} `json:"release_dates"`
		ContentRatings struct {
			Results []struct {
				ISO31661 string `json:"iso_3166_1"`
				Rating   string `json:"rating"`
			} `json:"results"`
		} `json:"content_ratings"`
		CreatedBy        []struct {
			Name string `json:"name"`
		} `json:"created_by"`
		ExternalIDs      struct {
			IMDBID string `json:"imdb_id"`
			TVDBID int    `json:"tvdb_id"`
		} `json:"external_ids"`
		Credits struct {
			Cast []struct {
				ID          int    `json:"id"`
				Name        string `json:"name"`
				Character   string `json:"character"`
				ProfilePath string `json:"profile_path"`
			} `json:"cast"`
			Crew []struct {
				Name string `json:"name"`
				Job  string `json:"job"`
			} `json:"crew"`
		} `json:"credits"`
		Similar struct {
			Results []tmdbRawEntry `json:"results"`
		} `json:"similar"`
		Recommendations struct {
			Results []tmdbRawEntry `json:"results"`
		} `json:"recommendations"`
		WatchProviders struct {
			Results map[string]struct {
				Flatrate []struct {
					ProviderID   int    `json:"provider_id"`
					ProviderName string `json:"provider_name"`
					LogoPath     string `json:"logo_path"`
				} `json:"flatrate"`
				Free []struct {
					ProviderID   int    `json:"provider_id"`
					ProviderName string `json:"provider_name"`
					LogoPath     string `json:"logo_path"`
				} `json:"free"`
				Rent []struct {
					ProviderID   int    `json:"provider_id"`
					ProviderName string `json:"provider_name"`
					LogoPath     string `json:"logo_path"`
				} `json:"rent"`
			} `json:"results"`
		} `json:"watch/providers"`
		Videos struct {
			Results []struct {
				Key      string `json:"key"`
				Name     string `json:"name"`
				Site     string `json:"site"`
				Type     string `json:"type"`
				Official bool   `json:"official"`
			} `json:"results"`
		} `json:"videos"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}

	title := parsed.Title
	if title == "" {
		title = parsed.Name
	}
	date := parsed.ReleaseDate
	if date == "" {
		date = parsed.FirstAirDate
	}
	year := 0
	if len(date) >= 4 {
		year, _ = strconv.Atoi(date[:4])
	}
	runtime := parsed.Runtime
	if runtime == 0 && len(parsed.EpisodeRunTime) > 0 {
		runtime = parsed.EpisodeRunTime[0]
	}

	cast := make([]CastMember, 0, 10)
	for i, c := range parsed.Credits.Cast {
		if i >= 10 {
			break
		}
		prof := ""
		if c.ProfilePath != "" {
			prof = tmdbImageBaseW185 + c.ProfilePath
		}
		cast = append(cast, CastMember{ID: c.ID, Name: c.Name, Character: c.Character, ProfileURL: prof})
	}

	director := ""
	if mediaType == "tv" && len(parsed.CreatedBy) > 0 {
		names := make([]string, 0, 2)
		for i, cb := range parsed.CreatedBy {
			if i >= 2 || strings.TrimSpace(cb.Name) == "" {
				break
			}
			names = append(names, strings.TrimSpace(cb.Name))
		}
		director = strings.Join(names, ", ")
	} else {
		for _, cr := range parsed.Credits.Crew {
			if strings.EqualFold(cr.Job, "Director") && strings.TrimSpace(cr.Name) != "" {
				director = strings.TrimSpace(cr.Name)
				break
			}
		}
	}

	similar := make([]DiscoverItem, 0, 12)
	seenSim := map[int]bool{parsed.ID: true}
	appendSim := func(entries []tmdbRawEntry) {
		for _, e := range entries {
			if len(similar) >= 12 {
				return
			}
			if e.ID <= 0 || seenSim[e.ID] {
				continue
			}
			seenSim[e.ID] = true
			similar = append(similar, e.toDiscoverItem(mediaType))
		}
	}
	appendSim(parsed.Recommendations.Results)
	appendSim(parsed.Similar.Results)

	providers := make([]WatchProviderBadge, 0)
	if reg, ok := parsed.WatchProviders.Results[region]; ok {
		for _, wp := range reg.Flatrate {
			logo := ""
			if wp.LogoPath != "" {
				logo = tmdbImageBaseW185 + wp.LogoPath
			}
			providers = append(providers, WatchProviderBadge{ID: wp.ProviderID, Name: wp.ProviderName, LogoURL: logo, Category: "flatrate"})
		}
		for _, wp := range reg.Free {
			logo := ""
			if wp.LogoPath != "" {
				logo = tmdbImageBaseW185 + wp.LogoPath
			}
			providers = append(providers, WatchProviderBadge{ID: wp.ProviderID, Name: wp.ProviderName, LogoURL: logo, Category: "free"})
		}
		for _, wp := range reg.Rent {
			logo := ""
			if wp.LogoPath != "" {
				logo = tmdbImageBaseW185 + wp.LogoPath
			}
			providers = append(providers, WatchProviderBadge{ID: wp.ProviderID, Name: wp.ProviderName, LogoURL: logo, Category: "rent"})
		}
	}

	// Pick best official YouTube Trailer (fallback to Teaser) for privacy-enhanced youtube-nocookie.com embed.
	trailerKey, trailerName, trailerEmbed := "", "", ""
	bestScore := -1
	for _, v := range parsed.Videos.Results {
		if !strings.EqualFold(v.Site, "YouTube") || strings.TrimSpace(v.Key) == "" {
			continue
		}
		score := 0
		if strings.EqualFold(v.Type, "Trailer") {
			score += 10
		} else if strings.EqualFold(v.Type, "Teaser") {
			score += 5
		} else {
			score += 1
		}
		if v.Official {
			score += 4
		}
		if score > bestScore {
			bestScore = score
			trailerKey = strings.TrimSpace(v.Key)
			trailerName = strings.TrimSpace(v.Name)
		}
	}
	if trailerKey != "" {
		trailerEmbed = "https://www.youtube-nocookie.com/embed/" + url.PathEscape(trailerKey) + "?rel=0&modestbranding=1"
	}

	poster := ""
	if parsed.PosterPath != "" {
		poster = tmdbImageBaseW500 + parsed.PosterPath
	}
	backdrop := ""
	if parsed.BackdropPath != "" {
		backdrop = tmdbImageBaseW1280 + parsed.BackdropPath
	}
	certification := ""
	if mediaType == "tv" {
		for _, cr := range parsed.ContentRatings.Results {
			if strings.EqualFold(cr.ISO31661, region) && strings.TrimSpace(cr.Rating) != "" {
				certification = strings.ToUpper(strings.TrimSpace(cr.Rating))
				break
			}
		}
		if certification == "" {
			for _, cr := range parsed.ContentRatings.Results {
				if strings.EqualFold(cr.ISO31661, "US") && strings.TrimSpace(cr.Rating) != "" {
					certification = strings.ToUpper(strings.TrimSpace(cr.Rating))
					break
				}
			}
		}
		if certification == "" {
			for _, cr := range parsed.ContentRatings.Results {
				if strings.TrimSpace(cr.Rating) != "" {
					certification = strings.ToUpper(strings.TrimSpace(cr.Rating))
					break
				}
			}
		}
	} else {
		pickCert := func(country string) string {
			for _, rd := range parsed.ReleaseDates.Results {
				if !strings.EqualFold(rd.ISO31661, country) {
					continue
				}
				for _, entry := range rd.ReleaseDates {
					if c := strings.ToUpper(strings.TrimSpace(entry.Certification)); c != "" {
						return c
					}
				}
			}
			return ""
		}
		certification = pickCert(region)
		if certification == "" && !strings.EqualFold(region, "US") {
			certification = pickCert("US")
		}
	}
	collectionID := 0
	collectionName := ""
	if parsed.BelongsToCollection != nil {
		collectionID = parsed.BelongsToCollection.ID
		collectionName = strings.TrimSpace(parsed.BelongsToCollection.Name)
	}
	det := &TitleDetails{
		TMDBID:          parsed.ID,
		MediaType:       mediaType,
		Title:           title,
		Tagline:         parsed.Tagline,
		Year:            year,
		ReleaseDate:     date,
		Overview:        parsed.Overview,
		PosterURL:       poster,
		BackdropURL:     backdrop,
		VoteAverage:     parsed.VoteAverage,
		RuntimeMinutes:  runtime,
		SeasonCount:     parsed.NumberOfSeasons,
		EpisodeCount:    parsed.NumberOfEpisodes,
		Status:          parsed.Status,
		IMDBID:          parsed.ExternalIDs.IMDBID,
		TVDBID:          parsed.ExternalIDs.TVDBID,
		Genres:          parsed.Genres,
		Certification:   certification,
		CollectionID:    collectionID,
		CollectionName:  collectionName,
		Director:        director,
		Cast:            cast,
		Similar:         similar,
		WatchProviders:  providers,
		LocalStatus:     LocalStatusNotInLibrary,
		TrailerKey:      trailerKey,
		TrailerName:     trailerName,
		TrailerEmbedURL: trailerEmbed,
	}
	det.AvailabilityLabel = computeAvailabilityLabel(det)
	return det, nil
}

// CollectionParts returns ordered TMDB movie IDs belonging to a TMDB movie collection
// sorted chronologically by release_date.
func (p *TMDBProvider) CollectionParts(ctx context.Context, collectionID int) ([]int, string, error) {
	if collectionID <= 0 || !p.Configured(ctx) {
		return nil, "", nil
	}
	params := url.Values{}
	params.Set("language", "en-US")
	raw, err := p.doGet(ctx, fmt.Sprintf("/collection/%d", collectionID), params, 24*time.Hour)
	if err != nil {
		return nil, "", err
	}
	var parsed struct {
		Name  string `json:"name"`
		Parts []struct {
			ID          int    `json:"id"`
			ReleaseDate string `json:"release_date"`
		} `json:"parts"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, "", err
	}
	sort.SliceStable(parsed.Parts, func(i, j int) bool {
		a, b := strings.TrimSpace(parsed.Parts[i].ReleaseDate), strings.TrimSpace(parsed.Parts[j].ReleaseDate)
		if a == "" && b != "" {
			return false
		}
		if a != "" && b == "" {
			return true
		}
		return a < b
	})
	ids := make([]int, 0, len(parsed.Parts))
	for _, part := range parsed.Parts {
		if part.ID > 0 {
			ids = append(ids, part.ID)
		}
	}
	return ids, strings.TrimSpace(parsed.Name), nil
}

// computeAvailabilityLabel summarizes streaming availability (or "Cinema Only" / "Coming Soon" / "Rent / Buy")
// so every title clearly displays where it can be watched outside the local library.
func computeAvailabilityLabel(det *TitleDetails) string {
	if det == nil {
		return ""
	}
	var flat []string
	var rent []string
	seen := make(map[string]bool)
	for _, wp := range det.WatchProviders {
		name := strings.TrimSpace(wp.Name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		if wp.Category == "flatrate" || wp.Category == "free" || wp.Category == "ads" {
			seen[strings.ToLower(name)] = true
			flat = append(flat, name)
		} else if wp.Category == "rent" || wp.Category == "buy" {
			rent = append(rent, name)
		}
	}
	if len(flat) > 0 {
		if len(flat) > 2 {
			return strings.Join(flat[:2], " · ")
		}
		return strings.Join(flat, " · ")
	}

	now := time.Now().UTC()
	if det.ReleaseDate != "" {
		if rd, err := time.Parse("2006-01-02", det.ReleaseDate); err == nil {
			if rd.After(now.AddDate(0, 0, 1)) {
				if det.MediaType == "movie" {
					return "Coming to Cinemas"
				}
				return "Coming Soon"
			}
			if det.MediaType == "movie" && now.Sub(rd) <= 120*24*time.Hour && len(rent) == 0 {
				return "Cinema Only"
			}
		}
	}
	st := strings.ToLower(strings.TrimSpace(det.Status))
	if st == "planned" || st == "in production" || st == "post production" || st == "rumored" {
		if det.MediaType == "movie" {
			return "Coming to Cinemas"
		}
		return "Coming Soon"
	}
	if len(rent) > 0 {
		return "Rent / Buy"
	}
	if det.MediaType == "movie" {
		return "Cinema Only"
	}
	return "Broadcast / TV"
}

func (p *TMDBProvider) Genres(ctx context.Context, mediaType string) ([]Genre, error) {
	if !p.Configured(ctx) {
		return []Genre{}, nil
	}
	if mediaType != "tv" {
		mediaType = "movie"
	}
	raw, err := p.doGet(ctx, "/genre/"+mediaType+"/list", url.Values{"language": {"en-US"}}, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Genres []Genre `json:"genres"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	return parsed.Genres, nil
}

// PersonCreditsProvider is an optional extension implemented by TMDBProvider to fetch actor filmographies.
type PersonCreditsProvider interface {
	PersonCredits(ctx context.Context, personID int, name string) (*PersonCreditsResult, error)
}

// PersonCredits resolves an actor (by TMDB person ID or name search) and returns their combined movie/TV credits.
func (p *TMDBProvider) PersonCredits(ctx context.Context, personID int, name string) (*PersonCreditsResult, error) {
	if !p.Configured(ctx) {
		return &PersonCreditsResult{
			Person: PersonProfile{ID: personID, Name: strings.TrimSpace(name)},
			Items:  []DiscoverItem{},
		}, nil
	}

	profile := PersonProfile{ID: personID, Name: strings.TrimSpace(name)}
	if profile.ID <= 0 {
		q := strings.TrimSpace(name)
		if q == "" {
			return &PersonCreditsResult{Person: profile, Items: []DiscoverItem{}}, nil
		}
		raw, err := p.doGet(ctx, "/search/person", url.Values{
			"query":         {q},
			"language":      {"en-US"},
			"include_adult": {"false"},
		}, 12*time.Hour)
		if err != nil {
			return nil, err
		}
		var searchRes struct {
			Results []struct {
				ID          int    `json:"id"`
				Name        string `json:"name"`
				ProfilePath string `json:"profile_path"`
			} `json:"results"`
		}
		if err := json.Unmarshal(raw, &searchRes); err != nil {
			return nil, err
		}
		if len(searchRes.Results) == 0 {
			return &PersonCreditsResult{Person: profile, Items: []DiscoverItem{}}, nil
		}
		hit := searchRes.Results[0]
		profile.ID = hit.ID
		if hit.Name != "" {
			profile.Name = hit.Name
		}
		if hit.ProfilePath != "" {
			profile.ProfileURL = tmdbImageBaseW185 + hit.ProfilePath
		}
	}

	raw, err := p.doGet(ctx, fmt.Sprintf("/person/%d", profile.ID), url.Values{
		"append_to_response": {"combined_credits"},
		"language":           {"en-US"},
	}, 12*time.Hour)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		ID              int    `json:"id"`
		Name            string `json:"name"`
		ProfilePath     string `json:"profile_path"`
		CombinedCredits struct {
			Cast []tmdbRawEntry `json:"cast"`
		} `json:"combined_credits"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if parsed.ID > 0 {
		profile.ID = parsed.ID
	}
	if parsed.Name != "" {
		profile.Name = parsed.Name
	}
	if parsed.ProfilePath != "" {
		profile.ProfileURL = tmdbImageBaseW185 + parsed.ProfilePath
	}

	seen := make(map[string]bool, len(parsed.CombinedCredits.Cast))
	items := make([]DiscoverItem, 0, len(parsed.CombinedCredits.Cast))
	for _, c := range parsed.CombinedCredits.Cast {
		mt := c.MediaType
		if mt != "movie" && mt != "tv" {
			continue
		}
		if c.ID <= 0 {
			continue
		}
		k := mt + ":" + strconv.Itoa(c.ID)
		if seen[k] {
			continue
		}
		seen[k] = true
		items = append(items, c.toDiscoverItem(mt))
	}
	// Sort by popularity descending so best-known movies appear first
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			if items[j].Popularity > items[i].Popularity {
				items[i], items[j] = items[j], items[i]
			}
		}
	}
	if len(items) > 80 {
		items = items[:80]
	}

	return &PersonCreditsResult{
		Person: profile,
		Items:  items,
	}, nil
}
