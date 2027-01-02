package domain

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSelectUpNext_SequelBeforeSimilarAndKidSafe(t *testing.T) {
	kid := &HouseholdViewer{
		ID:             "v-kid",
		Name:           "KidProfile",
		MaxMovieRating: "PG",
		MaxTVRating:    "TV-PG",
		BlockedGenres:  []string{"Horror"},
	}

	m1 := CinemaLibraryItem{
		ID:             "m-1",
		MediaType:      "movie",
		TMDBID:         101,
		Title:          "Galaxy Racers",
		Year:           2020,
		Certification:  "PG",
		CollectionID:   900,
		CollectionName: "Galaxy Racers Collection",
		Genres:         []string{"Animation", "Family"},
		Similar:        []DiscoverItem{{TMDBID: 301, MediaType: "movie", Title: "Dark Horror"}},
	}
	m2 := CinemaLibraryItem{
		ID:             "m-2",
		MediaType:      "movie",
		TMDBID:         102,
		Title:          "Galaxy Racers 2",
		Year:           2022,
		Certification:  "PG",
		CollectionID:   900,
		CollectionName: "Galaxy Racers Collection",
		Genres:         []string{"Animation", "Family"},
	}
	m3Horror := CinemaLibraryItem{
		ID:            "m-3",
		MediaType:     "movie",
		TMDBID:        301,
		Title:         "Dark Horror",
		Year:          2023,
		Certification: "R",
		Genres:        []string{"Horror", "Thriller"},
		VoteAverage:   8.5,
	}
	m4KidSafe := CinemaLibraryItem{
		ID:            "m-4",
		MediaType:     "movie",
		TMDBID:        302,
		Title:         "Sunny Valley",
		Year:          2021,
		Certification: "G",
		Genres:        []string{"Animation", "Family"},
		VoteAverage:   7.4,
	}

	// 1. Sequel in collection takes strict priority over similar movies
	rec := SelectUpNextRecommendation(m1, []CinemaLibraryItem{m1, m2, m3Horror, m4KidSafe}, nil, kid, nil, []int{101, 102})
	if rec == nil || rec.LibraryItemID != "m-2" {
		t.Fatalf("expected direct sequel m-2, got %+v", rec)
	}
	if rec.Reason != "Next in Galaxy Racers Collection" {
		t.Fatalf("unexpected sequel reason: %q", rec.Reason)
	}

	// 2. After sequel finishes, similar fallback skips R-rated Horror (m-3) and selects kid-safe G-rated Sunny Valley (m-4)
	rec2 := SelectUpNextRecommendation(m2, []CinemaLibraryItem{m1, m2, m3Horror, m4KidSafe}, nil, kid, map[string]bool{"m-1": true}, []int{101, 102})
	if rec2 == nil || rec2.LibraryItemID != "m-4" {
		t.Fatalf("expected kid-safe fallback m-4 (skipping R/Horror m-3), got %+v", rec2)
	}
	if rec2.Reason != "Up Next for KidProfile" {
		t.Fatalf("unexpected fallback reason: %q", rec2.Reason)
	}
}

func TestSelectUpNext_TVNextEpisodeAndSeasonRollover(t *testing.T) {
	ep1 := CinemaLibraryItem{ID: "ep-1", MediaType: "tv", TMDBID: 500, Title: "Space School", SeasonNumber: 1, EpisodeNumber: 3, EpisodeTitle: "Orbit", Certification: "TV-PG"}
	ep2 := CinemaLibraryItem{ID: "ep-2", MediaType: "tv", TMDBID: 500, Title: "Space School", SeasonNumber: 1, EpisodeNumber: 4, EpisodeTitle: "Moon", Certification: "TV-PG"}
	epS2 := CinemaLibraryItem{ID: "ep-3", MediaType: "tv", TMDBID: 500, Title: "Space School", SeasonNumber: 2, EpisodeNumber: 1, EpisodeTitle: "Mars", Certification: "TV-PG"}

	all := []CinemaLibraryItem{epS2, ep2, ep1}
	next1 := SelectUpNextRecommendation(ep1, nil, all, nil, nil, nil)
	if next1 == nil || next1.LibraryItemID != "ep-2" || next1.Reason != "Next Episode" {
		t.Fatalf("expected S01E04 ep-2, got %+v", next1)
	}
	next2 := SelectUpNextRecommendation(ep2, nil, all, nil, nil, nil)
	if next2 == nil || next2.LibraryItemID != "ep-3" {
		t.Fatalf("expected season rollover to S02E01 ep-3, got %+v", next2)
	}
}

func TestParentalPolicyAndAlertAndTrailerGating(t *testing.T) {
	store := NewMemoryStore()
	svc := NewService(Options{Store: store})
	ctx := context.Background()

	kid := &HouseholdViewer{
		Name:           "Junior",
		AvatarColor:    "#f59e0b",
		MaxMovieRating: "PG",
		MaxTVRating:    "TV-PG",
		BlockedGenres:  []string{"Horror"},
	}
	if err := store.CreateHouseholdViewer(ctx, kid); err != nil {
		t.Fatalf("create viewer: %v", err)
	}

	restrictedMovie := &CinemaLibraryItem{
		ID:            "lib-r-movie",
		MediaType:     "movie",
		TMDBID:        777,
		Title:         "Midnight Slasher",
		Year:          2024,
		Certification: "R",
		Genres:        []string{"Horror", "Thriller"},
		DurationSec:   5400,
	}
	if err := store.UpsertLibraryItem(ctx, restrictedMovie); err != nil {
		t.Fatalf("upsert movie: %v", err)
	}

	// Out-of-policy playback does NOT block, but records core.parental_alerts + activity_log
	req := httptest.NewRequest(http.MethodGet, "/api/stream/lib-r-movie/info?viewer_id="+kid.ID, nil)
	alert := svc.checkAndRecordParentalAlert(ctx, req, kid.ID, restrictedMovie)
	if alert == nil {
		t.Fatalf("expected parental alert for R-rated Horror played by PG-restricted viewer")
	}
	if alert.ViewerName != "Junior" || alert.Title != "Midnight Slasher" {
		t.Fatalf("unexpected alert fields: %+v", alert)
	}

	// Verify stored alert & activity log entry
	alerts, err := store.ListParentalAlerts(ctx, false, 20)
	if err != nil || len(alerts) != 1 {
		t.Fatalf("expected 1 active parental alert, got %d (err=%v)", len(alerts), err)
	}
	acts, err := store.ListActivityLog(ctx, "parental", "", 20)
	if err != nil || len(acts) != 1 || acts[0].ActionType != ActivityParentalAlert {
		t.Fatalf("expected 1 parental activity_log entry, got %+v (err=%v)", acts, err)
	}

	// Verify trailer gating blocks trailer when restricted viewer_id is active
	tReq := httptest.NewRequest(http.MethodGet, "/api/media/trailer?media_type=movie&tmdb_id=777&viewer_id="+kid.ID, nil)
	tRec := httptest.NewRecorder()
	svc.handleMediaTrailer(tRec, tReq)
	if tRec.Code != http.StatusOK {
		t.Fatalf("expected 200 from handleMediaTrailer, got %d", tRec.Code)
	}
	var tBody map[string]any
	if err := json.Unmarshal(tRec.Body.Bytes(), &tBody); err != nil {
		t.Fatalf("unmarshal trailer resp: %v", err)
	}
	if blocked, _ := tBody["blocked_by_parental"].(bool); !blocked {
		t.Fatalf("expected blocked_by_parental=true for restricted viewer, got %+v", tBody)
	}
	if key, _ := tBody["trailer_key"].(string); key != "" {
		t.Fatalf("expected empty trailer_key when blocked, got %q", key)
	}
}

func TestMarkers_ChaptersLuminanceCrossCorrAndPostCreditDelay(t *testing.T) {
	// 1. Chapter parsing (Intro + Credits + Mid-Credit + Post-Credit)
	chaps := []ffprobeChapter{
		{StartTime: "45.2", EndTime: "105.8", Tags: map[string]string{"title": "Opening Credits"}},
		{StartTime: "5400.0", EndTime: "5580.0", Tags: map[string]string{"title": "End Credits"}},
		{StartTime: "5580.0", EndTime: "5640.0", Tags: map[string]string{"title": "Mid-Credit Scene"}},
		{StartTime: "5880.0", EndTime: "5940.0", Tags: map[string]string{"title": "Post-Credit Scene"}},
	}
	mk := ParseChapterMarkers(chaps, 6000)
	if mk == nil {
		t.Fatalf("expected chapter markers")
	}
	if mk.IntroStartSec != 45 || mk.IntroEndSec != 106 {
		t.Fatalf("unexpected intro bounds: %.0f..%.0f", mk.IntroStartSec, mk.IntroEndSec)
	}
	if mk.CreditsStartSec != 5400 || !mk.HasPostCredits || len(mk.PostCreditScenes) != 2 {
		t.Fatalf("unexpected credits/post-credits: %+v", mk)
	}

	// Post-credit auto-play delay: MUST wait until AFTER final post-credit scene (5940s), NOT credits_start_sec (5400s)!
	trigWithBonus := ComputeUpNextTriggerSec(mk, 6000)
	if trigWithBonus != 5940 {
		t.Fatalf("expected trigger delayed to 5940 after final post-credit scene, got %.0f", trigWithBonus)
	}

	// Without post-credit scenes, triggers right at credits_start_sec (5400s)
	mkNoBonus := &MediaMarkers{CreditsStartSec: 5400, HasPostCredits: false}
	trigNoBonus := ComputeUpNextTriggerSec(mkNoBonus, 6000)
	if trigNoBonus != 5400 {
		t.Fatalf("expected trigger at credits_start_sec=5400 when has_post_credits=false, got %.0f", trigNoBonus)
	}

	// 2. Tail luminance credits + mid-credit scene + post-credit scene detection
	luma := make([]float64, 180)
	for i := range luma {
		switch {
		case i < 20:
			luma[i] = 95 // final movie scene
		case i >= 20 && i < 60:
			luma[i] = 14 // dark scrolling credits
		case i >= 60 && i < 80:
			luma[i] = 88 // mid-credit scene (20s)
		case i >= 80 && i < 130:
			luma[i] = 12 // more dark credits
		case i >= 130 && i < 155:
			luma[i] = 82 // final post-credit scene (25s)
		default:
			luma[i] = 10 // final fade to black
		}
	}
	cStart, scenes := DetectCreditsAndPostCreditsFromLuminance(5000, luma, 5180)
	if cStart != 5020 {
		t.Fatalf("expected creditsStart=5020, got %.0f", cStart)
	}
	if len(scenes) != 2 || scenes[0].Label != "Mid-Credit Scene" || scenes[1].Label != "Post-Credit Scene" {
		t.Fatalf("expected Mid-Credit + Post-Credit scenes, got %+v", scenes)
	}

	// 3. Cross-episode TV intro audio envelope cross-correlation
	envA := make([]float64, 240)
	envB := make([]float64, 240)
	for i := range envA {
		envA[i] = 0.2 + 0.05*math.Sin(float64(i)*0.7)
		envB[i] = 0.25 + 0.05*math.Cos(float64(i)*0.9)
	}
	// Inject identical 36-second theme melody at t=30..66 in Ep A and t=50..86 in Ep B
	for k := 0; k < 36; k++ {
		val := 0.5 + 0.4*math.Sin(float64(k)*0.45) + 0.2*math.Cos(float64(k)*1.1)
		envA[30+k] = val
		envB[50+k] = val * 1.02
	}
	sA, eA, ok := CrossCorrelateIntroWindows(envA, envB)
	if !ok || sA < 24 || sA > 36 || eA < 60 || eA > 72 {
		t.Fatalf("expected correlated intro around 30..66, got ok=%v %.0f..%.0f", ok, sA, eA)
	}
}
