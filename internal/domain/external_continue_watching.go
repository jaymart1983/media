package domain

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// ExternalWatchProgress tracks an unfinished video started in another Android TV app
// (YouTube, Netflix, Prime Video, Disney+, Hulu, Max, etc.) via MediaSession or WatchNext.
type ExternalWatchProgress struct {
	ID          string    `json:"id"`
	UserID      string    `json:"user_id"`
	PackageName string    `json:"package_name"`
	AppName     string    `json:"app_name"`
	ContentKey  string    `json:"content_key"`
	Title       string    `json:"title"`
	Subtitle    string    `json:"subtitle,omitempty"`
	MediaType   string    `json:"media_type"` // movie | tv | video
	TMDBID      int       `json:"tmdb_id,omitempty"`
	ArtworkURL  string    `json:"artwork_url,omitempty"`
	DeepLinkURL string    `json:"deep_link_url,omitempty"`
	WebURL      string    `json:"web_url,omitempty"`
	PositionSec float64   `json:"position_sec"`
	DurationSec float64   `json:"duration_sec"`
	ProgressPct float64   `json:"progress_pct"`
	Completed   bool      `json:"completed"`
	Source      string    `json:"source"` // media_session | watch_next | launch
	UpdatedAt   time.Time `json:"updated_at"`
}

func normalizeExternalContentKey(title, subtitle string) string {
	raw := strings.ToLower(strings.TrimSpace(title))
	if sub := strings.ToLower(strings.TrimSpace(subtitle)); sub != "" && !strings.Contains(raw, sub) {
		raw += "|" + sub
	}
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '|' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}

func friendlyAppNameForPackage(pkg string) string {
	switch strings.ToLower(strings.TrimSpace(pkg)) {
	case "com.google.android.youtube.tv":
		return "YouTube"
	case "com.teamsmart.videomanager.tv", "com.liskovsoft.smarttubetv.beta", "com.liskovsoft.smarttubetv":
		return "SmartTube"
	case "com.netflix.ninja":
		return "Netflix"
	case "com.amazon.amazonvideo.livingroom":
		return "Prime Video"
	case "com.disney.disneyplus":
		return "Disney+"
	case "com.hulu.livingroomplus":
		return "Hulu"
	case "com.wbd.stream", "com.hbo.hbonow":
		return "Max"
	case "com.apple.atve.androidtv.appletv":
		return "Apple TV+"
	case "com.peacocktv.peacockandroid":
		return "Peacock"
	case "com.cbs.ott":
		return "Paramount+"
	case "com.discovery.discoveryplus.androidtv":
		return "Discovery+"
	case "tv.twitch.android.app":
		return "Twitch"
	case "com.plexapp.android":
		return "Plex"
	default:
		parts := strings.Split(pkg, ".")
		if len(parts) > 0 {
			last := parts[len(parts)-1]
			if len(last) > 1 {
				return strings.ToUpper(last[:1]) + last[1:]
			}
		}
		return pkg
	}
}

func isStreamingCatalogApp(pkg string) bool {
	switch strings.ToLower(strings.TrimSpace(pkg)) {
	case "com.netflix.ninja",
		"com.amazon.amazonvideo.livingroom",
		"com.disney.disneyplus",
		"com.hulu.livingroomplus",
		"com.wbd.stream",
		"com.hbo.hbonow",
		"com.apple.atve.androidtv.appletv",
		"com.peacocktv.peacockandroid",
		"com.cbs.ott",
		"com.discovery.discoveryplus.androidtv":
		return true
	default:
		return false
	}
}

func (s *Service) handleListExternalContinueWatching(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListExternalWatchProgress(r.Context(), userIDFromReq(r), 20)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Service) handleUpsertExternalContinueWatching(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PackageName string  `json:"package_name"`
		AppName     string  `json:"app_name"`
		ContentKey  string  `json:"content_key"`
		Title       string  `json:"title"`
		Subtitle    string  `json:"subtitle"`
		MediaType   string  `json:"media_type"`
		TMDBID      int     `json:"tmdb_id"`
		ArtworkURL  string  `json:"artwork_url"`
		DeepLinkURL string  `json:"deep_link_url"`
		WebURL      string  `json:"web_url"`
		PositionSec float64 `json:"position_sec"`
		DurationSec float64 `json:"duration_sec"`
		Completed   bool    `json:"completed"`
		Source      string  `json:"source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid external watch progress payload")
		return
	}
	pkg := strings.TrimSpace(in.PackageName)
	title := strings.TrimSpace(in.Title)
	if pkg == "" || title == "" {
		writeJSONError(w, http.StatusBadRequest, "package_name and title are required")
		return
	}
	if len(title) > 180 {
		title = title[:180]
	}
	sub := strings.TrimSpace(in.Subtitle)
	if len(sub) > 180 {
		sub = sub[:180]
	}
	// Cap data URL artwork size at 48 KB to keep Postgres snappy
	art := strings.TrimSpace(in.ArtworkURL)
	if len(art) > 49152 {
		art = ""
	}

	appName := strings.TrimSpace(in.AppName)
	if appName == "" {
		appName = friendlyAppNameForPackage(pkg)
	}
	ckey := strings.TrimSpace(in.ContentKey)
	if ckey == "" {
		ckey = normalizeExternalContentKey(title, sub)
	}
	if ckey == "" {
		writeJSONError(w, http.StatusBadRequest, "unable to derive content_key")
		return
	}

	pct := 0.0
	if in.DurationSec > 0 && in.PositionSec > 0 {
		pct = (in.PositionSec / in.DurationSec) * 100
		if pct > 100 {
			pct = 100
		}
	}
	completed := in.Completed
	if in.DurationSec >= 60 && pct >= 92 {
		completed = true
	}

	mt := strings.ToLower(strings.TrimSpace(in.MediaType))
	if mt != "movie" && mt != "tv" {
		mt = "video"
	}
	src := strings.TrimSpace(in.Source)
	if src == "" {
		src = "media_session"
	}

	// Enrich mainstream streaming app titles with TMDB poster art & TMDB ID when not already provided
	tmdbID := in.TMDBID
	if tmdbID == 0 && isStreamingCatalogApp(pkg) && s.discoverCache != nil {
		queryTitle := title
		if sub != "" && len(sub) < 60 && !strings.HasPrefix(strings.ToLower(sub), "season") && !strings.HasPrefix(strings.ToLower(sub), "s0") {
			// On Netflix/Disney+, subtitle is often the show name and title is the episode title (or vice versa)
			queryTitle = sub
		}
		if res, err := s.discoverCache.Discover(r.Context(), DiscoverQuery{
			MediaType: "all",
			Query:     queryTitle,
			Region:    "US",
			Page:      1,
		}); err == nil && res != nil && len(res.Items) > 0 {
			best := res.Items[0]
			tmdbID = best.TMDBID
			if best.MediaType == "movie" || best.MediaType == "tv" {
				mt = best.MediaType
			}
			if best.PosterURL != "" {
				art = best.PosterURL
			}
		}
	}

	rec := &ExternalWatchProgress{
		UserID:      userIDFromReq(r),
		PackageName: pkg,
		AppName:     appName,
		ContentKey:  ckey,
		Title:       title,
		Subtitle:    sub,
		MediaType:   mt,
		TMDBID:      tmdbID,
		ArtworkURL:  art,
		DeepLinkURL: strings.TrimSpace(in.DeepLinkURL),
		WebURL:      strings.TrimSpace(in.WebURL),
		PositionSec: in.PositionSec,
		DurationSec: in.DurationSec,
		ProgressPct: pct,
		Completed:   completed,
		Source:      src,
		UpdatedAt:   time.Now().UTC(),
	}
	if err := s.store.UpsertExternalWatchProgress(r.Context(), rec); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Service) handleDeleteExternalContinueWatching(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "id required")
		return
	}
	if err := s.store.DeleteExternalWatchProgress(r.Context(), userIDFromReq(r), id); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "entry not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
