package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/ai"
)

func (s *Service) handleListHouseholdViewers(w http.ResponseWriter, r *http.Request) {
	viewers, err := s.store.ListHouseholdViewers(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"viewers": viewers})
}

func (s *Service) handleCreateHouseholdViewer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name            string   `json:"name"`
		AvatarColor     string   `json:"avatar_color"`
		MaxRating       string   `json:"max_rating"`
		MaxMovieRating  string   `json:"max_movie_rating"`
		MaxTVRating     string   `json:"max_tv_rating"`
		AllowedGenres   []string `json:"allowed_genres"`
		BlockedGenres   []string `json:"blocked_genres"`
		SortOrder       int      `json:"sort_order"`
		MemberViewerIDs []string `json:"member_viewer_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid viewer payload")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 40 {
		writeJSONError(w, http.StatusBadRequest, "name (1-40 chars) is required")
		return
	}
	if in.SortOrder <= 0 {
		existing, _ := s.store.ListHouseholdViewers(r.Context())
		in.SortOrder = len(existing) + 1
	}
	maxMovie := strings.ToUpper(strings.TrimSpace(in.MaxMovieRating))
	if maxMovie == "" && strings.TrimSpace(in.MaxRating) != "" {
		maxMovie = strings.ToUpper(strings.TrimSpace(in.MaxRating))
	}
	v := &HouseholdViewer{
		Name:            name,
		AvatarColor:     strings.TrimSpace(in.AvatarColor),
		MaxRating:       strings.TrimSpace(in.MaxRating),
		MaxMovieRating:  maxMovie,
		MaxTVRating:     strings.ToUpper(strings.TrimSpace(in.MaxTVRating)),
		AllowedGenres:   in.AllowedGenres,
		BlockedGenres:   in.BlockedGenres,
		SortOrder:       in.SortOrder,
		MemberViewerIDs: in.MemberViewerIDs,
	}
	if err := s.store.CreateHouseholdViewer(r.Context(), v); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Service) handleUpdateHouseholdViewer(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "viewer id required")
		return
	}
	var in struct {
		Name            string   `json:"name"`
		AvatarColor     string   `json:"avatar_color"`
		MaxRating       string   `json:"max_rating"`
		MaxMovieRating  *string  `json:"max_movie_rating"`
		MaxTVRating     *string  `json:"max_tv_rating"`
		AllowedGenres   []string `json:"allowed_genres"`
		BlockedGenres   []string `json:"blocked_genres"`
		SortOrder       int      `json:"sort_order"`
		MemberViewerIDs []string `json:"member_viewer_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid viewer payload")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 40 {
		writeJSONError(w, http.StatusBadRequest, "name (1-40 chars) is required")
		return
	}
	existing, _ := s.store.GetHouseholdViewer(r.Context(), id)
	maxMovie := strings.ToUpper(strings.TrimSpace(in.MaxRating))
	if in.MaxMovieRating != nil {
		maxMovie = strings.ToUpper(strings.TrimSpace(*in.MaxMovieRating))
	} else if existing != nil && existing.MaxMovieRating != "" {
		maxMovie = existing.MaxMovieRating
	}
	maxTV := ""
	if in.MaxTVRating != nil {
		maxTV = strings.ToUpper(strings.TrimSpace(*in.MaxTVRating))
	} else if existing != nil {
		maxTV = existing.MaxTVRating
	}
	allowed := in.AllowedGenres
	if allowed == nil && existing != nil {
		allowed = existing.AllowedGenres
	}
	blocked := in.BlockedGenres
	if blocked == nil && existing != nil {
		blocked = existing.BlockedGenres
	}
	v := &HouseholdViewer{
		ID:              id,
		Name:            name,
		AvatarColor:     strings.TrimSpace(in.AvatarColor),
		MaxRating:       strings.TrimSpace(in.MaxRating),
		MaxMovieRating:  maxMovie,
		MaxTVRating:     maxTV,
		AllowedGenres:   allowed,
		BlockedGenres:   blocked,
		SortOrder:       in.SortOrder,
		MemberViewerIDs: in.MemberViewerIDs,
	}
	if err := s.store.UpdateHouseholdViewer(r.Context(), v); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "viewer not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Service) handleDeleteHouseholdViewer(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "viewer id required")
		return
	}
	if err := s.store.DeleteHouseholdViewer(r.Context(), id); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "viewer not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleRecordViewerWatchEvent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ViewerID      string   `json:"viewer_id"`
		TMDBID        int      `json:"tmdb_id"`
		MediaType     string   `json:"media_type"`
		LibraryItemID string   `json:"library_item_id"`
		Title         string   `json:"title"`
		Genres        []string `json:"genres"`
		SeasonNumber  int      `json:"season_number"`
		EpisodeNumber int      `json:"episode_number"`
		Source        string   `json:"source"`
		DayOfWeek     *int     `json:"day_of_week"`
		HourOfDay     *int     `json:"hour_of_day"`
		Completed     bool     `json:"completed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid watch event payload")
		return
	}
	if strings.TrimSpace(in.ViewerID) == "" || strings.TrimSpace(in.Title) == "" {
		writeJSONError(w, http.StatusBadRequest, "viewer_id and title are required")
		return
	}
	now := time.Now()
	dow := int(now.Weekday())
	if in.DayOfWeek != nil && *in.DayOfWeek >= 0 && *in.DayOfWeek <= 6 {
		dow = *in.DayOfWeek
	}
	hod := now.Hour()
	if in.HourOfDay != nil && *in.HourOfDay >= 0 && *in.HourOfDay <= 23 {
		hod = *in.HourOfDay
	}

	ev := &ViewerWatchEvent{
		ViewerID:      strings.TrimSpace(in.ViewerID),
		TMDBID:        in.TMDBID,
		MediaType:     in.MediaType,
		LibraryItemID: strings.TrimSpace(in.LibraryItemID),
		Title:         strings.TrimSpace(in.Title),
		Genres:        in.Genres,
		SeasonNumber:  in.SeasonNumber,
		EpisodeNumber: in.EpisodeNumber,
		Source:        strings.TrimSpace(in.Source),
		DayOfWeek:     dow,
		HourOfDay:     hod,
		Completed:     in.Completed,
	}
	if ev.LibraryItemID != "" && ev.ViewerID != "" {
		s.setActiveViewerSession(userIDFromReq(r), ev.LibraryItemID, ev.ViewerID)
		if libItem, err := s.store.GetLibraryItem(r.Context(), ev.LibraryItemID); err == nil && libItem != nil {
			s.checkAndRecordParentalAlert(r.Context(), r, ev.ViewerID, libItem)
		}
	}
	if err := s.store.RecordViewerWatchEvent(r.Context(), ev); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, ev)
}

type seasonalWindow struct {
	Label       string
	SearchQuery string
	GenreIDs    []int
}

func detectSeasonalContext(localNow time.Time) (daypart string, weekdayLabel string, holiday seasonalWindow) {
	wd := localNow.Weekday()
	hr := localNow.Hour()
	isWeekend := wd == time.Friday && hr >= 17 || wd == time.Saturday || wd == time.Sunday

	switch {
	case hr >= 5 && hr < 12:
		if wd == time.Saturday || wd == time.Sunday {
			daypart = "Weekend Morning"
		} else {
			daypart = "Morning"
		}
	case hr >= 12 && hr < 17:
		if wd == time.Saturday || wd == time.Sunday {
			daypart = "Weekend Afternoon"
		} else {
			daypart = "Afternoon"
		}
	case hr >= 17 && hr < 22:
		if isWeekend {
			daypart = "Weekend Movie Night"
		} else {
			daypart = "Weeknight"
		}
	default:
		daypart = "Late Night"
	}
	weekdayLabel = wd.String()

	m := localNow.Month()
	d := localNow.Day()
	switch {
	case (m == time.December && d >= 26) || (m == time.January && d <= 5):
		holiday = seasonalWindow{Label: "New Year's", SearchQuery: "new year", GenreIDs: []int{35, 18, 12}}
	case (m == time.January && d >= 28) || (m == time.February && d <= 16):
		holiday = seasonalWindow{Label: "Valentine's Day", SearchQuery: "romance love", GenreIDs: []int{10749, 35}}
	case m == time.March && d >= 5 && d <= 19:
		holiday = seasonalWindow{Label: "St. Patrick's Day", SearchQuery: "irish", GenreIDs: []int{12, 35, 14}}
	case (m == time.March && d >= 25) || (m == time.April && d <= 22):
		holiday = seasonalWindow{Label: "Spring & Easter", SearchQuery: "spring", GenreIDs: []int{10751, 16, 12}}
	case (m == time.June && d >= 20) || (m == time.July && d <= 7):
		holiday = seasonalWindow{Label: "4th of July & Summer", SearchQuery: "summer", GenreIDs: []int{28, 12, 878}}
	case m == time.July || m == time.August:
		holiday = seasonalWindow{Label: "Summer Blockbusters", SearchQuery: "summer adventure", GenreIDs: []int{28, 12, 35}}
	case (m == time.October && d >= 1) || (m == time.November && d <= 2):
		holiday = seasonalWindow{Label: "Halloween", SearchQuery: "halloween", GenreIDs: []int{27, 53, 9648, 14}}
	case m == time.November && d >= 10 && d <= 30:
		holiday = seasonalWindow{Label: "Thanksgiving", SearchQuery: "thanksgiving family", GenreIDs: []int{10751, 35, 18}}
	case m == time.December && d >= 1 && d <= 25:
		holiday = seasonalWindow{Label: "Christmas & Holidays", SearchQuery: "christmas", GenreIDs: []int{10751, 35, 14, 16}}
	default:
		holiday = seasonalWindow{Label: "", SearchQuery: "", GenreIDs: []int{12, 35, 18}}
	}
	return daypart, weekdayLabel, holiday
}

func isFamilyRestricted(maxRating string) bool {
	r := strings.ToUpper(strings.TrimSpace(maxRating))
	return r == "G" || r == "PG" || r == "TV-Y" || r == "TV-G" || r == "TV-PG"
}

func (s *Service) handleForYou(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	viewerID := strings.TrimSpace(r.URL.Query().Get("viewer_id"))
	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	tzOffsetMin, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("tz_offset")))
	// JS getTimezoneOffset() returns minutes behind UTC (e.g. MST = +420)
	localNow := time.Now().UTC().Add(-time.Duration(tzOffsetMin) * time.Minute)

	var viewer *HouseholdViewer
	if viewerID != "" {
		v, err := s.store.GetHouseholdViewer(ctx, viewerID)
		if err == nil && v != nil {
			viewer = v
		}
	}
	if viewer == nil {
		list, err := s.store.ListHouseholdViewers(ctx)
		if err != nil || len(list) == 0 {
			writeJSONError(w, http.StatusNotFound, "no household viewers configured")
			return
		}
		cp := list[0]
		viewer = &cp
	}

	daypart, weekdayLabel, holiday := detectSeasonalContext(localNow)
	contextLabel := weekdayLabel + " " + daypart
	if holiday.Label != "" {
		contextLabel += " · " + holiday.Label
	}

	policy := s.ActiveNonLibraryPolicy(ctx)
	hiddenSet := s.loadHiddenSet(ctx)
	cacheKey := fmt.Sprintf("for_you_v2:%s:%s:%s:%s", viewer.ID, localNow.Format("2006-01-02"), strings.ToLower(strings.ReplaceAll(daypart, " ", "_")), policy.PolicyHash)
	if !refresh {
		if cached, err := s.store.GetDiscoverCache(ctx, cacheKey); err == nil && cached != nil && time.Now().Before(cached.ExpiresAt) && len(cached.PayloadJSON) > 2 {
			var resp ForYouResponse
			if json.Unmarshal(cached.PayloadJSON, &resp) == nil && len(resp.Sections) > 0 {
				filterHiddenForYouResponse(&resp, hiddenSet)
				writeJSON(w, http.StatusOK, resp)
				return
			}
		}
	}

	events, _ := s.store.ListViewerWatchEvents(ctx, viewer.ID, 80)
	watchedKeys := make(map[string]bool)
	genreScores := make(map[string]int)
	recentTitles := make([]string, 0, 15)
	for _, ev := range events {
		if ev.TMDBID > 0 {
			watchedKeys[fmt.Sprintf("%s:%d", ev.MediaType, ev.TMDBID)] = true
		}
		if len(recentTitles) < 15 && ev.Title != "" {
			recentTitles = append(recentTitles, ev.Title)
		}
		weight := 1
		if ev.Completed {
			weight = 2
		}
		for _, g := range ev.Genres {
			gl := strings.TrimSpace(g)
			if gl != "" {
				genreScores[gl] += weight
			}
		}
	}

	type gs struct {
		name  string
		score int
	}
	rankedGenres := make([]gs, 0, len(genreScores))
	for name, sc := range genreScores {
		rankedGenres = append(rankedGenres, gs{name: name, score: sc})
	}
	sort.Slice(rankedGenres, func(i, j int) bool { return rankedGenres[i].score > rankedGenres[j].score })
	topGenreNames := make([]string, 0, 4)
	for _, g := range rankedGenres {
		topGenreNames = append(topGenreNames, g.name)
		if len(topGenreNames) >= 4 {
			break
		}
	}

	familySafe := isFamilyRestricted(viewer.MaxRating) || strings.EqualFold(viewer.Name, "Family")
	movies, tvEps, _ := s.loadCachedLibrarySnapshot(ctx)
	tvShows := GroupTVShows(tvEps)

	ownedByKey := make(map[string]CinemaLibraryItem)
	for _, m := range movies {
		if m.TMDBID > 0 {
			ownedByKey[fmt.Sprintf("movie:%d", m.TMDBID)] = m
		}
	}
	for _, sh := range tvShows {
		if sh.TMDBID > 0 {
			ownedByKey[fmt.Sprintf("tv:%d", sh.TMDBID)] = CinemaLibraryItem{
				ID:          sh.Key,
				TMDBID:      sh.TMDBID,
				MediaType:   "tv",
				Title:       sh.Title,
				Year:        sh.Year,
				Overview:    sh.Overview,
				PosterURL:   sh.PosterURL,
				BackdropURL: sh.BackdropURL,
				VoteAverage: sh.VoteAverage,
				Genres:      sh.Genres,
			}
		}
	}

	// 1. Score unwatched items in the user's own Library tailored to viewer + time-of-day + rating
	type scoredLib struct {
		item  DiscoverItem
		score float64
	}
	libCandidates := make([]scoredLib, 0, len(movies)+len(tvShows))
	scoreCandidate := func(tmdbID int, mediaType, title string, year int, overview, poster, backdrop string, rating float64, genres []string, durationSec float64, libID string) {
		key := fmt.Sprintf("%s:%d", mediaType, tmdbID)
		if tmdbID > 0 && watchedKeys[key] {
			return
		}
		if familySafe {
			isKidFriendly := false
			for _, g := range genres {
				gl := strings.ToLower(g)
				if gl == "horror" || gl == "crime" || gl == "thriller" {
					return
				}
				if gl == "family" || gl == "animation" || gl == "comedy" || gl == "adventure" || gl == "fantasy" {
					isKidFriendly = true
				}
			}
			if !isKidFriendly && len(genres) > 0 {
				return
			}
		}
		sc := rating
		for _, g := range genres {
			if bonus := genreScores[g]; bonus > 0 {
				sc += float64(bonus) * 1.5
			}
		}
		// Time-of-day / day-of-week boost
		switch daypart {
		case "Weeknight":
			if mediaType == "tv" || (durationSec > 0 && durationSec <= 6600) {
				sc += 1.4
			}
		case "Weekend Movie Night":
			if mediaType == "movie" && rating >= 7.0 {
				sc += 1.5
			}
		case "Morning", "Weekend Morning":
			for _, g := range genres {
				gl := strings.ToLower(g)
				if gl == "animation" || gl == "family" || gl == "comedy" {
					sc += 1.8
				}
			}
		case "Late Night":
			for _, g := range genres {
				gl := strings.ToLower(g)
				if gl == "thriller" || gl == "sci-fi" || gl == "science fiction" || gl == "mystery" || gl == "comedy" {
					sc += 1.2
				}
			}
		}
		libCandidates = append(libCandidates, scoredLib{
			item: DiscoverItem{
				TMDBID:        tmdbID,
				MediaType:     mediaType,
				Title:         title,
				Year:          year,
				Overview:      overview,
				PosterURL:     poster,
				BackdropURL:   backdrop,
				VoteAverage:   rating,
				LocalStatus:   LocalStatusInLibrary,
				LibraryItemID: libID,
			},
			score: sc,
		})
	}

	for _, m := range movies {
		scoreCandidate(m.TMDBID, "movie", m.Title, m.Year, m.Overview, m.PosterURL, m.BackdropURL, m.VoteAverage, m.Genres, m.DurationSec, m.ID)
	}
	for _, sh := range tvShows {
		scoreCandidate(sh.TMDBID, "tv", sh.Title, sh.Year, sh.Overview, sh.PosterURL, sh.BackdropURL, sh.VoteAverage, sh.Genres, 0, "")
	}
	sort.Slice(libCandidates, func(i, j int) bool { return libCandidates[i].score > libCandidates[j].score })
	libraryPicks := make([]DiscoverItem, 0, 12)
	for _, c := range libCandidates {
		libraryPicks = append(libraryPicks, c.item)
		if len(libraryPicks) >= 12 {
			break
		}
	}

	// 2. Parallel AI (Gemini) curated picks + Seasonal/Holiday TMDB picks + Fresh Discover picks
	var (
		aiPicks       []DiscoverItem
		seasonalPicks []DiscoverItem
		freshPicks    []DiscoverItem
		wg            sync.WaitGroup
	)

	reqUserID := userIDFromReq(r)
	wg.Add(3)
	go func() {
		defer wg.Done()
		aiPicks = s.generateGeminiForYouPicks(ctx, reqUserID, viewer, contextLabel, holiday.Label, recentTitles, topGenreNames, familySafe, watchedKeys, ownedByKey, policy)
	}()
	go func() {
		defer wg.Done()
		if holiday.Label == "" || s.discoverCache == nil {
			return
		}
		res, err := s.discoverCache.Discover(ctx, DiscoverQuery{
			MediaType:     "movie",
			Query:         holiday.SearchQuery,
			Region:        policy.PrimaryRegion,
			OrigLanguage:  policy.PrimaryLanguage,
			OriginCountry: policy.PrimaryRegion,
			MajorOnly:     true,
			FlowHash:      policy.PolicyHash,
			Page:          1,
		})
		if err != nil || res == nil {
			return
		}
		for _, it := range res.Items {
			k := fmt.Sprintf("%s:%d", it.MediaType, it.TMDBID)
			if watchedKeys[k] {
				continue
			}
			_, isOwned := ownedByKey[k]
			if !isOwned && policy.Enabled && policy.FeedForYou {
				if ok, _ := policy.MatchesItem(it, false); !ok {
					continue
				}
			}
			if owned, ok := ownedByKey[k]; ok {
				it.LocalStatus = LocalStatusInLibrary
				it.LibraryItemID = owned.ID
			}
			seasonalPicks = append(seasonalPicks, it)
			if len(seasonalPicks) >= 12 {
				break
			}
		}
	}()
	go func() {
		defer wg.Done()
		if s.discoverCache == nil {
			return
		}
		genreID := 0
		if familySafe {
			genreID = 10751 // Family
		} else if len(holiday.GenreIDs) > 0 {
			genreID = holiday.GenreIDs[0]
		}
		mt := "movie"
		if daypart == "Weeknight" {
			mt = "tv"
		}
		res, err := s.discoverCache.Discover(ctx, DiscoverQuery{
			MediaType:     mt,
			ReleaseFilter: "current",
			GenreID:       genreID,
			Region:        policy.PrimaryRegion,
			OrigLanguage:  policy.PrimaryLanguage,
			OriginCountry: policy.PrimaryRegion,
			ProviderIDs:   policy.ProviderIDs,
			IncludeCinema: policy.IncludeCinema,
			MajorOnly:     true,
			FlowHash:      policy.PolicyHash,
			Page:          1,
		})
		if err != nil || res == nil {
			return
		}
		for _, it := range res.Items {
			k := fmt.Sprintf("%s:%d", it.MediaType, it.TMDBID)
			if watchedKeys[k] {
				continue
			}
			if _, ok := ownedByKey[k]; ok {
				continue // Fresh Discover excludes already-owned titles
			}
			if policy.Enabled && policy.FeedForYou {
				if ok, _ := policy.MatchesItem(it, false); !ok {
					continue
				}
			}
			freshPicks = append(freshPicks, it)
			if len(freshPicks) >= 12 {
				break
			}
		}
	}()
	wg.Wait()

	sections := make([]ForYouSection, 0, 4)
	if len(aiPicks) > 0 {
		sections = append(sections, ForYouSection{
			ID:    "ai-picks",
			Title: fmt.Sprintf("Picked for %s · %s", viewer.Name, daypart),
			Items: aiPicks,
		})
	}
	if len(libraryPicks) > 0 {
		sections = append(sections, ForYouSection{
			ID:    "library-picks",
			Title: fmt.Sprintf("In Your Library for %s", viewer.Name),
			Items: libraryPicks,
		})
	}
	if len(seasonalPicks) > 0 && holiday.Label != "" {
		sections = append(sections, ForYouSection{
			ID:    "holiday-picks",
			Title: holiday.Label,
			Items: seasonalPicks,
		})
	}
	if len(freshPicks) > 0 {
		sections = append(sections, ForYouSection{
			ID:    "fresh-picks",
			Title: "Fresh to Watch",
			Items: freshPicks,
		})
	}

	resp := ForYouResponse{
		Viewer:       *viewer,
		ContextLabel: contextLabel,
		HolidayLabel: holiday.Label,
		Sections:     sections,
		GeneratedAt:  time.Now().UTC(),
	}

	if len(sections) > 0 {
		if raw, err := json.Marshal(resp); err == nil {
			now := time.Now().UTC()
			_ = s.store.UpsertDiscoverCache(ctx, &DiscoverCacheEntry{
				CacheKey:    cacheKey,
				Kind:        "for_you",
				PayloadJSON: raw,
				FetchedAt:   now,
				ExpiresAt:   now.Add(3 * time.Hour),
				StaleUntil:  now.Add(24 * time.Hour),
			})
		}
	}

	filterHiddenForYouResponse(&resp, hiddenSet)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) generateGeminiForYouPicks(
	ctx context.Context,
	userID string,
	viewer *HouseholdViewer,
	contextLabel string,
	holidayLabel string,
	recentTitles []string,
	topGenres []string,
	familySafe bool,
	watchedKeys map[string]bool,
	ownedByKey map[string]CinemaLibraryItem,
	policy NonLibraryFlowPolicy,
) []DiscoverItem {
	cfg := s.resolver.Resolve(ctx)
	if !ai.IsConfigured(cfg.GeminiAPIKey) || s.discoverCache == nil {
		return nil
	}
	model := strings.TrimSpace(cfg.GeminiModel)
	if model == "" {
		model = "gemini-2.5-flash"
	}

	ratingRule := "Any MPAA/TV rating is fine."
	if familySafe {
		ratingRule = fmt.Sprintf("STRICTLY family/kid-friendly only (max rating %s — NO horror, gore, or R-rated titles).", viewer.MaxRating)
	}
	watchedNote := "No watch history yet — pick universally loved, high-quality US English hits fitting this viewer and moment."
	if len(recentTitles) > 0 {
		watchedNote = "Recently watched by this viewer (do NOT recommend these again): " + strings.Join(recentTitles, ", ")
	}
	genreNote := ""
	if len(topGenres) > 0 {
		genreNote = "Favorite genres: " + strings.Join(topGenres, ", ") + "."
	}
	holidayNote := ""
	if holidayLabel != "" {
		holidayNote = "Include 2-3 great picks fitting the nearby holiday/season: " + holidayLabel + "."
	}

	prompt := fmt.Sprintf(
		`You are a home cinema concierge. Recommend 10 mainstream, well-known US English movies or TV shows for viewer "%s".
Context: %s. %s %s %s
%s
Return ONLY valid JSON array with no markdown fences: [{"title":"Exact Title","year":2024,"media_type":"movie"}] where media_type is "movie" or "tv".`,
		viewer.Name, contextLabel, ratingRule, genreNote, holidayNote, watchedNote,
	)

	reqBody := map[string]any{
		"contents": []map[string]any{
			{"parts": []map[string]string{{"text": prompt}}},
		},
		"generationConfig": map[string]any{
			"temperature":      0.7,
			"responseMimeType": "application/json",
		},
	}
	rawReq, _ := json.Marshal(reqBody)

	aiCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := ai.DoGeminiGenerateContent(aiCtx, ai.GeminiCallOptions{
		AppSlug:      "media",
		UserID:       strings.TrimSpace(userID),
		ThreadID:     "",
		GeminiAPIKey: strings.TrimSpace(cfg.GeminiAPIKey),
		HTTPClient:   &http.Client{Timeout: 15 * time.Second},
	}, model, rawReq)
	if err != nil || raw == nil || raw.StatusCode < 200 || raw.StatusCode >= 300 {
		return nil
	}

	text, err := ai.ExtractGeminiText(raw.Body)
	if err != nil {
		return nil
	}
	text = strings.TrimSpace(text)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)

	var picks []struct {
		Title     string `json:"title"`
		Year      int    `json:"year"`
		MediaType string `json:"media_type"`
	}
	if err := json.Unmarshal([]byte(text), &picks); err != nil || len(picks) == 0 {
		return nil
	}

	// Resolve all Gemini picks against TMDB in parallel so posters & metadata load in <300ms!
	type resolved struct {
		idx  int
		item *DiscoverItem
	}
	resCh := make(chan resolved, len(picks))
	var wg sync.WaitGroup
	for i, pk := range picks {
		if i >= 12 || strings.TrimSpace(pk.Title) == "" {
			continue
		}
		mt := "movie"
		if strings.EqualFold(pk.MediaType, "tv") {
			mt = "tv"
		}
		wg.Add(1)
		go func(idx int, title string, year int, mediaType string) {
			defer wg.Done()
			res, err := s.discoverCache.Discover(ctx, DiscoverQuery{
				MediaType: mediaType,
				Query:     title,
				Region:    "US",
				Page:      1,
			})
			if err != nil || res == nil || len(res.Items) == 0 {
				return
			}
			best := res.Items[0]
			if year > 0 {
				for _, cand := range res.Items {
					if cand.Year == year {
						best = cand
						break
					}
				}
			}
			k := fmt.Sprintf("%s:%d", best.MediaType, best.TMDBID)
			if watchedKeys[k] {
				return
			}
			_, isOwned := ownedByKey[k]
			if !isOwned && policy.Enabled && policy.FeedForYou {
				if ok, _ := policy.MatchesItem(best, false); !ok {
					return
				}
			}
			if owned, ok := ownedByKey[k]; ok {
				best.LocalStatus = LocalStatusInLibrary
				best.LibraryItemID = owned.ID
			}
			cp := best
			resCh <- resolved{idx: idx, item: &cp}
		}(i, pk.Title, pk.Year, mt)
	}
	wg.Wait()
	close(resCh)

	ordered := make([]resolved, 0, len(picks))
	for r := range resCh {
		if r.item != nil {
			ordered = append(ordered, r)
		}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].idx < ordered[j].idx })

	out := make([]DiscoverItem, 0, len(ordered))
	seen := make(map[string]bool)
	for _, r := range ordered {
		k := fmt.Sprintf("%s:%d", r.item.MediaType, r.item.TMDBID)
		if !seen[k] {
			seen[k] = true
			out = append(out, *r.item)
		}
	}
	return out
}
