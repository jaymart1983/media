package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DeepLinkOffer holds resolved Android TV & Web deep-link URLs for a streaming provider.
type DeepLinkOffer struct {
	ProviderID       int
	ProviderName     string
	AndroidTVPackage string
	AndroidTVURL     string
	WebURL           string
	MonetizationType string // flatrate | free | ads | rent | buy
}

type deepLinkCacheEntry struct {
	offers    []DeepLinkOffer
	expiresAt time.Time
}

// DeepLinkResolver queries JustWatch GraphQL to resolve exact Android TV intent://
// and Web deep-link URLs for TMDB titles, cached in memory for 6 hours.
type DeepLinkResolver struct {
	httpClient *http.Client
	mu         sync.RWMutex
	cache      map[string]deepLinkCacheEntry
}

// NewDeepLinkResolver constructs a DeepLinkResolver with bounded timeouts.
func NewDeepLinkResolver() *DeepLinkResolver {
	return &DeepLinkResolver{
		httpClient: &http.Client{Timeout: 2800 * time.Millisecond},
		cache:      make(map[string]deepLinkCacheEntry),
	}
}

// StreamingProviderAndroidPackage maps TMDB/JustWatch provider IDs and names
// to canonical Android TV / Google TV package names.
func StreamingProviderAndroidPackage(providerID int, providerName string) string {
	switch providerID {
	case 8, 1796:
		return "com.netflix.ninja"
	case 337:
		return "com.disney.disneyplus"
	case 15:
		return "com.hulu.livingroomplus"
	case 9, 10, 119, 2100:
		return "com.amazon.amazonvideo.livingroom"
	case 386, 387:
		return "com.peacocktv.peacockandroid"
	case 1899, 384, 1825:
		return "com.wbd.stream"
	case 531, 1853, 582, 2303:
		return "com.cbs.ott"
	case 350, 2:
		return "com.apple.atve.androidtv.appletv"
	case 520, 510:
		return "com.discovery.discoveryplus.mobile"
	case 300:
		return "tv.pluto.android"
	case 73:
		return "com.tubitv"
	case 283:
		return "com.crunchyroll.crunchyroid"
	case 192, 188:
		return "com.google.android.youtube.tv"
	case 538:
		return "com.plexapp.android"
	case 257:
		return "com.fubo.firetv.screen"
	case 299:
		return "com.sling"
	}

	n := strings.ToLower(strings.TrimSpace(providerName))
	switch {
	case strings.Contains(n, "netflix"):
		return "com.netflix.ninja"
	case strings.Contains(n, "disney"):
		return "com.disney.disneyplus"
	case strings.Contains(n, "hulu"):
		return "com.hulu.livingroomplus"
	case strings.Contains(n, "amazon") || strings.Contains(n, "prime video"):
		return "com.amazon.amazonvideo.livingroom"
	case strings.Contains(n, "peacock"):
		return "com.peacocktv.peacockandroid"
	case n == "max" || strings.Contains(n, "hbo max") || strings.HasPrefix(n, "max "):
		return "com.wbd.stream"
	case strings.Contains(n, "paramount"):
		return "com.cbs.ott"
	case strings.Contains(n, "apple tv"):
		return "com.apple.atve.androidtv.appletv"
	case strings.Contains(n, "discovery"):
		return "com.discovery.discoveryplus.mobile"
	case strings.Contains(n, "pluto"):
		return "tv.pluto.android"
	case strings.Contains(n, "tubi"):
		return "com.tubitv"
	case strings.Contains(n, "crunchyroll"):
		return "com.crunchyroll.crunchyroid"
	case strings.Contains(n, "youtube"):
		return "com.google.android.youtube.tv"
	case n == "plex" || strings.HasPrefix(n, "plex "):
		return "com.plexapp.android"
	case strings.Contains(n, "fubo"):
		return "com.fubo.firetv.screen"
	case strings.Contains(n, "sling"):
		return "com.sling"
	}
	return ""
}

// EnrichWatchProviders attaches AndroidTVPackage, AndroidTVURL, and WebURL to a slice of WatchProviderBadge.
func (r *DeepLinkResolver) EnrichWatchProviders(
	ctx context.Context,
	mediaType string,
	tmdbID int,
	title string,
	year int,
	region string,
	providers []WatchProviderBadge,
) []WatchProviderBadge {
	if len(providers) == 0 {
		return providers
	}
	out := make([]WatchProviderBadge, len(providers))
	copy(out, providers)

	// Always attach static Android TV package mapping first (zero network latency).
	hasStreamable := false
	for i := range out {
		if out[i].AndroidTVPackage == "" {
			out[i].AndroidTVPackage = StreamingProviderAndroidPackage(out[i].ID, out[i].Name)
		}
		if out[i].Category == "flatrate" || out[i].Category == "free" || out[i].Category == "ads" {
			hasStreamable = true
		}
	}

	if r == nil || !hasStreamable || strings.TrimSpace(title) == "" || tmdbID <= 0 {
		return out
	}

	offers := r.resolve(ctx, mediaType, tmdbID, title, year, region)
	if len(offers) == 0 {
		return out
	}

	// Index best offers by providerID and by AndroidTVPackage (preferring flatrate/free/ads).
	byID := make(map[int]DeepLinkOffer)
	byPkg := make(map[string]DeepLinkOffer)
	rankOffer := func(o DeepLinkOffer) int {
		score := 0
		switch o.MonetizationType {
		case "flatrate":
			score += 30
		case "free":
			score += 20
		case "ads":
			score += 15
		case "rent":
			score += 5
		case "buy":
			score += 2
		}
		if o.AndroidTVURL != "" {
			score += 10
		}
		if o.WebURL != "" {
			score += 5
		}
		return score
	}
	for _, o := range offers {
		if prev, ok := byID[o.ProviderID]; !ok || rankOffer(o) > rankOffer(prev) {
			byID[o.ProviderID] = o
		}
		if o.AndroidTVPackage != "" {
			if prev, ok := byPkg[o.AndroidTVPackage]; !ok || rankOffer(o) > rankOffer(prev) {
				byPkg[o.AndroidTVPackage] = o
			}
		}
	}

	for i := range out {
		if match, ok := byID[out[i].ID]; ok {
			if match.AndroidTVURL != "" {
				out[i].AndroidTVURL = match.AndroidTVURL
			}
			if match.WebURL != "" {
				out[i].WebURL = match.WebURL
			}
			continue
		}
		if out[i].AndroidTVPackage != "" {
			if match, ok := byPkg[out[i].AndroidTVPackage]; ok {
				if match.AndroidTVURL != "" {
					out[i].AndroidTVURL = match.AndroidTVURL
				}
				if match.WebURL != "" {
					out[i].WebURL = match.WebURL
				}
			}
		}
	}
	return out
}

func (r *DeepLinkResolver) resolve(ctx context.Context, mediaType string, tmdbID int, title string, year int, region string) []DeepLinkOffer {
	country := strings.ToUpper(strings.TrimSpace(region))
	if len(country) != 2 || country == "ALL" {
		country = "US"
	}
	mt := "movie"
	wantObj := "MOVIE"
	if strings.EqualFold(mediaType, "tv") {
		mt = "tv"
		wantObj = "SHOW"
	}
	cacheKey := country + ":" + mt + ":" + strconv.Itoa(tmdbID)

	now := time.Now()
	r.mu.RLock()
	if ent, ok := r.cache[cacheKey]; ok && now.Before(ent.expiresAt) {
		r.mu.RUnlock()
		return ent.offers
	}
	r.mu.RUnlock()

	offers, ok := r.fetchJustWatch(ctx, wantObj, strconv.Itoa(tmdbID), title, year, country)
	ttl := 6 * time.Hour
	if !ok {
		ttl = 10 * time.Minute
	}
	r.mu.Lock()
	if len(r.cache) > 2000 {
		// Simple sweep of expired entries to keep memory bounded
		for k, v := range r.cache {
			if now.After(v.expiresAt) {
				delete(r.cache, k)
			}
		}
	}
	r.cache[cacheKey] = deepLinkCacheEntry{offers: offers, expiresAt: now.Add(ttl)}
	r.mu.Unlock()
	return offers
}

func (r *DeepLinkResolver) fetchJustWatch(ctx context.Context, wantObj, wantTMDBID, title string, year int, country string) ([]DeepLinkOffer, bool) {
	const gqlQuery = `query($search:String!,$country:Country!){
		popularTitles(country:$country, first:6, filter:{searchQuery:$search}){
			edges{
				node{
					objectType
					content(country:$country,language:"en"){
						title
						originalReleaseYear
						externalIds{ tmdbId }
					}
					offers(country:$country,platform:ANDROID_TV){
						monetizationType
						standardWebURL
						deeplinkURL(platform:ANDROID_TV)
						package{ packageId clearName }
					}
				}
			}
		}
	}`
	payload, err := json.Marshal(map[string]any{
		"query": gqlQuery,
		"variables": map[string]any{
			"search":  title,
			"country": country,
		},
	})
	if err != nil {
		return nil, false
	}

	reqCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "https://apis.justwatch.com/graphql", bytes.NewReader(payload))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "MediaTV/1.0")

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, false
	}

	var parsed struct {
		Data struct {
			PopularTitles struct {
				Edges []struct {
					Node struct {
						ObjectType string `json:"objectType"`
						Content    struct {
							Title               string `json:"title"`
							OriginalReleaseYear int    `json:"originalReleaseYear"`
							ExternalIDs         struct {
								TMDBID string `json:"tmdbId"`
							} `json:"externalIds"`
						} `json:"content"`
						Offers []struct {
							MonetizationType string `json:"monetizationType"`
							StandardWebURL   string `json:"standardWebURL"`
							DeeplinkURL      string `json:"deeplinkURL"`
							Package          struct {
								PackageID int    `json:"packageId"`
								ClearName string `json:"clearName"`
							} `json:"package"`
						} `json:"offers"`
					} `json:"node"`
				} `json:"edges"`
			} `json:"popularTitles"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, false
	}

	normTitle := strings.ToLower(strings.TrimSpace(title))
	bestIdx := -1
	for i, edge := range parsed.Data.PopularTitles.Edges {
		n := edge.Node
		if wantObj != "" && !strings.EqualFold(n.ObjectType, wantObj) {
			continue
		}
		if wantTMDBID != "" && strings.TrimSpace(n.Content.ExternalIDs.TMDBID) == wantTMDBID {
			bestIdx = i
			break
		}
		if bestIdx == -1 && strings.ToLower(strings.TrimSpace(n.Content.Title)) == normTitle {
			if year == 0 || n.Content.OriginalReleaseYear == year || absInt(n.Content.OriginalReleaseYear-year) <= 1 {
				bestIdx = i
			}
		}
	}
	if bestIdx < 0 {
		return nil, true
	}

	rawOffers := parsed.Data.PopularTitles.Edges[bestIdx].Node.Offers
	out := make([]DeepLinkOffer, 0, len(rawOffers))
	for _, o := range rawOffers {
		if o.DeeplinkURL == "" && o.StandardWebURL == "" {
			continue
		}
		out = append(out, DeepLinkOffer{
			ProviderID:       o.Package.PackageID,
			ProviderName:     o.Package.ClearName,
			AndroidTVPackage: StreamingProviderAndroidPackage(o.Package.PackageID, o.Package.ClearName),
			AndroidTVURL:     o.DeeplinkURL,
			WebURL:           o.StandardWebURL,
			MonetizationType: strings.ToLower(strings.TrimSpace(o.MonetizationType)),
		})
	}
	return out, true
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
