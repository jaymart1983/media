package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

// NZBBlocklistEntry represents a blocklisted NZB release in core.nzb_blocklist.
type NZBBlocklistEntry struct {
	ID               string    `json:"id"`
	MediaType        string    `json:"media_type"`
	TMDBID           int       `json:"tmdb_id"`
	Season           int       `json:"season"`
	Episode          int       `json:"episode"`
	NZBGUID          string    `json:"nzb_guid"`
	NZBTitle         string    `json:"nzb_title"`
	Indexer          string    `json:"indexer"`
	ReleaseSignature string    `json:"release_signature"`
	Reason           string    `json:"reason"`
	CreatedBy        string    `json:"created_by"`
	CreatedAt        time.Time `json:"created_at"`
}

// HiddenMediaItem represents a user-hidden non-library movie or TV show in core.hidden_media.
type HiddenMediaItem struct {
	MediaType  string    `json:"media_type"`
	TMDBID     int       `json:"tmdb_id"`
	Title      string    `json:"title"`
	Year       int       `json:"year"`
	PosterPath string    `json:"poster_path"`
	HiddenBy   string    `json:"hidden_by"`
	CreatedAt  time.Time `json:"created_at"`
}

// ActivityLogEntry represents a single human-readable entry in core.activity_log.
type ActivityLogEntry struct {
	ID         string         `json:"id"`
	UserID     string         `json:"user_id"`
	UserEmail  string         `json:"user_email"`
	ActionType string         `json:"action_type"`
	MediaType  string         `json:"media_type"`
	Title      string         `json:"title"`
	TMDBID     int            `json:"tmdb_id"`
	Summary    string         `json:"summary"`
	Details    map[string]any `json:"details,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
}

// Canonical activity_log action_type constants.
const (
	ActivityRedownload         = "redownload"
	ActivityUnmonitorDelete    = "unmonitor_delete"
	ActivityKeepWatched        = "keep_watched"
	ActivityDeleteWatched      = "delete_watched"
	ActivityHide               = "hide"
	ActivityUnhide             = "unhide"
	ActivityWatchlistAdd       = "watchlist_add"
	ActivityWatchlistRemove    = "watchlist_remove"
	ActivityDownloadQueued     = "download_queued"
	ActivityDownloadCompleted  = "download_completed"
	ActivityTranscodeCompleted = "transcode_completed"
	ActivityMonitorChange      = "monitor_change"
)

// ShouldPromptKeepDelete returns true ONLY when playback reached within the last 10%
// of the runtime (position_sec >= duration_sec * 0.90) OR completed == true.
func ShouldPromptKeepDelete(positionSec, durationSec float64, completed bool) bool {
	if completed {
		return true
	}
	if durationSec <= 0 || positionSec < 0 {
		return false
	}
	return positionSec >= durationSec*0.90
}

var rxNonAlnumSig = regexp.MustCompile(`[^a-z0-9]+`)

// NormalizeReleaseSignature normalizes a filename stem or NZB release title into a stable
// dot/space-insensitive signature for reliable blocklist matching.
func NormalizeReleaseSignature(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Strip known video/nzb extensions if present
	ext := strings.ToLower(filepath.Ext(s))
	switch ext {
	case ".mkv", ".mp4", ".m4v", ".avi", ".mov", ".ts", ".m2ts", ".nzb", ".webm":
		s = strings.TrimSuffix(s, filepath.Ext(s))
	}
	s = strings.ToLower(s)
	s = rxNonAlnumSig.ReplaceAllString(s, ".")
	return strings.Trim(s, ".")
}

// ExtractReleaseSignature extracts a normalized release signature from an on-disk media file path.
func ExtractReleaseSignature(filePath string) string {
	base := strings.TrimSpace(filepath.Base(strings.TrimSpace(filePath)))
	if base == "" || base == "." || base == "/" {
		return ""
	}
	return NormalizeReleaseSignature(base)
}

// BuildCombinedBlocklistSet merges legacy core.release_blocklist, core.nzb_blocklist, and
// extra ad-hoc strings into a single lookup set keyed by lowercase GUID, title, and normalized signature.
func BuildCombinedBlocklistSet(releaseEntries []ReleaseBlocklistEntry, nzbEntries []NZBBlocklistEntry, extra []string) map[string]bool {
	out := make(map[string]bool, len(releaseEntries)*3+len(nzbEntries)*4+len(extra)*2)
	addVal := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			return
		}
		out[strings.ToLower(v)] = true
		if sig := NormalizeReleaseSignature(v); len(sig) >= 8 {
			out["sig:"+sig] = true
		}
	}
	for _, e := range releaseEntries {
		addVal(e.ReleaseTitle)
		if e.NZBGUID != "" {
			out[strings.ToLower(strings.TrimSpace(e.NZBGUID))] = true
		}
	}
	for _, e := range nzbEntries {
		addVal(e.NZBTitle)
		if e.NZBGUID != "" {
			out[strings.ToLower(strings.TrimSpace(e.NZBGUID))] = true
		}
		if sig := NormalizeReleaseSignature(e.ReleaseSignature); len(sig) >= 8 {
			out["sig:"+sig] = true
		}
	}
	for _, b := range extra {
		addVal(b)
	}
	return out
}

// ReleaseMatchesBlocklist reports whether a Newznab release matches a blocklist set by
// exact title, GUID, or normalized release signature.
func ReleaseMatchesBlocklist(rel NewznabRelease, blocklistSet map[string]bool) bool {
	if len(blocklistSet) == 0 {
		return false
	}
	if t := strings.ToLower(strings.TrimSpace(rel.Title)); t != "" {
		if blocklistSet[t] {
			return true
		}
		if sig := NormalizeReleaseSignature(rel.Title); len(sig) >= 8 && blocklistSet["sig:"+sig] {
			return true
		}
	}
	if g := strings.ToLower(strings.TrimSpace(rel.GUID)); g != "" && blocklistSet[g] {
		return true
	}
	return false
}

func activityActionsForCategory(category string) []string {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "", "all":
		return nil
	case "downloads":
		return []string{ActivityDownloadQueued, ActivityDownloadCompleted, ActivityTranscodeCompleted}
	case "redownloads", "redownload":
		return []string{ActivityRedownload}
	case "deleted", "unmonitored", "deleted_unmonitored":
		return []string{ActivityUnmonitorDelete, ActivityDeleteWatched}
	case "hidden":
		return []string{ActivityHide, ActivityUnhide}
	case "watchlist":
		return []string{ActivityWatchlistAdd, ActivityWatchlistRemove, ActivityMonitorChange}
	case "watched":
		return []string{ActivityKeepWatched, ActivityDeleteWatched}
	case "parental", "parental_alert", "parental_alerts":
		return []string{ActivityParentalAlert}
	default:
		return []string{strings.ToLower(strings.TrimSpace(category))}
	}
}

func userEmailFromReq(r *http.Request) string {
	if r == nil {
		return ""
	}
	if u, ok := auth.UserFromContext(r.Context()); ok && strings.TrimSpace(u.Email) != "" {
		return strings.TrimSpace(u.Email)
	}
	if tvUID, ok := r.Context().Value(tvUserCtxKey{}).(string); ok && tvUID != "" {
		return "tv"
	}
	return ""
}

func (s *Service) logActivity(ctx context.Context, userID, userEmail, actionType, mediaType, title string, tmdbID int, summary string, details map[string]any) {
	if s == nil || s.store == nil || strings.TrimSpace(summary) == "" {
		return
	}
	entry := &ActivityLogEntry{
		UserID:     strings.TrimSpace(userID),
		UserEmail:  strings.TrimSpace(userEmail),
		ActionType: strings.TrimSpace(actionType),
		MediaType:  strings.TrimSpace(mediaType),
		Title:      strings.TrimSpace(title),
		TMDBID:     tmdbID,
		Summary:    strings.TrimSpace(summary),
		Details:    details,
		CreatedAt:  time.Now().UTC(),
	}
	if err := s.store.RecordActivity(ctx, entry); err == nil && s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "activity_log.created", Data: entry})
	}
}

func (s *Service) logActivityFromReq(r *http.Request, actionType, mediaType, title string, tmdbID int, summary string, details map[string]any) {
	s.logActivity(r.Context(), userIDFromReq(r), userEmailFromReq(r), actionType, mediaType, title, tmdbID, summary, details)
}

func (s *Service) loadHiddenSet(ctx context.Context) map[string]bool {
	if s == nil || s.store == nil {
		return nil
	}
	items, err := s.store.ListHiddenMedia(ctx)
	if err != nil || len(items) == 0 {
		return nil
	}
	out := make(map[string]bool, len(items))
	for _, h := range items {
		out[hiddenMediaKey(h.MediaType, h.TMDBID)] = true
	}
	return out
}

func filterHiddenDiscoverItems(items []DiscoverItem, hidden map[string]bool) []DiscoverItem {
	if len(items) == 0 || len(hidden) == 0 {
		return items
	}
	out := make([]DiscoverItem, 0, len(items))
	for _, it := range items {
		if it.TMDBID > 0 && hidden[hiddenMediaKey(it.MediaType, it.TMDBID)] {
			continue
		}
		out = append(out, it)
	}
	return out
}

func filterHiddenWatchlistItems(items []WatchlistItem, hidden map[string]bool) []WatchlistItem {
	if len(items) == 0 || len(hidden) == 0 {
		return items
	}
	out := make([]WatchlistItem, 0, len(items))
	for _, it := range items {
		if it.TMDBID > 0 && hidden[hiddenMediaKey(it.MediaType, it.TMDBID)] {
			continue
		}
		out = append(out, it)
	}
	return out
}

func filterHiddenForYouResponse(resp *ForYouResponse, hidden map[string]bool) {
	if resp == nil || len(hidden) == 0 {
		return
	}
	keptSections := make([]ForYouSection, 0, len(resp.Sections))
	for _, sec := range resp.Sections {
		sec.Items = filterHiddenDiscoverItems(sec.Items, hidden)
		if len(sec.Items) > 0 {
			keptSections = append(keptSections, sec)
		}
	}
	resp.Sections = keptSections
}

// safeDeleteMediaFile deletes a media file ONLY when its cleaned path lies strictly inside
// the configured MediaRoot (e.g. /media) and removes an empty immediate movie/season subfolder.
func (s *Service) safeDeleteMediaFile(ctx context.Context, filePath string) bool {
	fp := strings.TrimSpace(filePath)
	if fp == "" {
		return false
	}
	cfg := s.resolver.Resolve(ctx)
	root := filepath.Clean(cfg.MediaRoot)
	cleanFP := filepath.Clean(fp)
	if root == "" || root == "/" || !strings.HasPrefix(cleanFP, root+string(filepath.Separator)) {
		return false
	}
	if rmErr := os.Remove(cleanFP); rmErr == nil || errors.Is(rmErr, os.ErrNotExist) {
		parent := filepath.Dir(cleanFP)
		grandparent := filepath.Dir(parent)
		if grandparent != root && strings.HasPrefix(parent, root+string(filepath.Separator)) {
			_ = os.Remove(parent)
		}
		return true
	}
	return false
}

func formatLibraryItemDisplayTitle(item *CinemaLibraryItem) string {
	if item == nil {
		return ""
	}
	title := strings.TrimSpace(item.Title)
	if item.MediaType == "tv" && item.SeasonNumber > 0 && item.EpisodeNumber > 0 {
		epLabel := fmt.Sprintf("S%02dE%02d", item.SeasonNumber, item.EpisodeNumber)
		if strings.TrimSpace(item.EpisodeTitle) != "" {
			return fmt.Sprintf("%s %s — %s", title, epLabel, strings.TrimSpace(item.EpisodeTitle))
		}
		return fmt.Sprintf("%s %s", title, epLabel)
	}
	if item.Year > 0 {
		return fmt.Sprintf("%s (%d)", title, item.Year)
	}
	return title
}

// findOriginalNZBMetadata looks up download history (usenet jobs + download activities) to identify
// the original NZB title, GUID, and indexer for a downloaded library item so re-download blocklists it.
func (s *Service) findOriginalNZBMetadata(ctx context.Context, item *CinemaLibraryItem) (nzbTitle, nzbGUID, indexer string) {
	if item == nil || s.store == nil {
		return "", "", ""
	}
	cleanPath := filepath.Clean(strings.TrimSpace(item.FilePath))
	if jobs, err := s.store.ListUsenetJobs(ctx, 500); err == nil {
		for _, j := range jobs {
			pathMatch := cleanPath != "" && cleanPath != "." && filepath.Clean(strings.TrimSpace(j.OutputPath)) == cleanPath
			idMatch := item.TMDBID > 0 && j.TMDBID == item.TMDBID && strings.EqualFold(j.MediaType, item.MediaType) &&
				(item.MediaType != "tv" || (j.SeasonNumber == item.SeasonNumber && j.EpisodeNumber == item.EpisodeNumber))
			if pathMatch || idMatch {
				if j.ReleaseTitle != "" {
					nzbTitle = j.ReleaseTitle
				}
				if j.IndexerName != "" {
					indexer = j.IndexerName
				}
				if nzbTitle != "" {
					break
				}
			}
		}
	}
	if acts, err := s.store.ListDownloadActivities(ctx, 500); err == nil {
		for _, a := range acts {
			if item.TMDBID > 0 && a.TMDBID == item.TMDBID && strings.EqualFold(a.MediaType, item.MediaType) {
				if nzbTitle == "" && a.NZBName != "" {
					nzbTitle = a.NZBName
				}
				if indexer == "" && a.IndexerName != "" {
					indexer = a.IndexerName
				}
				if nzbTitle != "" && indexer != "" {
					break
				}
			}
		}
	}
	return strings.TrimSpace(nzbTitle), strings.TrimSpace(nzbGUID), strings.TrimSpace(indexer)
}

func (s *Service) handleRedownloadLibraryItem(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "library item id required")
		return
	}
	ctx := r.Context()
	item, err := s.store.GetLibraryItem(ctx, id)
	if err != nil || item == nil {
		writeJSONError(w, http.StatusNotFound, "library item not found")
		return
	}

	// 1. Identify original NZB metadata & file release signature BEFORE deleting the file
	nzbTitle, nzbGUID, indexer := s.findOriginalNZBMetadata(ctx, item)
	releaseSig := ExtractReleaseSignature(item.FilePath)
	if nzbTitle == "" && item.FilePath != "" {
		base := filepath.Base(item.FilePath)
		nzbTitle = strings.TrimSuffix(base, filepath.Ext(base))
	}

	// 2. Safely remove file from disk & delete local library row
	fileDeleted := s.safeDeleteMediaFile(ctx, item.FilePath)
	if err := s.store.DeleteLibraryItem(ctx, id); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// 3. Record release into core.nzb_blocklist AND core.release_blocklist so Native Usenet skips it
	actor := userEmailFromReq(r)
	if actor == "" {
		actor = userIDFromReq(r)
	}
	blEntry := &NZBBlocklistEntry{
		MediaType:        item.MediaType,
		TMDBID:           item.TMDBID,
		Season:           item.SeasonNumber,
		Episode:          item.EpisodeNumber,
		NZBGUID:          nzbGUID,
		NZBTitle:         nzbTitle,
		Indexer:          indexer,
		ReleaseSignature: releaseSig,
		Reason:           "User requested re-download (bad/unwanted release)",
		CreatedBy:        actor,
	}
	_ = s.store.AddNZBBlocklist(ctx, blEntry)
	if nzbTitle != "" || nzbGUID != "" {
		_ = s.store.AddReleaseBlocklist(ctx, &ReleaseBlocklistEntry{
			MediaType:    item.MediaType,
			TMDBID:       item.TMDBID,
			Season:       item.SeasonNumber,
			Episode:      item.EpisodeNumber,
			ReleaseTitle: nzbTitle,
			IndexerName:  indexer,
			NZBGUID:      nzbGUID,
			Reason:       "User requested re-download",
		})
	}
	if s.newznab != nil {
		s.newznab.ClearSearchCache()
	}

	s.invalidateLibraryCache()
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "library.updated", Data: map[string]any{"deleted_id": id, "redownload": true}})
	}

	// 4. Immediately search Newznab (excluding blocklisted releases) and queue best alternate release
	var activity *DownloadActivity
	if s.pipeline != nil && (item.TMDBID > 0 || strings.TrimSpace(item.Title) != "") {
		act, dlErr := s.pipeline.StartDownload(ctx, RequestTitleInput{
			TMDBID:        item.TMDBID,
			MediaType:     item.MediaType,
			Title:         item.Title,
			Year:          item.Year,
			PosterURL:     item.PosterURL,
			SeasonNumber:  item.SeasonNumber,
			EpisodeNumber: item.EpisodeNumber,
			SearchNow:     true,
		}, userIDFromReq(r))
		if dlErr == nil {
			activity = act
		}
	}

	dispTitle := formatLibraryItemDisplayTitle(item)
	details := map[string]any{
		"library_item_id":   id,
		"file_deleted":      fileDeleted,
		"blocked_nzb_title": nzbTitle,
		"blocked_nzb_guid":  nzbGUID,
		"blocked_indexer":   indexer,
		"release_signature": releaseSig,
	}
	if activity != nil {
		details["download_activity_id"] = activity.ID
	}
	s.logActivityFromReq(
		r,
		ActivityRedownload,
		item.MediaType,
		dispTitle,
		item.TMDBID,
		fmt.Sprintf("Re-downloading %s (blocklisted previous release)", dispTitle),
		details,
	)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":           true,
		"id":           id,
		"file_deleted": fileDeleted,
		"blocklisted":  blEntry,
		"activity":     activity,
	})
}

func (s *Service) handleUnmonitorDeleteLibraryItem(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "library item id required")
		return
	}
	ctx := r.Context()
	item, err := s.store.GetLibraryItem(ctx, id)
	if err != nil || item == nil {
		writeJSONError(w, http.StatusNotFound, "library item not found")
		return
	}

	// 1. Safely remove file from disk & delete local library row
	fileDeleted := s.safeDeleteMediaFile(ctx, item.FilePath)
	if err := s.store.DeleteLibraryItem(ctx, id); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// 2. Remove from Watchlist so it will NOT auto-download again
	watchlistRemoved := false
	if item.TMDBID > 0 {
		if wlItems, wlErr := s.store.ListWatchlistItems(ctx, "all"); wlErr == nil {
			for _, wl := range wlItems {
				if wl.TMDBID == item.TMDBID && strings.EqualFold(wl.MediaType, item.MediaType) {
					if delErr := s.store.DeleteWatchlistItem(ctx, wl.ID); delErr == nil {
						watchlistRemoved = true
					}
				}
			}
		}
	}

	// 3. Un-monitor TV series / season so it will NOT re-grab automatically
	tvUnmonitored := false
	if item.MediaType == "tv" && item.TMDBID > 0 {
		ms, _ := s.store.GetMonitoredSeries(ctx, item.TMDBID)
		if ms != nil {
			updated := false
			if item.SeasonNumber > 0 && len(ms.Seasons) > 0 {
				anyStillMonitored := false
				for i := range ms.Seasons {
					if ms.Seasons[i].SeasonNumber == item.SeasonNumber {
						ms.Seasons[i].Monitored = false
						updated = true
					}
					if ms.Seasons[i].Monitored {
						anyStillMonitored = true
					}
				}
				if !anyStillMonitored {
					ms.MonitorMode = "none"
					updated = true
				}
			} else {
				ms.MonitorMode = "none"
				for i := range ms.Seasons {
					ms.Seasons[i].Monitored = false
				}
				updated = true
			}
			if updated {
				_ = s.store.UpsertMonitoredSeries(ctx, ms)
				tvUnmonitored = true
			}
		} else {
			_ = s.store.UpsertMonitoredSeries(ctx, &MonitoredSeries{
				TMDBID:      item.TMDBID,
				Title:       item.Title,
				MonitorMode: "none",
				Seasons:     []MonitoredSeasonState{},
			})
			tvUnmonitored = true
		}
	}

	s.invalidateLibraryCache()
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "library.updated", Data: map[string]any{"deleted_id": id, "unmonitored": true}})
	}

	dispTitle := formatLibraryItemDisplayTitle(item)
	s.logActivityFromReq(
		r,
		ActivityUnmonitorDelete,
		item.MediaType,
		dispTitle,
		item.TMDBID,
		fmt.Sprintf("Deleted & un-monitored %s", dispTitle),
		map[string]any{
			"library_item_id":   id,
			"file_deleted":      fileDeleted,
			"watchlist_removed": watchlistRemoved,
			"tv_unmonitored":    tvUnmonitored,
		},
	)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"id":                id,
		"file_deleted":      fileDeleted,
		"watchlist_removed": watchlistRemoved,
		"tv_unmonitored":    tvUnmonitored,
	})
}

func (s *Service) handlePostWatchDecision(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "library item id required")
		return
	}
	var in struct {
		Action      string  `json:"action"` // "keep" | "delete"
		PositionSec float64 `json:"position_sec"`
		DurationSec float64 `json:"duration_sec"`
		Completed   bool    `json:"completed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid post-watch payload")
		return
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action != "keep" && action != "delete" {
		writeJSONError(w, http.StatusBadRequest, "action must be keep or delete")
		return
	}

	ctx := r.Context()
	item, err := s.store.GetLibraryItem(ctx, id)
	if err != nil || item == nil {
		writeJSONError(w, http.StatusNotFound, "library item not found")
		return
	}
	dispTitle := formatLibraryItemDisplayTitle(item)

	if action == "keep" {
		s.logActivityFromReq(
			r,
			ActivityKeepWatched,
			item.MediaType,
			dispTitle,
			item.TMDBID,
			fmt.Sprintf("Kept %s", dispTitle),
			map[string]any{
				"library_item_id": id,
				"position_sec":    in.PositionSec,
				"duration_sec":    in.DurationSec,
				"completed":       in.Completed,
			},
		)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "action": "keep"})
		return
	}

	fileDeleted := s.safeDeleteMediaFile(ctx, item.FilePath)
	if err := s.store.DeleteLibraryItem(ctx, id); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateLibraryCache()
	if s.crossRef != nil {
		s.crossRef.InvalidateLocal()
	}
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "library.updated", Data: map[string]any{"deleted_id": id}})
	}
	s.logActivityFromReq(
		r,
		ActivityDeleteWatched,
		item.MediaType,
		dispTitle,
		item.TMDBID,
		fmt.Sprintf("Deleted %s after watching", dispTitle),
		map[string]any{
			"library_item_id": id,
			"file_deleted":    fileDeleted,
			"position_sec":    in.PositionSec,
			"duration_sec":    in.DurationSec,
			"completed":       in.Completed,
		},
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"id":           id,
		"action":       "delete",
		"file_deleted": fileDeleted,
	})
}

func (s *Service) handleListHiddenMedia(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListHiddenMedia(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Service) handleHideMedia(w http.ResponseWriter, r *http.Request) {
	var in struct {
		MediaType  string `json:"media_type"`
		TMDBID     int    `json:"tmdb_id"`
		Title      string `json:"title"`
		Year       int    `json:"year"`
		PosterPath string `json:"poster_path"`
		PosterURL  string `json:"poster_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid hide payload")
		return
	}
	mt := strings.ToLower(strings.TrimSpace(in.MediaType))
	if (mt != "movie" && mt != "tv") || in.TMDBID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "media_type (movie|tv) and tmdb_id > 0 required")
		return
	}
	poster := strings.TrimSpace(in.PosterPath)
	if poster == "" {
		poster = strings.TrimSpace(in.PosterURL)
	}
	hiddenBy := userEmailFromReq(r)
	if hiddenBy == "" {
		hiddenBy = userIDFromReq(r)
	}
	title := strings.TrimSpace(in.Title)
	item := &HiddenMediaItem{
		MediaType:  mt,
		TMDBID:     in.TMDBID,
		Title:      title,
		Year:       in.Year,
		PosterPath: poster,
		HiddenBy:   hiddenBy,
	}
	if err := s.store.UpsertHiddenMedia(r.Context(), item); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	label := title
	if label == "" {
		label = fmt.Sprintf("%s #%d", mt, in.TMDBID)
	}
	s.logActivityFromReq(
		r,
		ActivityHide,
		mt,
		label,
		in.TMDBID,
		fmt.Sprintf("Hid %s from Discover", label),
		map[string]any{"year": in.Year},
	)
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "hidden.updated", Data: item})
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "item": item})
}

func (s *Service) handleUnhideMedia(w http.ResponseWriter, r *http.Request) {
	mt := strings.ToLower(strings.TrimSpace(r.PathValue("mediaType")))
	tmdbID, err := strconv.Atoi(strings.TrimSpace(r.PathValue("tmdbId")))
	if (mt != "movie" && mt != "tv") || err != nil || tmdbID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "media_type (movie|tv) and valid tmdb_id required")
		return
	}
	removed, delErr := s.store.DeleteHiddenMedia(r.Context(), mt, tmdbID)
	if delErr != nil && !errors.Is(delErr, ErrNotFound) {
		writeJSONError(w, http.StatusInternalServerError, delErr.Error())
		return
	}
	label := fmt.Sprintf("%s #%d", mt, tmdbID)
	if removed != nil && strings.TrimSpace(removed.Title) != "" {
		label = strings.TrimSpace(removed.Title)
	}
	s.logActivityFromReq(
		r,
		ActivityUnhide,
		mt,
		label,
		tmdbID,
		fmt.Sprintf("Restored %s to Discover", label),
		nil,
	)
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "hidden.updated", Data: map[string]any{"media_type": mt, "tmdb_id": tmdbID, "restored": true}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "media_type": mt, "tmdb_id": tmdbID})
}

func (s *Service) handleListActivityLog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	category := strings.TrimSpace(q.Get("category"))
	search := strings.TrimSpace(q.Get("q"))
	limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
	if limit <= 0 {
		limit = 150
	}
	items, err := s.store.ListActivityLog(r.Context(), category, search, limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Service) handleListNZBBlocklist(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.ListNZBBlocklist(r.Context(), 200)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Service) handleDeleteNZBBlocklist(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "blocklist id required")
		return
	}
	if err := s.store.DeleteNZBBlocklist(r.Context(), id); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.newznab != nil {
		s.newznab.ClearSearchCache()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}
