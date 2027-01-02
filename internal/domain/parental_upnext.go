package domain

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

// ActivityParentalAlert is the canonical activity_log action_type for out-of-policy playback.
const ActivityParentalAlert = "parental_alert"

var movieRatingOrder = map[string]int{
	"G":     1,
	"PG":    2,
	"PG-13": 3,
	"R":     4,
	"NC-17": 5,
}

var tvRatingOrder = map[string]int{
	"TV-Y":  1,
	"TV-Y7": 2,
	"TV-G":  3,
	"TV-PG": 4,
	"TV-14": 5,
	"TV-MA": 6,
}

var movieToTVRating = map[string]string{
	"G":     "TV-G",
	"PG":    "TV-PG",
	"PG-13": "TV-14",
	"R":     "TV-MA",
	"NC-17": "TV-MA",
}

var tvToMovieRating = map[string]string{
	"TV-Y":  "G",
	"TV-Y7": "G",
	"TV-G":  "G",
	"TV-PG": "PG",
	"TV-14": "PG-13",
	"TV-MA": "R",
}

var matureFallbackGenres = map[string]bool{
	"horror":   true,
	"thriller": true,
	"crime":    true,
	"war":      true,
}

// EffectiveViewerMaxRating returns the viewer's configured max rating for movie or tv.
func EffectiveViewerMaxRating(v *HouseholdViewer, mediaType string) string {
	if v == nil {
		return ""
	}
	if strings.EqualFold(mediaType, "tv") {
		if r := strings.ToUpper(strings.TrimSpace(v.MaxTVRating)); r != "" {
			return r
		}
		legacy := strings.ToUpper(strings.TrimSpace(v.MaxRating))
		if _, ok := tvRatingOrder[legacy]; ok {
			return legacy
		}
		if mapped, ok := movieToTVRating[legacy]; ok {
			return mapped
		}
		return ""
	}
	if r := strings.ToUpper(strings.TrimSpace(v.MaxMovieRating)); r != "" {
		return r
	}
	legacy := strings.ToUpper(strings.TrimSpace(v.MaxRating))
	if _, ok := movieRatingOrder[legacy]; ok {
		return legacy
	}
	if mapped, ok := tvToMovieRating[legacy]; ok {
		return mapped
	}
	return ""
}

// ViewerHasParentalRestrictions returns true when the viewer has any rating or genre restriction.
func ViewerHasParentalRestrictions(v *HouseholdViewer) bool {
	if v == nil {
		return false
	}
	return strings.TrimSpace(v.MaxMovieRating) != "" ||
		strings.TrimSpace(v.MaxTVRating) != "" ||
		strings.TrimSpace(v.MaxRating) != "" ||
		len(v.AllowedGenres) > 0 ||
		len(v.BlockedGenres) > 0
}

// CheckParentalPolicy evaluates whether an item passes a viewer's parental rating & genre rules.
// When strictUnrated is true (used for Auto-Play Next and trailer gating), strict kid profiles
// (G/PG/TV-Y/TV-Y7/TV-G/TV-PG) also reject unrated items carrying mature genres.
func CheckParentalPolicy(v *HouseholdViewer, mediaType, certification string, genres []string, strictUnrated bool) (bool, string) {
	if v == nil || !ViewerHasParentalRestrictions(v) {
		return true, ""
	}
	mt := "movie"
	if strings.EqualFold(mediaType, "tv") {
		mt = "tv"
	}

	// 1. Blocked genres check
	if len(v.BlockedGenres) > 0 && len(genres) > 0 {
		blockedSet := make(map[string]string, len(v.BlockedGenres))
		for _, bg := range v.BlockedGenres {
			k := strings.ToLower(strings.TrimSpace(bg))
			if k != "" {
				blockedSet[k] = strings.TrimSpace(bg)
			}
		}
		for _, g := range genres {
			k := strings.ToLower(strings.TrimSpace(g))
			if orig, hit := blockedSet[k]; hit {
				return false, fmt.Sprintf("Blocked genre: %s", orig)
			}
		}
	}

	// 2. Allowed genres whitelist check
	if len(v.AllowedGenres) > 0 && len(genres) > 0 {
		allowedSet := make(map[string]bool, len(v.AllowedGenres))
		for _, ag := range v.AllowedGenres {
			k := strings.ToLower(strings.TrimSpace(ag))
			if k != "" {
				allowedSet[k] = true
			}
		}
		if len(allowedSet) > 0 {
			matched := false
			for _, g := range genres {
				if allowedSet[strings.ToLower(strings.TrimSpace(g))] {
					matched = true
					break
				}
			}
			if !matched {
				return false, fmt.Sprintf("Genres (%s) outside allowed list", strings.Join(genres, ", "))
			}
		}
	}

	// 3. Rating check
	maxLimit := EffectiveViewerMaxRating(v, mt)
	cert := strings.ToUpper(strings.TrimSpace(certification))
	if maxLimit != "" {
		if mt == "tv" {
			limitRank, okLimit := tvRatingOrder[maxLimit]
			if okLimit {
				certRank, okCert := tvRatingOrder[cert]
				if !okCert {
					if mapped, ok := movieToTVRating[cert]; ok {
						certRank, okCert = tvRatingOrder[mapped]
					}
				}
				if okCert && certRank > limitRank {
					return false, fmt.Sprintf("Rated %s exceeds %s limit", cert, maxLimit)
				}
				if !okCert && strictUnrated && limitRank <= tvRatingOrder["TV-PG"] {
					for _, g := range genres {
						if matureFallbackGenres[strings.ToLower(strings.TrimSpace(g))] {
							return false, fmt.Sprintf("Unrated %s content restricted under %s limit", g, maxLimit)
						}
					}
				}
			}
		} else {
			limitRank, okLimit := movieRatingOrder[maxLimit]
			if okLimit {
				certRank, okCert := movieRatingOrder[cert]
				if !okCert {
					if mapped, ok := tvToMovieRating[cert]; ok {
						certRank, okCert = movieRatingOrder[mapped]
					}
				}
				if okCert && certRank > limitRank {
					return false, fmt.Sprintf("Rated %s exceeds %s limit", cert, maxLimit)
				}
				if !okCert && strictUnrated && limitRank <= movieRatingOrder["PG"] {
					for _, g := range genres {
						if matureFallbackGenres[strings.ToLower(strings.TrimSpace(g))] {
							return false, fmt.Sprintf("Unrated %s content restricted under %s limit", g, maxLimit)
						}
					}
				}
			}
		}
	}
	return true, ""
}

// enrichItemPolicyMetadata lazily backfills certification and collection metadata from TMDB
// if missing on an older library item row.
func (s *Service) enrichItemPolicyMetadata(ctx context.Context, item *CinemaLibraryItem) {
	if item == nil || item.TMDBID <= 0 {
		return
	}
	if item.Certification != "" && (item.MediaType == "tv" || item.CollectionID > 0) {
		return
	}
	var det *TitleDetails
	if s.discoverCache != nil {
		det, _ = s.discoverCache.Details(ctx, item.MediaType, item.TMDBID)
	} else if s.catalog != nil && s.catalog.Configured(ctx) {
		det, _ = s.catalog.Details(ctx, item.MediaType, item.TMDBID)
	}
	if det == nil {
		return
	}
	changed := false
	if item.Certification == "" && det.Certification != "" {
		item.Certification = det.Certification
		changed = true
	}
	if item.CollectionID == 0 && det.CollectionID > 0 {
		item.CollectionID = det.CollectionID
		item.CollectionName = det.CollectionName
		changed = true
	}
	if len(item.Genres) == 0 && len(det.Genres) > 0 {
		for _, g := range det.Genres {
			if g.Name != "" {
				item.Genres = append(item.Genres, g.Name)
			}
		}
		changed = true
	}
	if len(item.Similar) == 0 && len(det.Similar) > 0 {
		item.Similar = det.Similar
		changed = true
	}
	if changed && item.ID != "" {
		_ = s.store.UpsertLibraryItem(ctx, item)
	}
}

// checkAndRecordParentalAlert inspects playback start for viewerID on item and records an
// out-of-policy alert + activity_log entry + SSE broadcast without blocking playback.
func (s *Service) checkAndRecordParentalAlert(ctx context.Context, r *http.Request, viewerID string, item *CinemaLibraryItem) *ParentalAlert {
	viewerID = strings.TrimSpace(viewerID)
	if viewerID == "" || item == nil {
		return nil
	}
	viewer, err := s.store.GetHouseholdViewer(ctx, viewerID)
	if err != nil || viewer == nil || !ViewerHasParentalRestrictions(viewer) {
		return nil
	}
	s.enrichItemPolicyMetadata(ctx, item)
	allowed, reason := CheckParentalPolicy(viewer, item.MediaType, item.Certification, item.Genres, false)
	if allowed {
		return nil
	}

	// Deduplicate alerts for the same (viewer, item) within 10 minutes
	recent, _ := s.store.ListParentalAlerts(ctx, true, 40)
	cutoff := time.Now().UTC().Add(-10 * time.Minute)
	for _, existing := range recent {
		if existing.ViewerID == viewer.ID &&
			existing.LibraryItemID == item.ID &&
			existing.CreatedAt.After(cutoff) {
			cp := existing
			return &cp
		}
	}

	alert := &ParentalAlert{
		ViewerID:      viewer.ID,
		ViewerName:    viewer.Name,
		LibraryItemID: item.ID,
		Title:         item.Title,
		MediaType:     item.MediaType,
		Certification: item.Certification,
		Genres:        append([]string(nil), item.Genres...),
		Reason:        reason,
	}
	if err := s.store.CreateParentalAlert(ctx, alert); err != nil {
		s.logger.Warn("failed to record parental alert", "viewer_id", viewer.ID, "item_id", item.ID, "err", err)
		return nil
	}

	s.logActivityFromReq(
		r,
		ActivityParentalAlert,
		item.MediaType,
		item.Title,
		item.TMDBID,
		fmt.Sprintf("Parental alert for %s on \"%s\": %s", viewer.Name, item.Title, reason),
		map[string]any{
			"alert_id":      alert.ID,
			"viewer_id":     viewer.ID,
			"viewer_name":   viewer.Name,
			"certification": item.Certification,
			"genres":        item.Genres,
			"reason":        reason,
		},
	)
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "parental.alert", Data: alert})
	}
	return alert
}

// SelectUpNextRecommendation deterministically picks the next local item to auto-play:
// - TV: next chronological episode (S01E03 -> S01E04, or finale -> next season E01), viewer-safe.
// - Movies: (1) next chronological sequel in same TMDB collection; (2) best viewer-safe in-library similar/genre match preferring unwatched.
func SelectUpNextRecommendation(
	current CinemaLibraryItem,
	movies []CinemaLibraryItem,
	tvEps []CinemaLibraryItem,
	viewer *HouseholdViewer,
	watchedByViewer map[string]bool,
	collectionOrder []int,
) *UpNextRecommendation {
	viewerID := ""
	viewerName := ""
	if viewer != nil {
		viewerID = viewer.ID
		viewerName = viewer.Name
	}

	if current.MediaType == "tv" {
		showEps := make([]CinemaLibraryItem, 0)
		for _, ep := range tvEps {
			sameShow := (current.TMDBID > 0 && ep.TMDBID == current.TMDBID) ||
				(current.TMDBID == 0 && strings.EqualFold(ep.Title, current.Title))
			if sameShow {
				showEps = append(showEps, ep)
			}
		}
		sort.Slice(showEps, func(i, j int) bool {
			if showEps[i].SeasonNumber != showEps[j].SeasonNumber {
				return showEps[i].SeasonNumber < showEps[j].SeasonNumber
			}
			return showEps[i].EpisodeNumber < showEps[j].EpisodeNumber
		})
		for _, ep := range showEps {
			if ep.ID == current.ID {
				continue
			}
			isAfter := ep.SeasonNumber > current.SeasonNumber ||
				(ep.SeasonNumber == current.SeasonNumber && ep.EpisodeNumber > current.EpisodeNumber)
			if !isAfter {
				continue
			}
			if ok, _ := CheckParentalPolicy(viewer, "tv", ep.Certification, ep.Genres, true); !ok {
				continue
			}
			sub := fmt.Sprintf("S%02dE%02d", ep.SeasonNumber, ep.EpisodeNumber)
			if strings.TrimSpace(ep.EpisodeTitle) != "" {
				sub += " — " + strings.TrimSpace(ep.EpisodeTitle)
			}
			return &UpNextRecommendation{
				LibraryItemID: ep.ID,
				TMDBID:        ep.TMDBID,
				MediaType:     "tv",
				Title:         ep.Title,
				Subtitle:      sub,
				Year:          ep.Year,
				PosterURL:     ep.PosterURL,
				BackdropURL:   ep.BackdropURL,
				Certification: ep.Certification,
				DurationSec:   ep.DurationSec,
				Reason:        "Next Episode",
				ViewerID:      viewerID,
				ViewerName:    viewerName,
			}
		}
		return nil
	}

	// Movie Mode:
	// 1. Direct Sequel / Collection Priority
	if current.CollectionID > 0 {
		collMovies := make([]CinemaLibraryItem, 0)
		for _, m := range movies {
			if m.ID == current.ID {
				continue
			}
			if m.CollectionID == current.CollectionID {
				if ok, _ := CheckParentalPolicy(viewer, "movie", m.Certification, m.Genres, true); ok {
					collMovies = append(collMovies, m)
				}
			}
		}
		if len(collMovies) > 0 {
			if len(collectionOrder) > 0 {
				orderPos := make(map[int]int, len(collectionOrder))
				for idx, tid := range collectionOrder {
					orderPos[tid] = idx
				}
				curPos, hasCur := orderPos[current.TMDBID]
				if hasCur {
					var best *CinemaLibraryItem
					bestPos := 1 << 30
					for i := range collMovies {
						p, ok := orderPos[collMovies[i].TMDBID]
						if ok && p > curPos && p < bestPos {
							bestPos = p
							best = &collMovies[i]
						}
					}
					if best != nil {
						reason := "Next in Collection"
						if strings.TrimSpace(current.CollectionName) != "" {
							reason = "Next in " + strings.TrimSpace(current.CollectionName)
						}
						return movieToUpNext(*best, reason, viewerID, viewerName)
					}
				}
			}
			// Fallback: chronological by Year >= current.Year
			sort.Slice(collMovies, func(i, j int) bool {
				if collMovies[i].Year != collMovies[j].Year {
					return collMovies[i].Year < collMovies[j].Year
				}
				return collMovies[i].Title < collMovies[j].Title
			})
			for _, m := range collMovies {
				if m.Year >= current.Year {
					reason := "Next in Collection"
					if strings.TrimSpace(current.CollectionName) != "" {
						reason = "Next in " + strings.TrimSpace(current.CollectionName)
					}
					return movieToUpNext(m, reason, viewerID, viewerName)
				}
			}
		}
	}

	// 2. Similar Movie Fallback (TMDB similar + genre match, preferring unwatched by viewer, strictly filtered by parental policy)
	simRank := make(map[int]int, len(current.Similar))
	for i, sim := range current.Similar {
		if sim.TMDBID > 0 {
			simRank[sim.TMDBID] = len(current.Similar) - i
		}
	}
	curGenres := make(map[string]bool, len(current.Genres))
	for _, g := range current.Genres {
		if k := strings.ToLower(strings.TrimSpace(g)); k != "" {
			curGenres[k] = true
		}
	}

	var bestMovie *CinemaLibraryItem
	bestScore := -1.0
	for i := range movies {
		m := movies[i]
		if m.ID == current.ID || (current.TMDBID > 0 && m.TMDBID == current.TMDBID) {
			continue
		}
		if ok, _ := CheckParentalPolicy(viewer, "movie", m.Certification, m.Genres, true); !ok {
			continue
		}
		score := 0.0
		if r, ok := simRank[m.TMDBID]; ok {
			score += 100.0 + float64(r)*3.0
		}
		genreOverlap := 0
		for _, g := range m.Genres {
			if curGenres[strings.ToLower(strings.TrimSpace(g))] {
				genreOverlap++
			}
		}
		score += float64(genreOverlap) * 20.0
		if watchedByViewer != nil && !watchedByViewer[m.ID] {
			score += 35.0
		}
		score += m.VoteAverage
		if score > bestScore {
			bestScore = score
			bestMovie = &movies[i]
		}
	}
	if bestMovie == nil {
		return nil
	}
	reason := "Up Next"
	if viewerName != "" {
		reason = "Up Next for " + viewerName
	}
	return movieToUpNext(*bestMovie, reason, viewerID, viewerName)
}

func movieToUpNext(m CinemaLibraryItem, reason, viewerID, viewerName string) *UpNextRecommendation {
	sub := ""
	if m.Year > 0 {
		sub = strconv.Itoa(m.Year)
	}
	if m.Certification != "" {
		if sub != "" {
			sub += " · " + m.Certification
		} else {
			sub = m.Certification
		}
	}
	return &UpNextRecommendation{
		LibraryItemID: m.ID,
		TMDBID:        m.TMDBID,
		MediaType:     "movie",
		Title:         m.Title,
		Subtitle:      sub,
		Year:          m.Year,
		PosterURL:     m.PosterURL,
		BackdropURL:   m.BackdropURL,
		Certification: m.Certification,
		DurationSec:   m.DurationSec,
		Reason:        reason,
		ViewerID:      viewerID,
		ViewerName:    viewerName,
	}
}

// handlePlaybackUpNext serves GET /api/playback/{id}/up-next?viewer_id=...
func (s *Service) handlePlaybackUpNext(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	itemID := strings.TrimSpace(r.PathValue("id"))
	if itemID == "" {
		writeJSONError(w, http.StatusBadRequest, "item id required")
		return
	}
	item, err := s.store.GetLibraryItem(ctx, itemID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "library item not found")
		return
	}
	s.enrichItemPolicyMetadata(ctx, item)

	viewerID := strings.TrimSpace(r.URL.Query().Get("viewer_id"))
	if viewerID == "" {
		viewerID = s.getActiveViewerSession(userIDFromReq(r), itemID)
	}
	var viewer *HouseholdViewer
	if viewerID != "" {
		if v, err := s.store.GetHouseholdViewer(ctx, viewerID); err == nil {
			viewer = v
		}
	}

	movies, tvEps, _ := s.loadCachedLibrarySnapshot(ctx)

	watchedSet := make(map[string]bool)
	if viewer != nil {
		allProg, _ := s.store.ListAllViewerWatchProgress(ctx)
		for _, p := range allProg {
			if p.ViewerID == viewer.ID && p.Watched {
				watchedSet[p.LibraryItemID] = true
			}
		}
	}

	var collOrder []int
	if item.MediaType == "movie" && item.CollectionID > 0 {
		if tp, ok := s.catalog.(*TMDBProvider); ok && tp != nil {
			collOrder, _, _ = tp.CollectionParts(ctx, item.CollectionID)
		}
	}

	upNext := SelectUpNextRecommendation(*item, movies, tvEps, viewer, watchedSet, collOrder)
	markers, _ := s.store.GetMediaMarkers(ctx, itemID)
	triggerSec := ComputeUpNextTriggerSec(markers, item.DurationSec)

	viewerName := ""
	if viewer != nil {
		viewerName = viewer.Name
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"current_item_id": item.ID,
		"viewer_id":       viewerID,
		"viewer_name":     viewerName,
		"markers":         markers,
		"trigger_sec":     triggerSec,
		"up_next":         upNext,
	})
}

func (s *Service) handleListParentalAlerts(w http.ResponseWriter, r *http.Request) {
	includeDismissed := r.URL.Query().Get("include_dismissed") == "1" ||
		strings.EqualFold(r.URL.Query().Get("include_dismissed"), "true")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	alerts, err := s.store.ListParentalAlerts(r.Context(), includeDismissed, limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	unread := 0
	for _, a := range alerts {
		if !a.Dismissed {
			unread++
		}
	}
	if !includeDismissed {
		unread = len(alerts)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"alerts":       alerts,
		"unread_count": unread,
	})
}

func (s *Service) handleDismissParentalAlert(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "alert id required")
		return
	}
	if err := s.store.DismissParentalAlert(r.Context(), id); err != nil {
		writeJSONError(w, http.StatusNotFound, "alert not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleDismissAllParentalAlerts(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DismissAllParentalAlerts(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
