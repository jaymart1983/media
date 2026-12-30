package domain

import (
	"bytes"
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
	"time"
)

// NewznabClient queries configured Usenet Newznab indexers (ZERO torrents) and scores releases
// for 2160p/1080p HEVC + DDP/EAC3 5.1 quality while rejecting CAM/TS/HE-AAC/watermarks.
type NewznabClient struct {
	store      Store
	resolver   *SettingsResolver
	box        *SecretBox
	httpClient *http.Client
}

// NewNewznabClient builds a multi-indexer Newznab + NZBGet direct client.
func NewNewznabClient(store Store, resolver *SettingsResolver, box *SecretBox, httpClient *http.Client) *NewznabClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 18 * time.Second}
	}
	return &NewznabClient{
		store:      store,
		resolver:   resolver,
		box:        box,
		httpClient: httpClient,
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

// SearchAll searches all enabled Newznab indexers and returns deduplicated, scored Usenet releases.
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

	for _, ix := range enabled {
		rels, err := c.searchIndexer(ctx, ix, mediaType, tmdbID, title, year)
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

func (c *NewznabClient) searchIndexer(ctx context.Context, ix NewznabIndexer, mediaType string, tmdbID int, title string, year int) ([]NewznabRelease, error) {
	apiURL := ix.BaseURL
	if !strings.HasSuffix(strings.ToLower(apiURL), "/api") {
		apiURL += "/api"
	}
	params := url.Values{}
	params.Set("apikey", ix.APIKey)
	params.Set("limit", "40")

	if mediaType == "tv" {
		params.Set("t", "tvsearch")
		params.Set("cat", "5000")
		if tmdbID > 0 {
			params.Set("tmdbid", strconv.Itoa(tmdbID))
		}
		if strings.TrimSpace(title) != "" {
			params.Set("q", strings.TrimSpace(title))
		}
	} else {
		params.Set("t", "movie")
		params.Set("cat", "2000")
		if tmdbID > 0 {
			params.Set("tmdbid", strconv.Itoa(tmdbID))
		}
		q := strings.TrimSpace(title)
		if year > 0 && q != "" {
			q = fmt.Sprintf("%s %d", q, year)
		}
		if q != "" {
			params.Set("q", q)
		}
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

// NZBGetAppend queues an NZB URL directly into NZBGet via JSON-RPC `append` and returns the assigned NZBID.
func (c *NewznabClient) NZBGetAppend(ctx context.Context, filename, nzbURL, category string) (int, error) {
	cfg := c.resolver.Resolve(ctx)
	if cfg.NZBGetURL == "" {
		return 0, fmt.Errorf("NZBGet URL not configured")
	}
	// NZBGet JSON-RPC append(Filename, Content/URL, Category, Priority, AddToTop, AddPaused, DupeKey, DupeScore, DupeMode)
	payload, _ := json.Marshal(map[string]any{
		"version": "1.1",
		"method":  "append",
		"params":  []any{filename, nzbURL, category, 0, false, false, "", 0, "SCORE"},
		"id":      1,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.NZBGetURL+"/jsonrpc", bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.NZBGetUsername != "" || cfg.NZBGetPassword != "" {
		req.SetBasicAuth(cfg.NZBGetUsername, cfg.NZBGetPassword)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("nzbget append HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Result int `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return 0, err
	}
	if parsed.Error != nil {
		return 0, fmt.Errorf("nzbget append error: %s", parsed.Error.Message)
	}
	if parsed.Result <= 0 {
		return 0, fmt.Errorf("nzbget rejected append (result=%d)", parsed.Result)
	}
	return parsed.Result, nil
}

// NZBGetGroupInfo represents live progress for an active NZBGet download.
type NZBGetGroupInfo struct {
	NZBID           int    `json:"NZBID"`
	NZBName         string `json:"NZBName"`
	Status          string `json:"Status"`
	FileSizeMB      int64  `json:"FileSizeMB"`
	RemainingSizeMB int64  `json:"RemainingSizeMB"`
	DestDir         string `json:"DestDir"`
}

// NZBGetHistoryInfo represents a completed or failed NZBGet job.
type NZBGetHistoryInfo struct {
	NZBID        int    `json:"NZBID"`
	Name         string `json:"Name"`
	Status       string `json:"Status"`
	ParStatus    string `json:"ParStatus"`
	UnpackStatus string `json:"UnpackStatus"`
	DestDir      string `json:"DestDir"`
}

// NZBGetPoll returns global download rate (bytes/sec), active groups, and recent history.
func (c *NewznabClient) NZBGetPoll(ctx context.Context) (int64, []NZBGetGroupInfo, []NZBGetHistoryInfo, error) {
	cfg := c.resolver.Resolve(ctx)
	if cfg.NZBGetURL == "" {
		return 0, nil, nil, fmt.Errorf("nzbget not configured")
	}
	rpc := func(method string, params []any, out any) error {
		body, _ := json.Marshal(map[string]any{"version": "1.1", "method": method, "params": params, "id": 1})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.NZBGetURL+"/jsonrpc", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		if cfg.NZBGetUsername != "" || cfg.NZBGetPassword != "" {
			req.SetBasicAuth(cfg.NZBGetUsername, cfg.NZBGetPassword)
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		return json.NewDecoder(resp.Body).Decode(out)
	}

	var statusResp struct {
		Result struct {
			DownloadRate int64 `json:"DownloadRate"`
		} `json:"result"`
	}
	if err := rpc("status", []any{}, &statusResp); err != nil {
		return 0, nil, nil, err
	}
	var groupsResp struct {
		Result []NZBGetGroupInfo `json:"result"`
	}
	_ = rpc("listgroups", []any{}, &groupsResp)

	var histResp struct {
		Result []NZBGetHistoryInfo `json:"result"`
	}
	_ = rpc("history", []any{false}, &histResp)

	return statusResp.Result.DownloadRate, groupsResp.Result, histResp.Result, nil
}
