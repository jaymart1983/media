package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	MediaFlowKindNonLibrary       = "non_library_catalog"
	MediaFlowKindDownloadPipeline = "download_pipeline"
	MediaFlowKindCustom           = "custom"

	DefaultNonLibraryFlowID       = "flow_non_library"
	DefaultDownloadPipelineFlowID = "flow_download_pipeline"
)

// MediaFlowNode represents a draggable Node-RED-style node on the Media Flow canvas.
type MediaFlowNode struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"`
	Title    string         `json:"title"`
	Subtitle string         `json:"subtitle"`
	X        float64        `json:"x"`
	Y        float64        `json:"y"`
	Enabled  bool           `json:"enabled"`
	Config   map[string]any `json:"config"`
}

// MediaFlowEdge represents a directed bezier wire between two flow nodes.
type MediaFlowEdge struct {
	ID     string `json:"id"`
	From   string `json:"from"`
	To     string `json:"to"`
	Label  string `json:"label"`
	Branch string `json:"branch,omitempty"`
}

// MediaFlowGraph is the full persisted node-and-wire graph.
type MediaFlowGraph struct {
	Version int             `json:"version"`
	Nodes   []MediaFlowNode `json:"nodes"`
	Edges   []MediaFlowEdge `json:"edges"`
}

// MediaFlowRecord is one persisted flow tab in core.media_flows.
type MediaFlowRecord struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Kind        string         `json:"kind"`
	Enabled     bool           `json:"enabled"`
	Locked      bool           `json:"locked"`
	Graph       MediaFlowGraph `json:"graph"`
	SortOrder   int            `json:"sort_order"`
	LastRunAt   *time.Time     `json:"last_run_at,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// MediaFlowRunRecord is a persisted execution / dry-run log entry.
type MediaFlowRunRecord struct {
	ID        string         `json:"id"`
	FlowID    string         `json:"flow_id"`
	Status    string         `json:"status"`
	Summary   string         `json:"summary"`
	Details   map[string]any `json:"details"`
	CreatedAt time.Time      `json:"created_at"`
}

// CatalogSourceOption describes an available streaming platform or feed source for the Sources node.
type CatalogSourceOption struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	Category   string `json:"category"` // streaming | feed
	ProviderID int    `json:"provider_id,omitempty"`
	Color      string `json:"color"`
}

// FlowCatalogMeta lists all built-in choices for the visual Media Flow Studio.
type FlowCatalogMeta struct {
	Sources   []CatalogSourceOption `json:"sources"`
	Regions   []FlowOptionItem      `json:"regions"`
	Languages []FlowOptionItem      `json:"languages"`
}

type FlowOptionItem struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// AllCatalogSources lists all supported streaming apps + cinema/feed sources.
var AllCatalogSources = []CatalogSourceOption{
	{Key: "netflix", Name: "Netflix", Category: "streaming", ProviderID: 8, Color: "#e50914"},
	{Key: "disney_plus", Name: "Disney+", Category: "streaming", ProviderID: 337, Color: "#113ccf"},
	{Key: "prime_video", Name: "Amazon Prime", Category: "streaming", ProviderID: 9, Color: "#00a8e1"},
	{Key: "hulu", Name: "Hulu", Category: "streaming", ProviderID: 15, Color: "#1ce783"},
	{Key: "max", Name: "Max", Category: "streaming", ProviderID: 1899, Color: "#002be7"},
	{Key: "discovery_plus", Name: "Discovery+", Category: "streaming", ProviderID: 520, Color: "#0077c8"},
	{Key: "apple_tv_plus", Name: "Apple TV+ / Studios", Category: "streaming", ProviderID: 350, Color: "#7c3aed"},
	{Key: "peacock", Name: "Peacock", Category: "streaming", ProviderID: 386, Color: "#eab308"},
	{Key: "paramount_plus", Name: "Paramount+", Category: "streaming", ProviderID: 531, Color: "#0064ff"},
	{Key: "starz", Name: "Starz", Category: "streaming", ProviderID: 43, Color: "#00b4d8"},
	{Key: "amc_plus", Name: "AMC+", Category: "streaming", ProviderID: 526, Color: "#14b8a6"},
	{Key: "crunchyroll", Name: "Crunchyroll", Category: "streaming", ProviderID: 283, Color: "#f97316"},
	{Key: "tubi", Name: "Tubi", Category: "streaming", ProviderID: 73, Color: "#fb7185"},
	{Key: "pluto_tv", Name: "Pluto TV", Category: "streaming", ProviderID: 300, Color: "#facc15"},
	{Key: "cinema", Name: "Cinema (Theatrical)", Category: "feed", Color: "#f59e0b"},
	{Key: "blockbusters", Name: "Blockbusters", Category: "feed", Color: "#ef4444"},
	{Key: "popular", Name: "Popular", Category: "feed", Color: "#8b5cf6"},
	{Key: "trending", Name: "Trending", Category: "feed", Color: "#06b6d4"},
}

var AllFlowRegions = []FlowOptionItem{
	{Code: "US", Name: "USA"},
	{Code: "CA", Name: "Canada"},
	{Code: "GB", Name: "United Kingdom"},
	{Code: "AU", Name: "Australia"},
	{Code: "ES", Name: "Spain"},
	{Code: "DE", Name: "Germany"},
	{Code: "FR", Name: "France"},
	{Code: "JP", Name: "Japan"},
	{Code: "KR", Name: "South Korea"},
	{Code: "IT", Name: "Italy"},
	{Code: "MX", Name: "Mexico"},
}

var AllFlowLanguages = []FlowOptionItem{
	{Code: "en", Name: "English"},
	{Code: "es", Name: "Spanish"},
	{Code: "fr", Name: "French"},
	{Code: "de", Name: "German"},
	{Code: "it", Name: "Italian"},
	{Code: "ja", Name: "Japanese"},
	{Code: "ko", Name: "Korean"},
	{Code: "zh", Name: "Chinese"},
	{Code: "hi", Name: "Hindi"},
}

func catalogSourceByKey(key string) (CatalogSourceOption, bool) {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, s := range AllCatalogSources {
		if s.Key == k {
			return s, true
		}
	}
	return CatalogSourceOption{}, false
}

// DefaultNonLibraryFlow returns the pre-wired Non-Library Catalog flow:
// Sources (Streaming + Cinema + Feeds) -> Region -> Language (No Dub/Sub-Only) -> Quality Gate -> Non-Library Destination.
func DefaultNonLibraryFlow() MediaFlowRecord {
	return MediaFlowRecord{
		ID:          DefaultNonLibraryFlowID,
		Name:        "Non-Library Catalog",
		Description: "Filters all non-library items before they appear in Discover and For You.",
		Kind:        MediaFlowKindNonLibrary,
		Enabled:     true,
		Locked:      true,
		SortOrder:   1,
		Graph: MediaFlowGraph{
			Version: 1,
			Nodes: []MediaFlowNode{
				{
					ID: "n_sources", Kind: "sources", Title: "Sources",
					Subtitle: "Streaming apps, Cinema & curated feeds",
					X: 28, Y: 148, Enabled: true,
					Config: map[string]any{
						"sources": []string{
							"netflix", "disney_plus", "prime_video", "hulu", "max",
							"discovery_plus", "apple_tv_plus", "peacock", "paramount_plus",
							"cinema", "blockbusters", "popular", "trending",
						},
					},
				},
				{
					ID: "n_region", Kind: "region", Title: "Region",
					Subtitle: "USA · Strict origin country",
					X: 320, Y: 148, Enabled: true,
					Config: map[string]any{
						"regions":               []string{"US"},
						"strict_origin_country": true,
					},
				},
				{
					ID: "n_language", Kind: "language", Title: "Language",
					Subtitle: "English · No foreign dubs or sub-only",
					X: 612, Y: 148, Enabled: true,
					Config: map[string]any{
						"languages":         []string{"en"},
						"no_dubbed_foreign": true,
						"no_subtitled_only": true,
					},
				},
				{
					ID: "n_quality", Kind: "quality_gate", Title: "IF Mainstream & Unowned",
					Subtitle: "Votes >= 40 · Hide owned · No adult",
					X: 904, Y: 148, Enabled: true,
					Config: map[string]any{
						"min_vote_count": 40,
						"min_rating":     0.0,
						"exclude_owned":  true,
						"exclude_adult":  true,
					},
				},
				{
					ID: "n_non_library", Kind: "destination", Title: "Non-Library Table",
					Subtitle: "Feeds Discover & For You",
					X: 1196, Y: 148, Enabled: true,
					Config: map[string]any{
						"targets": []string{"discover", "for_you"},
					},
				},
			},
			Edges: []MediaFlowEdge{
				{ID: "e_src_reg", From: "n_sources", To: "n_region", Label: "Catalog"},
				{ID: "e_reg_lang", From: "n_region", To: "n_language", Label: "Region Match"},
				{ID: "e_lang_qual", From: "n_language", To: "n_quality", Label: "Language Match"},
				{ID: "e_qual_dest", From: "n_quality", To: "n_non_library", Label: "THEN → Show", Branch: "then"},
			},
		},
	}
}

// DefaultDownloadPipelineFlow returns the pre-wired Download & Post-Processing Pipeline flow:
// Search -> CAM/TS Filter -> Video/Audio Fix -> Subtitles Fix -> Rename -> Library Destination.
func DefaultDownloadPipelineFlow() MediaFlowRecord {
	return MediaFlowRecord{
		ID:          DefaultDownloadPipelineFlowID,
		Name:        "Download & Post-Processing",
		Description: "Controls NZB search, CAM/TS rejection, audio/video transcoding, subtitles, renaming, and library routing.",
		Kind:        MediaFlowKindDownloadPipeline,
		Enabled:     true,
		Locked:      true,
		SortOrder:   2,
		Graph: MediaFlowGraph{
			Version: 1,
			Nodes: []MediaFlowNode{
				{
					ID: "n_dl_search", Kind: "search_source", Title: "Search Newznab",
					Subtitle: "2160p / 1080p / 720p · 250 MB–45 GB",
					X: 28, Y: 120, Enabled: true,
					Config: map[string]any{
						"resolutions": []string{"2160p", "1080p", "720p"},
						"min_size_mb": 250,
						"max_size_mb": 45000,
					},
				},
				{
					ID: "n_dl_cam", Kind: "cam_filter", Title: "IF NOT CAM / Telesync",
					Subtitle: "Block CAM, TS, HDCAM, KORSUB, Sample",
					X: 320, Y: 120, Enabled: true,
					Config: map[string]any{
						"reject_cam_ts": true,
						"blocked_terms": []string{"cam", "hdcam", "ts", "telesync", "hdts", "tc", "telecine", "scr", "workprint", "korsub", "hcsub", "sample"},
					},
				},
				{
					ID: "n_dl_av", Kind: "av_check", Title: "Video & Audio Fix",
					Subtitle: "HEVC (QSV) + EAC3/AAC 5.1 check",
					X: 612, Y: 120, Enabled: true,
					Config: map[string]any{
						"target_video":            "hevc",
						"target_audio":            "eac3_51",
						"auto_transcode_qsv":      true,
						"strip_non_english_audio": false,
					},
				},
				{
					ID: "n_dl_subs", Kind: "subtitle_check", Title: "Subtitles Check & Fix",
					Subtitle: "Keep English · Fix forced/default flags",
					X: 904, Y: 120, Enabled: true,
					Config: map[string]any{
						"keep_english":      true,
						"fix_forced_flags":  true,
						"strip_foreign_sub": false,
					},
				},
				{
					ID: "n_dl_rename", Kind: "rename_rule", Title: "Rename & Organize",
					Subtitle: "{Title} ({Year}) / Season {N}",
					X: 612, Y: 320, Enabled: true,
					Config: map[string]any{
						"movie_template": "{Title} ({Year})/{Title} ({Year}).{ext}",
						"tv_template":    "{Show}/Season {Season}/{Show} - S{SS}E{EE} - {Title}.{ext}",
					},
				},
				{
					ID: "n_dl_library", Kind: "library_dest", Title: "Library Destination",
					Subtitle: "/media/Movies & /media/TV",
					X: 904, Y: 320, Enabled: true,
					Config: map[string]any{
						"movie_folder": "/media/Movies",
						"tv_folder":    "/media/TV",
					},
				},
			},
			Edges: []MediaFlowEdge{
				{ID: "e_dl_1", From: "n_dl_search", To: "n_dl_cam", Label: "Candidates"},
				{ID: "e_dl_2", From: "n_dl_cam", To: "n_dl_av", Label: "THEN → Grab", Branch: "then"},
				{ID: "e_dl_3", From: "n_dl_av", To: "n_dl_subs", Label: "Checked AV"},
				{ID: "e_dl_4", From: "n_dl_subs", To: "n_dl_rename", Label: "Subs Fixed"},
				{ID: "e_dl_5", From: "n_dl_rename", To: "n_dl_library", Label: "Move to Library"},
			},
		},
	}
}

// NonLibraryFlowPolicy is the compiled runtime filter derived from the active Non-Library Catalog flow.
type NonLibraryFlowPolicy struct {
	Enabled             bool                `json:"enabled"`
	PolicyHash          string              `json:"policy_hash"`
	SourceKeys          []string            `json:"source_keys"`
	ProviderIDs         []int               `json:"provider_ids"`
	StreamingProviders  []StreamingProvider `json:"streaming_providers"`
	IncludeCinema       bool                `json:"include_cinema"`
	IncludeBlockbusters bool                `json:"include_blockbusters"`
	IncludePopular      bool                `json:"include_popular"`
	IncludeTrending     bool                `json:"include_trending"`
	Regions             []string            `json:"regions"`
	PrimaryRegion       string              `json:"primary_region"`
	StrictOriginCountry bool                `json:"strict_origin_country"`
	Languages           []string            `json:"languages"`
	PrimaryLanguage     string              `json:"primary_language"`
	NoDubbedForeign     bool                `json:"no_dubbed_foreign"`
	NoSubtitledOnly     bool                `json:"no_subtitled_only"`
	MinVoteCount        int                 `json:"min_vote_count"`
	MinRating           float64             `json:"min_rating"`
	ExcludeOwned        bool                `json:"exclude_owned"`
	ExcludeAdult        bool                `json:"exclude_adult"`
	FeedDiscover        bool                `json:"feed_discover"`
	FeedForYou          bool                `json:"feed_for_you"`
}

// DownloadFlowPolicy is the compiled runtime rule set derived from the Download & Post-Processing flow.
type DownloadFlowPolicy struct {
	Enabled       bool     `json:"enabled"`
	RejectCAMTS   bool     `json:"reject_cam_ts"`
	BlockedTerms  []string `json:"blocked_terms"`
	Resolutions   []string `json:"resolutions"`
	MinSizeMB     int      `json:"min_size_mb"`
	MaxSizeMB     int      `json:"max_size_mb"`
	MovieFolder   string   `json:"movie_folder"`
	TVFolder      string   `json:"tv_folder"`
	MovieTemplate string   `json:"movie_template"`
	TVTemplate    string   `json:"tv_template"`
}

func cfgStrings(cfg map[string]any, key string) []string {
	if cfg == nil {
		return nil
	}
	raw, ok := cfg[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case string:
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func cfgBool(cfg map[string]any, key string, fallback bool) bool {
	if cfg == nil {
		return fallback
	}
	if v, ok := cfg[key].(bool); ok {
		return v
	}
	return fallback
}

func cfgInt(cfg map[string]any, key string, fallback int) int {
	if cfg == nil {
		return fallback
	}
	switch v := cfg[key].(type) {
	case int:
		return v
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return fallback
}

func cfgFloat(cfg map[string]any, key string, fallback float64) float64 {
	if cfg == nil {
		return fallback
	}
	switch v := cfg[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			return f
		}
	}
	return fallback
}

func cfgString(cfg map[string]any, key string, fallback string) string {
	if cfg == nil {
		return fallback
	}
	if s, ok := cfg[key].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	return fallback
}

// CompileNonLibraryPolicy compiles a visual MediaFlowRecord into an executable NonLibraryFlowPolicy.
func CompileNonLibraryPolicy(flow MediaFlowRecord) NonLibraryFlowPolicy {
	p := NonLibraryFlowPolicy{
		Enabled:             flow.Enabled,
		PrimaryRegion:       "US",
		PrimaryLanguage:     "en",
		StrictOriginCountry: true,
		NoDubbedForeign:     true,
		NoSubtitledOnly:     true,
		MinVoteCount:        40,
		ExcludeOwned:        true,
		ExcludeAdult:        true,
		FeedDiscover:        true,
		FeedForYou:          true,
	}

	// Determine which nodes are reachable from enabled source nodes (or all enabled nodes if no edges)
	reachable := make(map[string]bool)
	nodeMap := make(map[string]MediaFlowNode, len(flow.Graph.Nodes))
	for _, n := range flow.Graph.Nodes {
		nodeMap[n.ID] = n
	}
	adj := make(map[string][]string)
	for _, e := range flow.Graph.Edges {
		adj[e.From] = append(adj[e.From], e.To)
	}
	var queue []string
	for _, n := range flow.Graph.Nodes {
		if n.Enabled && n.Kind == "sources" {
			reachable[n.ID] = true
			queue = append(queue, n.ID)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if !reachable[nxt] && nodeMap[nxt].Enabled {
				reachable[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}
	if len(reachable) == 0 {
		for _, n := range flow.Graph.Nodes {
			if n.Enabled {
				reachable[n.ID] = true
			}
		}
	}

	seenSources := make(map[string]bool)
	seenRegions := make(map[string]bool)
	seenLangs := make(map[string]bool)
	hasDestinationNode := false

	for _, n := range flow.Graph.Nodes {
		if !n.Enabled || !reachable[n.ID] {
			continue
		}
		switch n.Kind {
		case "sources":
			for _, sk := range cfgStrings(n.Config, "sources") {
				sk = strings.ToLower(strings.TrimSpace(sk))
				if sk == "" || seenSources[sk] {
					continue
				}
				seenSources[sk] = true
				p.SourceKeys = append(p.SourceKeys, sk)
				if opt, ok := catalogSourceByKey(sk); ok {
					if opt.Category == "streaming" && opt.ProviderID > 0 {
						p.ProviderIDs = append(p.ProviderIDs, opt.ProviderID)
						p.StreamingProviders = append(p.StreamingProviders, StreamingProvider{
							ID:    opt.ProviderID,
							Slug:  strings.ReplaceAll(opt.Key, "_", "-"),
							Name:  opt.Name,
							Color: opt.Color,
						})
					} else {
						switch opt.Key {
						case "cinema":
							p.IncludeCinema = true
						case "blockbusters":
							p.IncludeBlockbusters = true
						case "popular":
							p.IncludePopular = true
						case "trending":
							p.IncludeTrending = true
						}
					}
				}
			}
		case "region":
			for _, rc := range cfgStrings(n.Config, "regions") {
				rc = strings.ToUpper(strings.TrimSpace(rc))
				if rc != "" && !seenRegions[rc] {
					seenRegions[rc] = true
					p.Regions = append(p.Regions, rc)
				}
			}
			p.StrictOriginCountry = cfgBool(n.Config, "strict_origin_country", p.StrictOriginCountry)
		case "language":
			for _, lc := range cfgStrings(n.Config, "languages") {
				lc = strings.ToLower(strings.TrimSpace(lc))
				if lc != "" && !seenLangs[lc] {
					seenLangs[lc] = true
					p.Languages = append(p.Languages, lc)
				}
			}
			p.NoDubbedForeign = cfgBool(n.Config, "no_dubbed_foreign", p.NoDubbedForeign)
			p.NoSubtitledOnly = cfgBool(n.Config, "no_subtitled_only", p.NoSubtitledOnly)
		case "quality_gate", "condition":
			p.MinVoteCount = cfgInt(n.Config, "min_vote_count", p.MinVoteCount)
			p.MinRating = cfgFloat(n.Config, "min_rating", p.MinRating)
			p.ExcludeOwned = cfgBool(n.Config, "exclude_owned", p.ExcludeOwned)
			p.ExcludeAdult = cfgBool(n.Config, "exclude_adult", p.ExcludeAdult)
		case "destination":
			hasDestinationNode = true
			targets := cfgStrings(n.Config, "targets")
			p.FeedDiscover = false
			p.FeedForYou = false
			for _, t := range targets {
				switch strings.ToLower(t) {
				case "discover":
					p.FeedDiscover = true
				case "for_you":
					p.FeedForYou = true
				}
			}
			if len(targets) == 0 {
				p.FeedDiscover = true
				p.FeedForYou = true
			}
		}
	}

	if !hasDestinationNode {
		p.FeedDiscover = true
		p.FeedForYou = true
	}
	if len(p.Regions) > 0 {
		p.PrimaryRegion = p.Regions[0]
	} else {
		p.Regions = []string{"US"}
		p.PrimaryRegion = "US"
	}
	if len(p.Languages) > 0 {
		p.PrimaryLanguage = p.Languages[0]
	} else {
		p.Languages = []string{"en"}
		p.PrimaryLanguage = "en"
	}

	sort.Ints(p.ProviderIDs)
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	p.PolicyHash = hex.EncodeToString(sum[:6])
	return p
}

// CompileDownloadPolicy compiles the Download & Post-Processing Pipeline flow.
func CompileDownloadPolicy(flow MediaFlowRecord) DownloadFlowPolicy {
	p := DownloadFlowPolicy{
		Enabled:       flow.Enabled,
		RejectCAMTS:   true,
		BlockedTerms:  []string{"cam", "hdcam", "ts", "telesync", "hdts", "tc", "telecine", "scr", "workprint", "korsub", "hcsub", "sample"},
		Resolutions:   []string{"2160p", "1080p", "720p"},
		MinSizeMB:     250,
		MaxSizeMB:     45000,
		MovieFolder:   "/media/Movies",
		TVFolder:      "/media/TV",
		MovieTemplate: "{Title} ({Year})/{Title} ({Year}).{ext}",
		TVTemplate:    "{Show}/Season {Season}/{Show} - S{SS}E{EE} - {Title}.{ext}",
	}
	for _, n := range flow.Graph.Nodes {
		if !n.Enabled {
			continue
		}
		switch n.Kind {
		case "search_source":
			if res := cfgStrings(n.Config, "resolutions"); len(res) > 0 {
				p.Resolutions = res
			}
			p.MinSizeMB = cfgInt(n.Config, "min_size_mb", p.MinSizeMB)
			p.MaxSizeMB = cfgInt(n.Config, "max_size_mb", p.MaxSizeMB)
		case "cam_filter":
			p.RejectCAMTS = cfgBool(n.Config, "reject_cam_ts", true)
			if terms := cfgStrings(n.Config, "blocked_terms"); len(terms) > 0 {
				p.BlockedTerms = terms
			}
		case "rename_rule":
			p.MovieTemplate = cfgString(n.Config, "movie_template", p.MovieTemplate)
			p.TVTemplate = cfgString(n.Config, "tv_template", p.TVTemplate)
		case "library_dest":
			p.MovieFolder = cfgString(n.Config, "movie_folder", p.MovieFolder)
			p.TVFolder = cfgString(n.Config, "tv_folder", p.TVFolder)
		}
	}
	return p
}

// MatchesRegion checks whether a DiscoverItem satisfies the Region node rules.
func (p NonLibraryFlowPolicy) MatchesRegion(it DiscoverItem) (bool, string) {
	if !p.Enabled || len(p.Regions) == 0 {
		return true, ""
	}
	if !p.StrictOriginCountry || len(it.OriginCountry) == 0 {
		return true, ""
	}
	allowed := make(map[string]bool, len(p.Regions))
	for _, r := range p.Regions {
		allowed[strings.ToUpper(r)] = true
		if strings.EqualFold(r, "ALL") {
			return true, ""
		}
	}
	for _, oc := range it.OriginCountry {
		if allowed[strings.ToUpper(oc)] {
			return true, ""
		}
	}
	return false, fmt.Sprintf("Origin %s not in %s", strings.Join(it.OriginCountry, "/"), strings.Join(p.Regions, ","))
}

// MatchesLanguage checks whether a DiscoverItem satisfies the Language + No Dubbed / Sub-Only rules.
func (p NonLibraryFlowPolicy) MatchesLanguage(it DiscoverItem) (bool, string) {
	if !p.Enabled || len(p.Languages) == 0 {
		return true, ""
	}
	enforceStrict := p.NoDubbedForeign || p.NoSubtitledOnly
	if !enforceStrict {
		return true, ""
	}
	lang := strings.ToLower(strings.TrimSpace(it.OriginalLanguage))
	if lang == "" {
		return true, ""
	}
	for _, allowed := range p.Languages {
		if strings.EqualFold(allowed, "all") || strings.EqualFold(allowed, lang) {
			return true, ""
		}
	}
	return false, fmt.Sprintf("Original language %q blocked (allowed: %s)", lang, strings.Join(p.Languages, ","))
}

// MatchesQuality checks whether a DiscoverItem satisfies the Quality/Mainstream IF-THEN gate.
func (p NonLibraryFlowPolicy) MatchesQuality(it DiscoverItem, isOwned bool) (bool, string) {
	if !p.Enabled {
		return true, ""
	}
	if p.ExcludeOwned && isOwned {
		return false, "Already in local library"
	}
	// Future/unreleased items naturally have 0 votes before release day — only enforce MinVoteCount on already-released titles.
	isFuture := false
	if len(it.ReleaseDate) >= 10 {
		if rel, err := time.Parse("2006-01-02", it.ReleaseDate[:10]); err == nil && rel.After(time.Now().UTC()) {
			isFuture = true
		}
	}
	if !isFuture && p.MinVoteCount > 0 && it.VoteCount > 0 && it.VoteCount < p.MinVoteCount {
		return false, fmt.Sprintf("Votes %d < min %d", it.VoteCount, p.MinVoteCount)
	}
	if !isFuture && p.MinVoteCount > 0 && it.VoteCount == 0 && it.Popularity > 0 && it.Popularity < 8 {
		return false, fmt.Sprintf("Low popularity %.1f (0 votes)", it.Popularity)
	}
	if !isFuture && p.MinRating > 0 && it.VoteAverage > 0 && it.VoteAverage < p.MinRating {
		return false, fmt.Sprintf("Rating %.1f < min %.1f", it.VoteAverage, p.MinRating)
	}
	return true, ""
}

// MatchesItem evaluates all stages of the Non-Library Catalog flow for a single candidate item.
func (p NonLibraryFlowPolicy) MatchesItem(it DiscoverItem, isOwned bool) (bool, string) {
	if ok, reason := p.MatchesRegion(it); !ok {
		return false, reason
	}
	if ok, reason := p.MatchesLanguage(it); !ok {
		return false, reason
	}
	if ok, reason := p.MatchesQuality(it, isOwned); !ok {
		return false, reason
	}
	return true, ""
}

// EnsureDefaultMediaFlows seeds the two core locked flows on first access if missing.
func (s *Service) EnsureDefaultMediaFlows(ctx context.Context) ([]MediaFlowRecord, error) {
	flows, err := s.store.ListMediaFlows(ctx)
	if err != nil {
		return nil, err
	}
	hasNonLib := false
	hasDownload := false
	for _, f := range flows {
		if f.Kind == MediaFlowKindNonLibrary {
			hasNonLib = true
		}
		if f.Kind == MediaFlowKindDownloadPipeline {
			hasDownload = true
		}
	}
	if !hasNonLib {
		def := DefaultNonLibraryFlow()
		if err := s.store.UpsertMediaFlow(ctx, &def); err == nil {
			flows = append([]MediaFlowRecord{def}, flows...)
		}
	}
	if !hasDownload {
		def := DefaultDownloadPipelineFlow()
		if err := s.store.UpsertMediaFlow(ctx, &def); err == nil {
			flows = append(flows, def)
		}
	}
	sort.Slice(flows, func(i, j int) bool {
		if flows[i].SortOrder != flows[j].SortOrder {
			return flows[i].SortOrder < flows[j].SortOrder
		}
		return flows[i].CreatedAt.Before(flows[j].CreatedAt)
	})
	return flows, nil
}

// ActiveNonLibraryPolicy returns the cached compiled Non-Library Catalog flow policy.
func (s *Service) ActiveNonLibraryPolicy(ctx context.Context) NonLibraryFlowPolicy {
	s.flowsMu.RLock()
	if s.cachedNonLibPolicy != nil && time.Since(s.cachedPoliciesAt) < 2*time.Minute {
		p := *s.cachedNonLibPolicy
		s.flowsMu.RUnlock()
		return p
	}
	s.flowsMu.RUnlock()

	flows, err := s.EnsureDefaultMediaFlows(ctx)
	if err != nil {
		return CompileNonLibraryPolicy(DefaultNonLibraryFlow())
	}
	var chosen *MediaFlowRecord
	for i := range flows {
		if flows[i].Kind == MediaFlowKindNonLibrary {
			chosen = &flows[i]
			break
		}
	}
	var compiled NonLibraryFlowPolicy
	if chosen != nil {
		compiled = CompileNonLibraryPolicy(*chosen)
	} else {
		compiled = CompileNonLibraryPolicy(DefaultNonLibraryFlow())
	}

	s.flowsMu.Lock()
	s.cachedNonLibPolicy = &compiled
	s.cachedPoliciesAt = time.Now().UTC()
	s.flowsMu.Unlock()
	return compiled
}

// ActiveDownloadPolicy returns the cached compiled Download & Post-Processing policy.
func (s *Service) ActiveDownloadPolicy(ctx context.Context) DownloadFlowPolicy {
	s.flowsMu.RLock()
	if s.cachedDownloadPolicy != nil && time.Since(s.cachedPoliciesAt) < 2*time.Minute {
		p := *s.cachedDownloadPolicy
		s.flowsMu.RUnlock()
		return p
	}
	s.flowsMu.RUnlock()

	flows, err := s.EnsureDefaultMediaFlows(ctx)
	if err != nil {
		return CompileDownloadPolicy(DefaultDownloadPipelineFlow())
	}
	var chosen *MediaFlowRecord
	for i := range flows {
		if flows[i].Kind == MediaFlowKindDownloadPipeline {
			chosen = &flows[i]
			break
		}
	}
	var compiled DownloadFlowPolicy
	if chosen != nil {
		compiled = CompileDownloadPolicy(*chosen)
	} else {
		compiled = CompileDownloadPolicy(DefaultDownloadPipelineFlow())
	}

	s.flowsMu.Lock()
	s.cachedDownloadPolicy = &compiled
	s.cachedPoliciesAt = time.Now().UTC()
	s.flowsMu.Unlock()
	return compiled
}

func (s *Service) invalidateFlowPolicies() {
	s.flowsMu.Lock()
	s.cachedNonLibPolicy = nil
	s.cachedDownloadPolicy = nil
	s.cachedPoliciesAt = time.Time{}
	s.flowsMu.Unlock()
}

// FlowSimulationResult returns per-node & per-edge live counts and sample accepted/rejected items.
type FlowSimulationResult struct {
	FlowID      string                       `json:"flow_id"`
	Kind        string                       `json:"kind"`
	Summary     string                       `json:"summary"`
	NodeValues  map[string]MediaFlowNodeStat `json:"node_values"`
	EdgeValues  map[string]MediaFlowEdgeStat `json:"edge_values"`
	Accepted    []FlowSampleItem             `json:"accepted"`
	Rejected    []FlowSampleItem             `json:"rejected"`
	PolicyHash  string                       `json:"policy_hash,omitempty"`
}

type MediaFlowNodeStat struct {
	Count   int    `json:"count"`
	Display string `json:"display"`
	Active  bool   `json:"active"`
	Note    string `json:"note,omitempty"`
}

type MediaFlowEdgeStat struct {
	Count   int    `json:"count"`
	Display string `json:"display"`
	Active  bool   `json:"active"`
}

type FlowSampleItem struct {
	Title            string   `json:"title"`
	Year             int      `json:"year,omitempty"`
	MediaType        string   `json:"media_type,omitempty"`
	OriginalLanguage string   `json:"original_language,omitempty"`
	OriginCountry    []string `json:"origin_country,omitempty"`
	VoteCount        int      `json:"vote_count,omitempty"`
	VoteAverage      float64  `json:"vote_average,omitempty"`
	PosterURL        string   `json:"poster_url,omitempty"`
	Reason           string   `json:"reason,omitempty"`
}

func (s *Service) simulateMediaFlow(ctx context.Context, flow MediaFlowRecord) FlowSimulationResult {
	res := FlowSimulationResult{
		FlowID:     flow.ID,
		Kind:       flow.Kind,
		NodeValues: make(map[string]MediaFlowNodeStat),
		EdgeValues: make(map[string]MediaFlowEdgeStat),
		Accepted:   []FlowSampleItem{},
		Rejected:   []FlowSampleItem{},
	}

	if flow.Kind == MediaFlowKindDownloadPipeline {
		policy := CompileDownloadPolicy(flow)
		samples := []string{
			"Dune.Part.Two.2024.2160p.WEB-DL.DDP5.1.H.265-GRP",
			"The.Wild.Robot.2024.1080p.BluRay.HEVC.AAC5.1",
			"Upcoming.Blockbuster.2026.HDCAM.TS.KORSUB-BAD",
			"New.Movie.2026.TELESYNC.x264-SAMPLE",
			"Wednesday.S02E01.1080p.NF.WEB-DL.EAC3.5.1.H.264",
		}
		passedCam := 0
		for _, title := range samples {
			low := strings.ToLower(title)
			blocked := ""
			if policy.RejectCAMTS {
				for _, term := range policy.BlockedTerms {
					t := strings.ToLower(strings.TrimSpace(term))
					if t != "" && strings.Contains(low, t) {
						blocked = fmt.Sprintf("Blocked term %q", term)
						break
					}
				}
			}
			if blocked != "" {
				res.Rejected = append(res.Rejected, FlowSampleItem{Title: title, MediaType: "nzb", Reason: blocked})
			} else {
				passedCam++
				res.Accepted = append(res.Accepted, FlowSampleItem{Title: title, MediaType: "nzb", Reason: "Passed CAM/TS, AV, Subs → " + policy.MovieFolder})
			}
		}
		for _, n := range flow.Graph.Nodes {
			cnt := passedCam
			disp := fmt.Sprintf("%d pass", passedCam)
			if n.Kind == "search_source" {
				cnt = len(samples)
				disp = fmt.Sprintf("%d found", len(samples))
			} else if n.Kind == "cam_filter" {
				disp = fmt.Sprintf("%d / %d pass", passedCam, len(samples))
			} else if n.Kind == "library_dest" {
				disp = fmt.Sprintf("%d ready", passedCam)
			}
			res.NodeValues[n.ID] = MediaFlowNodeStat{Count: cnt, Display: disp, Active: n.Enabled}
		}
		for _, e := range flow.Graph.Edges {
			cnt := passedCam
			if e.From == "n_dl_search" {
				cnt = len(samples)
			}
			res.EdgeValues[e.ID] = MediaFlowEdgeStat{Count: cnt, Display: fmt.Sprintf("%d", cnt), Active: true}
		}
		res.Summary = fmt.Sprintf("Simulated %d releases: %d passed pipeline, %d rejected by CAM/TS filter", len(samples), passedCam, len(res.Rejected))
		return res
	}

	// Non-Library Catalog live simulation against TMDB
	policy := CompileNonLibraryPolicy(flow)
	res.PolicyHash = policy.PolicyHash

	rawItems := make([]DiscoverItem, 0, 40)
	if s.catalog != nil && s.catalog.Configured(ctx) {
		if r1, err := s.catalog.Discover(ctx, DiscoverQuery{
			Section:   "trending",
			MediaType: "all",
			Region:    policy.PrimaryRegion,
			Page:      1,
		}); err == nil && r1 != nil {
			rawItems = append(rawItems, r1.Items...)
		}
		if r2, err := s.catalog.Discover(ctx, DiscoverQuery{
			Section:       "popular",
			MediaType:     "movie",
			ReleaseFilter: "current",
			Region:        policy.PrimaryRegion,
			ProviderIDs:   policy.ProviderIDs,
			IncludeCinema: policy.IncludeCinema,
			Page:          1,
		}); err == nil && r2 != nil {
			rawItems = append(rawItems, r2.Items...)
		}
	}

	// Deduplicate sample items
	seen := make(map[string]bool)
	dedup := make([]DiscoverItem, 0, len(rawItems))
	for _, it := range rawItems {
		k := fmt.Sprintf("%s:%d", it.MediaType, it.TMDBID)
		if seen[k] {
			continue
		}
		seen[k] = true
		dedup = append(dedup, it)
	}
	s.enrichDiscoverItems(ctx, dedup)

	afterRegion := make([]DiscoverItem, 0, len(dedup))
	for _, it := range dedup {
		if ok, reason := policy.MatchesRegion(it); ok {
			afterRegion = append(afterRegion, it)
		} else if len(res.Rejected) < 16 {
			res.Rejected = append(res.Rejected, FlowSampleItem{
				Title: it.Title, Year: it.Year, MediaType: it.MediaType,
				OriginalLanguage: it.OriginalLanguage, OriginCountry: it.OriginCountry,
				VoteCount: it.VoteCount, VoteAverage: it.VoteAverage, PosterURL: it.PosterURL,
				Reason: "Region: " + reason,
			})
		}
	}

	afterLang := make([]DiscoverItem, 0, len(afterRegion))
	for _, it := range afterRegion {
		if ok, reason := policy.MatchesLanguage(it); ok {
			afterLang = append(afterLang, it)
		} else if len(res.Rejected) < 16 {
			res.Rejected = append(res.Rejected, FlowSampleItem{
				Title: it.Title, Year: it.Year, MediaType: it.MediaType,
				OriginalLanguage: it.OriginalLanguage, OriginCountry: it.OriginCountry,
				VoteCount: it.VoteCount, VoteAverage: it.VoteAverage, PosterURL: it.PosterURL,
				Reason: "Language: " + reason,
			})
		}
	}

	afterQual := make([]DiscoverItem, 0, len(afterLang))
	for _, it := range afterLang {
		isOwned := it.LocalStatus == LocalStatusInLibrary
		if ok, reason := policy.MatchesQuality(it, isOwned); ok {
			afterQual = append(afterQual, it)
			if len(res.Accepted) < 16 {
				res.Accepted = append(res.Accepted, FlowSampleItem{
					Title: it.Title, Year: it.Year, MediaType: it.MediaType,
					OriginalLanguage: it.OriginalLanguage, OriginCountry: it.OriginCountry,
					VoteCount: it.VoteCount, VoteAverage: it.VoteAverage, PosterURL: it.PosterURL,
					Reason: "Passed → Non-Library Table",
				})
			}
		} else if len(res.Rejected) < 16 {
			res.Rejected = append(res.Rejected, FlowSampleItem{
				Title: it.Title, Year: it.Year, MediaType: it.MediaType,
				OriginalLanguage: it.OriginalLanguage, OriginCountry: it.OriginCountry,
				VoteCount: it.VoteCount, VoteAverage: it.VoteAverage, PosterURL: it.PosterURL,
				Reason: "Quality: " + reason,
			})
		}
	}

	stageCount := map[string]int{
		"sources":      len(dedup),
		"region":       len(afterRegion),
		"language":     len(afterLang),
		"quality_gate": len(afterQual),
		"condition":    len(afterQual),
		"destination":  len(afterQual),
	}
	nodeKind := make(map[string]string, len(flow.Graph.Nodes))
	for _, n := range flow.Graph.Nodes {
		nodeKind[n.ID] = n.Kind
		cnt := stageCount[n.Kind]
		res.NodeValues[n.ID] = MediaFlowNodeStat{
			Count:   cnt,
			Display: fmt.Sprintf("%d titles", cnt),
			Active:  n.Enabled && cnt > 0,
		}
	}
	for _, e := range flow.Graph.Edges {
		cnt := stageCount[nodeKind[e.From]]
		res.EdgeValues[e.ID] = MediaFlowEdgeStat{
			Count:   cnt,
			Display: fmt.Sprintf("%d", cnt),
			Active:  cnt > 0,
		}
	}
	res.Summary = fmt.Sprintf("Sampled %d titles → Region (%s): %d → Language (%s): %d → Final Non-Library Table: %d",
		len(dedup), strings.Join(policy.Regions, "/"), len(afterRegion),
		strings.Join(policy.Languages, "/"), len(afterLang), len(afterQual))
	return res
}

// ---------------------------------------------------------------------------
// HTTP Handlers: /api/flows
// ---------------------------------------------------------------------------

func (s *Service) handleListMediaFlows(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	flows, err := s.EnsureDefaultMediaFlows(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"flows": flows,
		"meta": FlowCatalogMeta{
			Sources:   AllCatalogSources,
			Regions:   AllFlowRegions,
			Languages: AllFlowLanguages,
		},
		"active_non_library_policy": s.ActiveNonLibraryPolicy(ctx),
		"active_download_policy":    s.ActiveDownloadPolicy(ctx),
	})
}

func (s *Service) handleCreateMediaFlow(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Kind        string         `json:"kind"`
		Enabled     *bool          `json:"enabled"`
		Graph       MediaFlowGraph `json:"graph"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid flow payload")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeJSONError(w, http.StatusBadRequest, "flow name is required")
		return
	}
	kind := strings.TrimSpace(in.Kind)
	if kind != MediaFlowKindNonLibrary && kind != MediaFlowKindDownloadPipeline && kind != MediaFlowKindCustom {
		kind = MediaFlowKindCustom
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	existing, _ := s.store.ListMediaFlows(r.Context())
	graph := in.Graph
	if len(graph.Nodes) == 0 {
		graph = MediaFlowGraph{
			Version: 1,
			Nodes: []MediaFlowNode{
				{ID: "n_src_1", Kind: "sources", Title: "Sources", Subtitle: "Select inputs", X: 40, Y: 140, Enabled: true, Config: map[string]any{"sources": []string{"netflix", "cinema"}}},
				{ID: "n_dest_1", Kind: "destination", Title: "Destination", Subtitle: "Flow output", X: 420, Y: 140, Enabled: true, Config: map[string]any{"targets": []string{"discover", "for_you"}}},
			},
			Edges: []MediaFlowEdge{
				{ID: "e_1", From: "n_src_1", To: "n_dest_1", Label: "Flow"},
			},
		}
	}
	rec := &MediaFlowRecord{
		Name:        name,
		Description: strings.TrimSpace(in.Description),
		Kind:        kind,
		Enabled:     enabled,
		Locked:      false,
		Graph:       graph,
		SortOrder:   len(existing) + 1,
	}
	if err := s.store.UpsertMediaFlow(r.Context(), rec); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateFlowPolicies()
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Service) handleUpdateMediaFlow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "flow id is required")
		return
	}
	_, _ = s.EnsureDefaultMediaFlows(ctx)
	cur, err := s.store.GetMediaFlow(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "flow not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var in struct {
		Name        *string         `json:"name"`
		Description *string         `json:"description"`
		Enabled     *bool           `json:"enabled"`
		Graph       *MediaFlowGraph `json:"graph"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid flow payload")
		return
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) != "" {
		cur.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		cur.Description = strings.TrimSpace(*in.Description)
	}
	if in.Enabled != nil {
		cur.Enabled = *in.Enabled
	}
	if in.Graph != nil {
		cur.Graph = *in.Graph
	}
	if err := s.store.UpsertMediaFlow(ctx, cur); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateFlowPolicies()
	writeJSON(w, http.StatusOK, map[string]any{
		"flow":                      cur,
		"active_non_library_policy": s.ActiveNonLibraryPolicy(ctx),
		"active_download_policy":    s.ActiveDownloadPolicy(ctx),
	})
}

func (s *Service) handleDeleteMediaFlow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := strings.TrimSpace(r.PathValue("id"))
	cur, err := s.store.GetMediaFlow(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "flow not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cur.Locked {
		writeJSONError(w, http.StatusBadRequest, "default core flows cannot be deleted — reset or disable instead")
		return
	}
	if err := s.store.DeleteMediaFlow(ctx, id); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateFlowPolicies()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleResetMediaFlow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := strings.TrimSpace(r.PathValue("id"))
	var def MediaFlowRecord
	switch id {
	case DefaultNonLibraryFlowID:
		def = DefaultNonLibraryFlow()
	case DefaultDownloadPipelineFlowID:
		def = DefaultDownloadPipelineFlow()
	default:
		writeJSONError(w, http.StatusBadRequest, "only default core flows can be reset")
		return
	}
	if err := s.store.UpsertMediaFlow(ctx, &def); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateFlowPolicies()
	writeJSON(w, http.StatusOK, map[string]any{
		"flow":                      def,
		"active_non_library_policy": s.ActiveNonLibraryPolicy(ctx),
		"active_download_policy":    s.ActiveDownloadPolicy(ctx),
	})
}

func (s *Service) handleSimulateMediaFlow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := strings.TrimSpace(r.PathValue("id"))
	var in struct {
		Kind  string          `json:"kind"`
		Graph *MediaFlowGraph `json:"graph"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)

	var flow MediaFlowRecord
	if existing, err := s.store.GetMediaFlow(ctx, id); err == nil && existing != nil {
		flow = *existing
	} else if id == DefaultDownloadPipelineFlowID || in.Kind == MediaFlowKindDownloadPipeline {
		flow = DefaultDownloadPipelineFlow()
	} else {
		flow = DefaultNonLibraryFlow()
	}
	if in.Graph != nil {
		flow.Graph = *in.Graph
	}
	if in.Kind != "" {
		flow.Kind = in.Kind
	}

	sim := s.simulateMediaFlow(ctx, flow)
	_ = s.store.RecordMediaFlowRun(ctx, &MediaFlowRunRecord{
		FlowID:  flow.ID,
		Status:  "dry_run",
		Summary: sim.Summary,
		Details: map[string]any{
			"accepted_count": len(sim.Accepted),
			"rejected_count": len(sim.Rejected),
			"policy_hash":    sim.PolicyHash,
		},
	})
	writeJSON(w, http.StatusOK, sim)
}
