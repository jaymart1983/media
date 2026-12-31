package domain

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// NewznabClient queries configured Usenet Newznab indexers (ZERO torrents) and scores releases
// for 2160p/1080p HEVC + DDP/EAC3 5.1 quality while rejecting CAM/TS/HE-AAC/watermarks.
type NewznabClient struct {
	store      Store
	resolver   *SettingsResolver
	box        *SecretBox
	httpClient *http.Client

	cacheMu     sync.RWMutex
	searchCache map[string]cachedSearchEntry
}

type cachedSearchEntry struct {
	expiresAt time.Time
	releases  []InteractiveRelease
}

// NewNewznabClient builds a multi-indexer Newznab direct client for the Built-in Native Usenet Engine.
func NewNewznabClient(store Store, resolver *SettingsResolver, box *SecretBox, httpClient *http.Client) *NewznabClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 12 * time.Second}
	}
	return &NewznabClient{
		store:       store,
		resolver:    resolver,
		box:         box,
		httpClient:  httpClient,
		searchCache: make(map[string]cachedSearchEntry),
	}
}

// ResolveIndexers returns all enabled Newznab indexers merged from encrypted DB rows and MEDIA_NEWZNAB_INDEXERS_JSON.
func (c *NewznabClient) ResolveIndexers(ctx context.Context) []NewznabIndexer {
	byName := make(map[string]NewznabIndexer)

	// 1. Env JSON array: [{"name":"...","url":"...","api_key":"...","categories":"2000,5000","priority":50}]
	cfg := c.resolver.Resolve(ctx)
	if cfg.NewznabIndexersJSON != "" {
		var envList []struct {
			Name       string `json:"name"`
			URL        string `json:"url"`
			BaseURL    string `json:"base_url"`
			APIKey     string `json:"api_key"`
			Categories string `json:"categories"`
			Priority   int    `json:"priority"`
			Enabled    *bool  `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(cfg.NewznabIndexersJSON), &envList); err == nil {
			for i, e := range envList {
				u := strings.TrimRight(strings.TrimSpace(e.BaseURL), "/")
				if u == "" {
					u = strings.TrimRight(strings.TrimSpace(e.URL), "/")
				}
				if u == "" || strings.TrimSpace(e.APIKey) == "" {
					continue
				}
				name := strings.TrimSpace(e.Name)
				if name == "" {
					name = fmt.Sprintf("Indexer %d", i+1)
				}
				cats := strings.TrimSpace(e.Categories)
				if cats == "" {
					cats = "2000,5000"
				}
				prio := e.Priority
				if prio <= 0 {
					prio = 50 + i
				}
				enabled := true
				if e.Enabled != nil {
					enabled = *e.Enabled
				}
				byName[strings.ToLower(name)] = NewznabIndexer{
					ID:         fmt.Sprintf("env-%d", i+1),
					Name:       name,
					BaseURL:    u,
					APIKey:     strings.TrimSpace(e.APIKey),
					APIKeyMask: maskSecret(e.APIKey),
					Categories: cats,
					Priority:   prio,
					Enabled:    enabled,
					Source:     "env",
				}
			}
		}
	}

	// 2. DB indexers (AES-256-GCM decrypted; override env entries of same name)
	if c.store != nil {
		if dbList, err := c.store.ListNewznabIndexers(ctx); err == nil {
			for _, ix := range dbList {
				rawKey := ix.APIKey
				if strings.HasPrefix(rawKey, encPrefix) && c.box != nil {
					if dec, err := c.box.Decrypt(rawKey); err == nil {
						rawKey = dec
					} else {
						rawKey = ""
					}
				}
				ix.APIKey = strings.TrimSpace(rawKey)
				ix.APIKeyMask = maskSecret(ix.APIKey)
				ix.BaseURL = strings.TrimRight(strings.TrimSpace(ix.BaseURL), "/")
				ix.Source = "db"
				byName[strings.ToLower(ix.Name)] = ix
			}
		}
	}

	out := make([]NewznabIndexer, 0, len(byName))
	for _, ix := range byName {
		out = append(out, ix)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// SaveIndexer encrypts the API key and upserts a DB indexer.
func (c *NewznabClient) SaveIndexer(ctx context.Context, ix *NewznabIndexer, rawAPIKey string) error {
	ix.Name = strings.TrimSpace(ix.Name)
	ix.BaseURL = strings.TrimRight(strings.TrimSpace(ix.BaseURL), "/")
	if ix.Name == "" || ix.BaseURL == "" {
		return fmt.Errorf("indexer name and base_url are required")
	}
	if ix.Categories == "" {
		ix.Categories = "2000,5000"
	}
	if ix.Priority <= 0 {
		ix.Priority = 50
	}
	encKey := ""
	if strings.TrimSpace(rawAPIKey) != "" {
		if c.box != nil {
			var err error
			encKey, err = c.box.Encrypt(strings.TrimSpace(rawAPIKey))
			if err != nil {
				return err
			}
		} else {
			encKey = strings.TrimSpace(rawAPIKey)
		}
	}
	ix.APIKey = encKey
	return c.store.UpsertNewznabIndexer(ctx, ix)
}

type newznabRSS struct {
	Channel struct {
		Items []newznabXMLItem `xml:"item"`
	} `xml:"channel"`
}

type newznabXMLItem struct {
	Title     string `xml:"title"`
	GUID      string `xml:"guid"`
	Link      string `xml:"link"`
	PubDate   string `xml:"pubDate"`
	Enclosure struct {
		URL    string `xml:"url,attr"`
		Length int64  `xml:"length,attr"`
	} `xml:"enclosure"`
	Attrs []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value,attr"`
	} `xml:"attr"`
}

var rxNewznabPunct = regexp.MustCompile(`[:'"!?,()\[\]/\\]+`)
var rxMultiSpace = regexp.MustCompile(`\s+`)

// cleanNewznabTitle normalizes punctuation so Newznab text search reliably matches titles with colons/hyphens/apostrophes.
func cleanNewznabTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "—", " ")
	s = strings.ReplaceAll(s, "–", " ")
	s = strings.ReplaceAll(s, "-", " ")
	s = rxNewznabPunct.ReplaceAllString(s, " ")
	s = rxMultiSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// SearchAll searches all enabled Newznab indexers (ID-first with automatic title+year fallback)
// and returns deduplicated, scored Usenet releases.
func (c *NewznabClient) SearchAll(ctx context.Context, mediaType string, tmdbID int, title string, year int, blacklist []string) ([]NewznabRelease, error) {
	indexers := c.ResolveIndexers(ctx)
	enabled := make([]NewznabIndexer, 0, len(indexers))
	for _, ix := range indexers {
		if ix.Enabled && ix.BaseURL != "" && ix.APIKey != "" {
			enabled = append(enabled, ix)
		}
	}
	if len(enabled) == 0 {
		return nil, fmt.Errorf("no Newznab indexers configured")
	}

	blSet := make(map[string]bool, len(blacklist))
	for _, b := range blacklist {
		blSet[strings.ToLower(strings.TrimSpace(b))] = true
	}

	seen := make(map[string]bool)
	all := make([]NewznabRelease, 0)
	var lastErr error

	params := InteractiveSearchParams{
		Query:     strings.TrimSpace(title),
		Year:      year,
		MediaType: mediaType,
		TMDBID:    tmdbID,
	}

	for _, ix := range enabled {
		rels, err := c.searchIndexerWithFallback(ctx, ix, params)
		if err != nil {
			lastErr = err
			continue
		}
		for _, r := range rels {
			key := strings.ToLower(strings.TrimSpace(r.Title))
			if key == "" || seen[key] || blSet[key] || blSet[strings.ToLower(r.GUID)] {
				continue
			}
			seen[key] = true
			scored := ScoreNewznabRelease(r)
			if !scored.Rejected {
				all = append(all, scored)
			}
		}
	}

	if len(all) == 0 && lastErr != nil {
		return nil, lastErr
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Score != all[j].Score {
			return all[i].Score > all[j].Score
		}
		return all[i].SizeBytes > all[j].SizeBytes
	})
	return all, nil
}

// fetchNewznabFeed executes a single Newznab API request and parses RSS XML releases.
func (c *NewznabClient) fetchNewznabFeed(ctx context.Context, ix NewznabIndexer, params url.Values) ([]NewznabRelease, error) {
	apiURL := ix.BaseURL
	if !strings.HasSuffix(strings.ToLower(apiURL), "/api") {
		apiURL += "/api"
	}
	params.Set("apikey", ix.APIKey)
	if params.Get("limit") == "" {
		params.Set("limit", "60")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/rss+xml, application/xml, text/xml")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("indexer %s: %w", ix.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("indexer %s HTTP %d", ix.Name, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}

	var rss newznabRSS
	if err := xml.Unmarshal(raw, &rss); err != nil {
		return nil, fmt.Errorf("parse newznab xml from %s: %w", ix.Name, err)
	}

	out := make([]NewznabRelease, 0, len(rss.Channel.Items))
	for _, it := range rss.Channel.Items {
		link := strings.TrimSpace(it.Enclosure.URL)
		if link == "" {
			link = strings.TrimSpace(it.Link)
		}
		if link == "" {
			continue
		}
		sz := it.Enclosure.Length
		for _, a := range it.Attrs {
			if strings.EqualFold(a.Name, "size") && sz == 0 {
				sz, _ = strconv.ParseInt(a.Value, 10, 64)
			}
		}
		out = append(out, NewznabRelease{
			GUID:        strings.TrimSpace(it.GUID),
			Title:       strings.TrimSpace(it.Title),
			Link:        link,
			IndexerName: ix.Name,
			SizeBytes:   sz,
			PubDate:     strings.TrimSpace(it.PubDate),
		})
	}
	return out, nil
}

// searchIndexerWithFallback tries structured ID search first (tmdbid/imdbid/tvdbid without overly restrictive q),
// and if 0 candidates return, automatically falls back to clean title+year (movies) or title+SxxExx/title (TV).
func (c *NewznabClient) searchIndexerWithFallback(ctx context.Context, ix NewznabIndexer, p InteractiveSearchParams) ([]NewznabRelease, error) {
	mt := strings.ToLower(strings.TrimSpace(p.MediaType))
	cleanQ := cleanNewznabTitle(p.Query)
	hasID := p.TMDBID > 0 || strings.TrimSpace(p.IMDBID) != "" || p.TVDBID > 0

	var lastErr error

	// Pass 1: Structured ID search (tmdbid / imdbid / tvdbid) without mixing q (many Newznab indexers return 0 when both are combined)
	if hasID && (mt == "movie" || mt == "tv") {
		idParams := url.Values{}
		if mt == "tv" {
			idParams.Set("t", "tvsearch")
			cat := strings.TrimSpace(p.Category)
			if cat == "" {
				cat = "5000"
			}
			idParams.Set("cat", cat)
			if p.TMDBID > 0 {
				idParams.Set("tmdbid", strconv.Itoa(p.TMDBID))
			}
			if p.TVDBID > 0 {
				idParams.Set("tvdbid", strconv.Itoa(p.TVDBID))
			}
			if p.IMDBID != "" {
				idParams.Set("imdbid", strings.TrimPrefix(strings.TrimSpace(p.IMDBID), "tt"))
			}
			if p.Season > 0 {
				idParams.Set("season", strconv.Itoa(p.Season))
			}
			if p.Episode > 0 {
				idParams.Set("ep", strconv.Itoa(p.Episode))
			}
		} else {
			idParams.Set("t", "movie")
			cat := strings.TrimSpace(p.Category)
			if cat == "" {
				cat = "2000"
			}
			idParams.Set("cat", cat)
			if p.TMDBID > 0 {
				idParams.Set("tmdbid", strconv.Itoa(p.TMDBID))
			}
			if p.IMDBID != "" {
				idParams.Set("imdbid", strings.TrimPrefix(strings.TrimSpace(p.IMDBID), "tt"))
			}
		}
		rels, err := c.fetchNewznabFeed(ctx, ix, idParams)
		if err != nil {
			lastErr = err
		} else if len(rels) > 0 {
			return rels, nil
		}
	}

	// Pass 2: Clean title + year (movies) or title + SxxExx / title (TV) fallback
	if cleanQ == "" {
		return nil, lastErr
	}

	switch mt {
	case "tv":
		cat := strings.TrimSpace(p.Category)
		if cat == "" {
			cat = "5000"
		}
		// 2a: tvsearch with clean title + season/ep params
		tvParams := url.Values{}
		tvParams.Set("t", "tvsearch")
		tvParams.Set("cat", cat)
		tvParams.Set("q", cleanQ)
		if p.Season > 0 {
			tvParams.Set("season", strconv.Itoa(p.Season))
		}
		if p.Episode > 0 {
			tvParams.Set("ep", strconv.Itoa(p.Episode))
		}
		rels, err := c.fetchNewznabFeed(ctx, ix, tvParams)
		if err == nil && len(rels) > 0 {
			return rels, nil
		}
		if err != nil {
			lastErr = err
		}

		// 2b: general search with formatted SxxExx / Sxx token
		genQ := cleanQ
		if p.Season > 0 && p.Episode > 0 {
			genQ = fmt.Sprintf("%s S%02dE%02d", cleanQ, p.Season, p.Episode)
		} else if p.Season > 0 {
			genQ = fmt.Sprintf("%s S%02d", cleanQ, p.Season)
		}
		genParams := url.Values{}
		genParams.Set("t", "search")
		genParams.Set("cat", cat)
		genParams.Set("q", genQ)
		rels, err = c.fetchNewznabFeed(ctx, ix, genParams)
		if err == nil && len(rels) > 0 {
			return rels, nil
		}
		if err != nil {
			lastErr = err
		}
		return nil, lastErr

	case "movie":
		cat := strings.TrimSpace(p.Category)
		if cat == "" {
			cat = "2000"
		}
		movieQ := cleanQ
		if p.Year > 0 && !strings.Contains(movieQ, strconv.Itoa(p.Year)) {
			movieQ = fmt.Sprintf("%s %d", cleanQ, p.Year)
		}
		// 2a: movie search with clean title + year
		mParams := url.Values{}
		mParams.Set("t", "movie")
		mParams.Set("cat", cat)
		mParams.Set("q", movieQ)
		rels, err := c.fetchNewznabFeed(ctx, ix, mParams)
		if err == nil && len(rels) > 0 {
			return rels, nil
		}
		if err != nil {
			lastErr = err
		}

		// 2b: general search with clean title + year (some indexers only match q under t=search)
		sParams := url.Values{}
		sParams.Set("t", "search")
		sParams.Set("cat", cat)
		sParams.Set("q", movieQ)
		rels, err = c.fetchNewznabFeed(ctx, ix, sParams)
		if err == nil && len(rels) > 0 {
			return rels, nil
		}
		if err != nil {
			lastErr = err
		}

		// 2c: if year was included, retry clean title alone
		if movieQ != cleanQ {
			sParams2 := url.Values{}
			sParams2.Set("t", "search")
			sParams2.Set("cat", cat)
			sParams2.Set("q", cleanQ)
			rels, err = c.fetchNewznabFeed(ctx, ix, sParams2)
			if err == nil && len(rels) > 0 {
				return rels, nil
			}
			if err != nil {
				lastErr = err
			}
		}
		return nil, lastErr

	default:
		sParams := url.Values{}
		sParams.Set("t", "search")
		if cat := strings.TrimSpace(p.Category); cat != "" {
			sParams.Set("cat", cat)
		} else if ix.Categories != "" {
			sParams.Set("cat", ix.Categories)
		}
		sParams.Set("q", cleanQ)
		return c.fetchNewznabFeed(ctx, ix, sParams)
	}
}

// TestIndexer runs a lightweight Newznab caps request against an indexer.
func (c *NewznabClient) TestIndexer(ctx context.Context, ix NewznabIndexer) (bool, string) {
	apiURL := strings.TrimRight(ix.BaseURL, "/")
	if !strings.HasSuffix(strings.ToLower(apiURL), "/api") {
		apiURL += "/api"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL+"?t=caps&apikey="+url.QueryEscape(ix.APIKey), nil)
	if err != nil {
		return false, err.Error()
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, err.Error()
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, "Newznab caps OK"
	}
	return false, fmt.Sprintf("HTTP %d", resp.StatusCode)
}

var (
	rxHEVC       = regexp.MustCompile(`(?i)\b(hevc|h\.?265|x265)\b`)
	rxH264       = regexp.MustCompile(`(?i)\b(h\.?264|x264|avc)\b`)
	rxDDPEAC3    = regexp.MustCompile(`(?i)\b(ddp[\s._-]?5[\s._-]?1|dd\+|eac3|e-ac-3|ddp)\b`)
	rxAC351      = regexp.MustCompile(`(?i)\b(dd5[\s._-]?1|ac3|dolby)\b`)
	rxHEAAC      = regexp.MustCompile(`(?i)\b(he-?aac|aac[\s._-]?5[\s._-]?1|aac[\s._-]?he)\b`)
	rxHDR        = regexp.MustCompile(`(?i)\b(dv|dovi|dolby[\s._-]?vision|hdr10\+?|hdr)\b`)
	rxBadRelease = regexp.MustCompile(`(?i)\b(sample|trailer|password|encrypted|3d|sbs|hsbs|scr|dvdscr|r5)\b`)
)

// ScoreNewznabRelease parses quality/codec/audio tokens and computes a deterministic score.
// Prefers 2160p/1080p HEVC + DDP/EAC3 5.1; rejects CAM/TS, watermarks, samples, and penalizes HE-AAC.
func ScoreNewznabRelease(rel NewznabRelease) NewznabRelease {
	t := rel.Title
	lower := strings.ToLower(t)
	score := 100
	reasons := make([]string, 0, 6)

	// Hard reject CAM / TS / KORSUB / gambling watermarks / samples
	if isCAM, reason := DetectCAMTSRelease(t, "", ""); isCAM {
		rel.Rejected = true
		rel.Score = -1000
		rel.Reasons = []string{"REJECTED: " + reason}
		return rel
	}
	if rxBadRelease.MatchString(t) {
		rel.Rejected = true
		rel.Score = -1000
		rel.Reasons = []string{"REJECTED: sample/screener/3D/encrypted tag"}
		return rel
	}

	// Resolution
	switch {
	case strings.Contains(lower, "2160p") || strings.Contains(lower, "4k") || strings.Contains(lower, "uhd"):
		rel.Resolution = "2160p"
		score += 45
		reasons = append(reasons, "+45 2160p/4K")
	case strings.Contains(lower, "1080p"):
		rel.Resolution = "1080p"
		score += 40
		reasons = append(reasons, "+40 1080p")
	case strings.Contains(lower, "720p"):
		rel.Resolution = "720p"
		score += 10
		reasons = append(reasons, "+10 720p")
	default:
		rel.Resolution = "sd"
		score -= 40
		reasons = append(reasons, "-40 SD/unknown resolution")
	}

	// Video codec (prefer HEVC/x265)
	switch {
	case rxHEVC.MatchString(t):
		rel.VideoCodec = "hevc"
		score += 35
		reasons = append(reasons, "+35 HEVC/x265")
	case rxH264.MatchString(t):
		rel.VideoCodec = "h264"
		score += 10
		reasons = append(reasons, "+10 H.264")
	}

	// HDR / Dolby Vision
	if rxHDR.MatchString(t) {
		rel.HDR = true
		score += 12
		reasons = append(reasons, "+12 HDR/DV")
	}

	// Audio (prefer DDP/EAC3 5.1; strongly penalize HE-AAC)
	switch {
	case rxDDPEAC3.MatchString(t):
		rel.AudioCodec = "eac3"
		score += 30
		reasons = append(reasons, "+30 DDP/EAC3 5.1")
	case rxAC351.MatchString(t):
		rel.AudioCodec = "ac3"
		score += 15
		reasons = append(reasons, "+15 AC3 5.1")
	case rxHEAAC.MatchString(t):
		rel.AudioCodec = "he-aac"
		score -= 45
		reasons = append(reasons, "-45 HE-AAC penalty")
	}

	// Source quality bonuses
	if strings.Contains(lower, "web-dl") || strings.Contains(lower, "webdl") || strings.Contains(lower, "bluray") || strings.Contains(lower, "remux") {
		score += 15
		reasons = append(reasons, "+15 WEB-DL/BluRay")
	}
	if strings.Contains(lower, "proper") || strings.Contains(lower, "repack") {
		score += 5
	}

	rel.Score = score
	rel.Reasons = reasons
	return rel
}
