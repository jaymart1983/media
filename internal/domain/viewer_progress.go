package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

// ViewerWatchProgress stores an independent per-viewer resume position and watched flag.
type ViewerWatchProgress struct {
	ViewerID      string     `json:"viewer_id"`
	LibraryItemID string     `json:"library_item_id"`
	PositionSec   float64    `json:"position_sec"`
	DurationSec   float64    `json:"duration_sec"`
	Watched       bool       `json:"watched"`
	WatchedAt     *time.Time `json:"watched_at,omitempty"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// ViewerStatusBadge is the compact per-viewer status hydrated onto library movies & episodes.
type ViewerStatusBadge struct {
	ViewerID    string  `json:"viewer_id"`
	Name        string  `json:"name"`
	Initials    string  `json:"initials"`
	Color       string  `json:"color"`
	PositionSec float64 `json:"position_sec"`
	DurationSec float64 `json:"duration_sec"`
	Watched     bool    `json:"watched"`
	InProgress  bool    `json:"in_progress"`
}

// ViewerInitials returns the first 2 uppercase alphanumeric characters of a viewer's name.
func ViewerInitials(name string) string {
	cleaned := strings.TrimSpace(name)
	if cleaned == "" {
		return "??"
	}
	runes := make([]rune, 0, 2)
	for _, r := range cleaned {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			runes = append(runes, unicode.ToUpper(r))
			if len(runes) == 2 {
				break
			}
		}
	}
	if len(runes) == 0 {
		for _, r := range cleaned {
			runes = append(runes, unicode.ToUpper(r))
			if len(runes) == 2 {
				break
			}
		}
	}
	return string(runes)
}

// IsViewerInProgress reports whether a viewer has a meaningful unfinished resume position.
func IsViewerInProgress(positionSec, durationSec float64, watched bool) bool {
	if watched || positionSec < 10 {
		return false
	}
	if durationSec > 0 && positionSec >= durationSec*0.90 {
		return false
	}
	return true
}

// ExpandGroupMemberIDs returns deduplicated, valid member viewer IDs for a group viewer (excluding self).
func ExpandGroupMemberIDs(viewer *HouseholdViewer, allViewers []HouseholdViewer) []string {
	if viewer == nil || len(viewer.MemberViewerIDs) == 0 {
		return nil
	}
	valid := make(map[string]bool, len(allViewers))
	for _, v := range allViewers {
		if v.ID != "" && v.ID != viewer.ID {
			valid[v.ID] = true
		}
	}
	seen := make(map[string]bool, len(viewer.MemberViewerIDs))
	out := make([]string, 0, len(viewer.MemberViewerIDs))
	for _, mid := range viewer.MemberViewerIDs {
		mid = strings.TrimSpace(mid)
		if mid == "" || mid == viewer.ID || seen[mid] {
			continue
		}
		if len(valid) > 0 && !valid[mid] {
			continue
		}
		seen[mid] = true
		out = append(out, mid)
	}
	return out
}

func (s *Service) setActiveViewerSession(userID, libraryItemID, viewerID string) {
	if s == nil || strings.TrimSpace(libraryItemID) == "" || strings.TrimSpace(viewerID) == "" {
		return
	}
	key := strings.TrimSpace(userID) + ":" + strings.TrimSpace(libraryItemID)
	s.activeViewerMu.Lock()
	if s.activeViewerByKey == nil {
		s.activeViewerByKey = make(map[string]string)
	}
	s.activeViewerByKey[key] = strings.TrimSpace(viewerID)
	s.activeViewerMu.Unlock()
}

func (s *Service) getActiveViewerSession(userID, libraryItemID string) string {
	if s == nil || strings.TrimSpace(libraryItemID) == "" {
		return ""
	}
	key := strings.TrimSpace(userID) + ":" + strings.TrimSpace(libraryItemID)
	s.activeViewerMu.RLock()
	vid := s.activeViewerByKey[key]
	s.activeViewerMu.RUnlock()
	return vid
}

// buildViewerStatusMap loads all viewers and viewer_watch_progress rows and builds a lookup map:
// library_item_id -> ordered []ViewerStatusBadge (only viewers with watched or in_progress state).
func (s *Service) buildViewerStatusMap(ctx context.Context) map[string][]ViewerStatusBadge {
	out := make(map[string][]ViewerStatusBadge)
	if s == nil || s.store == nil {
		return out
	}
	viewers, err := s.store.ListHouseholdViewers(ctx)
	if err != nil || len(viewers) == 0 {
		return out
	}
	rows, err := s.store.ListAllViewerWatchProgress(ctx)
	if err != nil || len(rows) == 0 {
		return out
	}
	return BuildViewerStatusMapFromData(viewers, rows)
}

// BuildViewerStatusMapFromData constructs per-item ViewerStatusBadge slices ordered by viewer sort_order.
func BuildViewerStatusMapFromData(viewers []HouseholdViewer, rows []ViewerWatchProgress) map[string][]ViewerStatusBadge {
	out := make(map[string][]ViewerStatusBadge)
	if len(viewers) == 0 || len(rows) == 0 {
		return out
	}
	byItemViewer := make(map[string]map[string]ViewerWatchProgress)
	for _, r := range rows {
		if r.LibraryItemID == "" || r.ViewerID == "" {
			continue
		}
		if byItemViewer[r.LibraryItemID] == nil {
			byItemViewer[r.LibraryItemID] = make(map[string]ViewerWatchProgress)
		}
		byItemViewer[r.LibraryItemID][r.ViewerID] = r
	}
	for itemID, vMap := range byItemViewer {
		badges := make([]ViewerStatusBadge, 0, len(vMap))
		for _, v := range viewers {
			p, ok := vMap[v.ID]
			if !ok {
				continue
			}
			inProg := IsViewerInProgress(p.PositionSec, p.DurationSec, p.Watched)
			if !p.Watched && !inProg {
				continue
			}
			badges = append(badges, ViewerStatusBadge{
				ViewerID:    v.ID,
				Name:        v.Name,
				Initials:    ViewerInitials(v.Name),
				Color:       v.AvatarColor,
				PositionSec: p.PositionSec,
				DurationSec: p.DurationSec,
				Watched:     p.Watched,
				InProgress:  inProg,
			})
		}
		if len(badges) > 0 {
			out[itemID] = badges
		}
	}
	return out
}

func (s *Service) buildViewerStatusesForItem(ctx context.Context, libraryItemID string) []ViewerStatusBadge {
	if s == nil || s.store == nil || strings.TrimSpace(libraryItemID) == "" {
		return []ViewerStatusBadge{}
	}
	viewers, err := s.store.ListHouseholdViewers(ctx)
	if err != nil || len(viewers) == 0 {
		return []ViewerStatusBadge{}
	}
	rows, err := s.store.ListViewerWatchProgressByItem(ctx, libraryItemID)
	if err != nil || len(rows) == 0 {
		return []ViewerStatusBadge{}
	}
	m := BuildViewerStatusMapFromData(viewers, rows)
	if badges, ok := m[libraryItemID]; ok {
		return badges
	}
	return []ViewerStatusBadge{}
}

func attachViewerStatusesToItems(items []CinemaLibraryItem, statusMap map[string][]ViewerStatusBadge) {
	if len(statusMap) == 0 {
		return
	}
	for i := range items {
		if badges, ok := statusMap[items[i].ID]; ok && len(badges) > 0 {
			cp := make([]ViewerStatusBadge, len(badges))
			copy(cp, badges)
			items[i].ViewerStatuses = cp
		}
	}
}

func attachViewerStatusesToShows(shows []TVShowGroup, viewers []HouseholdViewer, statusMap map[string][]ViewerStatusBadge) {
	if len(statusMap) == 0 || len(viewers) == 0 {
		return
	}
	for si := range shows {
		totalEps := 0
		watchedByViewer := make(map[string]int)
		inProgByViewer := make(map[string]ViewerStatusBadge)

		for sei := range shows[si].Seasons {
			eps := shows[si].Seasons[sei].Episodes
			for ei := range eps {
				totalEps++
				badges := statusMap[eps[ei].ID]
				if len(badges) > 0 {
					cp := make([]ViewerStatusBadge, len(badges))
					copy(cp, badges)
					eps[ei].ViewerStatuses = cp
					for _, b := range badges {
						if b.Watched {
							watchedByViewer[b.ViewerID]++
						} else if b.InProgress {
							inProgByViewer[b.ViewerID] = b
						}
					}
				}
			}
		}
		if totalEps == 0 {
			continue
		}
		showBadges := make([]ViewerStatusBadge, 0)
		for _, v := range viewers {
			wCount := watchedByViewer[v.ID]
			ip, hasIP := inProgByViewer[v.ID]
			if wCount == totalEps {
				showBadges = append(showBadges, ViewerStatusBadge{
					ViewerID: v.ID,
					Name:     v.Name,
					Initials: ViewerInitials(v.Name),
					Color:    v.AvatarColor,
					Watched:  true,
				})
			} else if hasIP || wCount > 0 {
				showBadges = append(showBadges, ViewerStatusBadge{
					ViewerID:    v.ID,
					Name:        v.Name,
					Initials:    ViewerInitials(v.Name),
					Color:       v.AvatarColor,
					PositionSec: ip.PositionSec,
					DurationSec: ip.DurationSec,
					InProgress:  true,
				})
			}
		}
		if len(showBadges) > 0 {
			shows[si].ViewerStatuses = showBadges
		}
	}
}

// recordViewerProgressWithRollDown persists a viewer's progress for libraryItemID and,
// when watched becomes true, rolls watched=true down to every member in viewer.MemberViewerIDs.
func (s *Service) recordViewerProgressWithRollDown(ctx context.Context, viewerID, libraryItemID string, posSec, durSec float64, watched bool) (*ViewerWatchProgress, error) {
	viewerID = strings.TrimSpace(viewerID)
	libraryItemID = strings.TrimSpace(libraryItemID)
	if viewerID == "" || libraryItemID == "" {
		return nil, fmt.Errorf("viewer_id and library_item_id required")
	}
	now := time.Now().UTC()
	var watchedAt *time.Time
	if watched {
		watchedAt = &now
	}
	entry := &ViewerWatchProgress{
		ViewerID:      viewerID,
		LibraryItemID: libraryItemID,
		PositionSec:   posSec,
		DurationSec:   durSec,
		Watched:       watched,
		WatchedAt:     watchedAt,
		UpdatedAt:     now,
	}
	if err := s.store.UpsertViewerWatchProgress(ctx, entry); err != nil {
		return nil, err
	}

	if watched {
		allViewers, err := s.store.ListHouseholdViewers(ctx)
		if err == nil {
			var srcViewer *HouseholdViewer
			for i := range allViewers {
				if allViewers[i].ID == viewerID {
					srcViewer = &allViewers[i]
					break
				}
			}
			for _, memberID := range ExpandGroupMemberIDs(srcViewer, allViewers) {
				memberEntry := &ViewerWatchProgress{
					ViewerID:      memberID,
					LibraryItemID: libraryItemID,
					PositionSec:   posSec,
					DurationSec:   durSec,
					Watched:       true,
					WatchedAt:     watchedAt,
					UpdatedAt:     now,
				}
				_ = s.store.UpsertViewerWatchProgress(ctx, memberEntry)
			}
		}
	}
	return entry, nil
}

func (s *Service) handleGetItemViewerStatuses(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "library item id required")
		return
	}
	statuses := s.buildViewerStatusesForItem(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"viewer_statuses": statuses})
}

func (s *Service) handleBranchWatchProgress(w http.ResponseWriter, r *http.Request) {
	itemID := strings.TrimSpace(r.PathValue("id"))
	if itemID == "" {
		writeJSONError(w, http.StatusBadRequest, "library item id required")
		return
	}
	var in struct {
		FromViewerID string   `json:"from_viewer_id"`
		ToViewerID   string   `json:"to_viewer_id"`
		PositionSec  *float64 `json:"position_sec"`
		DurationSec  *float64 `json:"duration_sec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid branch payload")
		return
	}
	toID := strings.TrimSpace(in.ToViewerID)
	fromID := strings.TrimSpace(in.FromViewerID)
	if toID == "" {
		writeJSONError(w, http.StatusBadRequest, "to_viewer_id is required")
		return
	}

	ctx := r.Context()
	toViewer, err := s.store.GetHouseholdViewer(ctx, toID)
	if err != nil || toViewer == nil {
		writeJSONError(w, http.StatusNotFound, "target viewer not found")
		return
	}

	var posSec, durSec float64
	if fromID != "" {
		if src, srcErr := s.store.GetViewerWatchProgress(ctx, fromID, itemID); srcErr == nil && src != nil {
			posSec = src.PositionSec
			durSec = src.DurationSec
		}
	}
	if in.PositionSec != nil && *in.PositionSec >= 0 {
		posSec = *in.PositionSec
	}
	if in.DurationSec != nil && *in.DurationSec > 0 {
		durSec = *in.DurationSec
	}
	if durSec <= 0 {
		if li, liErr := s.store.GetLibraryItem(ctx, itemID); liErr == nil && li != nil {
			durSec = li.DurationSec
		}
	}

	now := time.Now().UTC()
	branched := &ViewerWatchProgress{
		ViewerID:      toID,
		LibraryItemID: itemID,
		PositionSec:   posSec,
		DurationSec:   durSec,
		Watched:       false,
		WatchedAt:     nil,
		UpdatedAt:     now,
	}
	if err := s.store.UpsertViewerWatchProgress(ctx, branched); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Bind active playback session to target viewer so subsequent native/web ticks update toViewer only!
	s.setActiveViewerSession(userIDFromReq(r), itemID, toID)

	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "watch_progress.updated", Data: map[string]any{"library_item_id": itemID, "viewer_id": toID}})
	}

	statuses := s.buildViewerStatusesForItem(ctx, itemID)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"progress":        branched,
		"viewer_statuses": statuses,
	})
}

func (s *Service) handleToggleWatched(w http.ResponseWriter, r *http.Request) {
	itemID := strings.TrimSpace(r.PathValue("id"))
	if itemID == "" {
		writeJSONError(w, http.StatusBadRequest, "library item id required")
		return
	}
	var in struct {
		ViewerID string `json:"viewer_id"`
		Watched  bool   `json:"watched"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid watched toggle payload")
		return
	}
	viewerID := strings.TrimSpace(in.ViewerID)
	if viewerID == "" {
		writeJSONError(w, http.StatusBadRequest, "viewer_id is required")
		return
	}

	ctx := r.Context()
	viewer, err := s.store.GetHouseholdViewer(ctx, viewerID)
	if err != nil || viewer == nil {
		writeJSONError(w, http.StatusNotFound, "viewer not found")
		return
	}
	item, _ := s.store.GetLibraryItem(ctx, itemID)
	durSec := 0.0
	dispTitle := itemID
	mediaType := "movie"
	tmdbID := 0
	if item != nil {
		durSec = item.DurationSec
		dispTitle = formatLibraryItemDisplayTitle(item)
		mediaType = item.MediaType
		tmdbID = item.TMDBID
	}
	posSec := 0.0
	if in.Watched && durSec > 0 {
		posSec = durSec
	}

	entry, err := s.recordViewerProgressWithRollDown(ctx, viewerID, itemID, posSec, durSec, in.Watched)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	verb := "Marked watched"
	if !in.Watched {
		verb = "Marked unwatched"
	}
	s.logActivityFromReq(
		r,
		ActivityKeepWatched,
		mediaType,
		dispTitle,
		tmdbID,
		fmt.Sprintf("%s %s for %s", verb, dispTitle, viewer.Name),
		map[string]any{"viewer_id": viewerID, "viewer_name": viewer.Name, "watched": in.Watched},
	)
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "watch_progress.updated", Data: map[string]any{"library_item_id": itemID, "viewer_id": viewerID}})
	}

	statuses := s.buildViewerStatusesForItem(ctx, itemID)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"progress":        entry,
		"viewer_statuses": statuses,
	})
}

func (s *Service) handleBulkToggleTVWatched(w http.ResponseWriter, r *http.Request) {
	tmdbID, err := strconv.Atoi(strings.TrimSpace(r.PathValue("tmdbId")))
	if err != nil || tmdbID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "valid tmdbId is required")
		return
	}
	var in struct {
		ViewerID     string `json:"viewer_id"`
		Watched      bool   `json:"watched"`
		SeasonNumber int    `json:"season_number"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid bulk watched payload")
		return
	}
	viewerID := strings.TrimSpace(in.ViewerID)
	if viewerID == "" {
		writeJSONError(w, http.StatusBadRequest, "viewer_id is required")
		return
	}

	ctx := r.Context()
	viewer, err := s.store.GetHouseholdViewer(ctx, viewerID)
	if err != nil || viewer == nil {
		writeJSONError(w, http.StatusNotFound, "viewer not found")
		return
	}
	_, tvEps, err := s.loadCachedLibrarySnapshot(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	updated := 0
	showTitle := fmt.Sprintf("TV #%d", tmdbID)
	for _, ep := range tvEps {
		if ep.TMDBID != tmdbID {
			continue
		}
		if showTitle == fmt.Sprintf("TV #%d", tmdbID) && ep.Title != "" {
			showTitle = ep.Title
		}
		if in.SeasonNumber > 0 && ep.SeasonNumber != in.SeasonNumber {
			continue
		}
		posSec := 0.0
		if in.Watched && ep.DurationSec > 0 {
			posSec = ep.DurationSec
		}
		if _, upErr := s.recordViewerProgressWithRollDown(ctx, viewerID, ep.ID, posSec, ep.DurationSec, in.Watched); upErr == nil {
			updated++
		}
	}

	scope := showTitle
	if in.SeasonNumber > 0 {
		scope = fmt.Sprintf("%s Season %d", showTitle, in.SeasonNumber)
	}
	verb := "Marked watched"
	if !in.Watched {
		verb = "Marked unwatched"
	}
	s.logActivityFromReq(
		r,
		ActivityKeepWatched,
		"tv",
		scope,
		tmdbID,
		fmt.Sprintf("%s %s (%d episodes) for %s", verb, scope, updated, viewer.Name),
		map[string]any{"viewer_id": viewerID, "viewer_name": viewer.Name, "watched": in.Watched, "season_number": in.SeasonNumber, "updated_count": updated},
	)
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "watch_progress.updated", Data: map[string]any{"tmdb_id": tmdbID, "viewer_id": viewerID}})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"updated_count": updated,
	})
}

// strconv helper check
func init() {
	_ = errors.New
}
