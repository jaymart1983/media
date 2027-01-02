package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestViewerInitials(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Alice", "AL"},
		{"Bob", "BO"},
		{"Family", "FA"},
		{"Adults", "AD"},
		{"  charlie ", "CH"},
		{"X", "X"},
		{"", "??"},
	}
	for _, tc := range cases {
		if got := ViewerInitials(tc.in); got != tc.want {
			t.Fatalf("ViewerInitials(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestViewerProgressGroupRollDownAndBranchAndManualToggle(t *testing.T) {
	store := NewMemoryStore()
	svc := NewService(Options{Store: store})
	ctx := context.Background()

	// Create generic test profiles (no personal names): Alice, Bob, Charlie, and Family group (Alice + Bob + Charlie)
	alice := &HouseholdViewer{ID: "11111111-1111-1111-1111-111111111111", Name: "Alice", AvatarColor: "#ec4899", SortOrder: 10}
	bob := &HouseholdViewer{ID: "22222222-2222-2222-2222-222222222222", Name: "Bob", AvatarColor: "#3b82f6", SortOrder: 11}
	charlie := &HouseholdViewer{ID: "33333333-3333-3333-3333-333333333333", Name: "Charlie", AvatarColor: "#f59e0b", SortOrder: 12}
	familyGrp := &HouseholdViewer{
		ID:              "44444444-4444-4444-4444-444444444444",
		Name:            "Family",
		AvatarColor:     "#10b981",
		SortOrder:       1,
		MemberViewerIDs: []string{alice.ID, bob.ID, charlie.ID},
	}
	for _, v := range []*HouseholdViewer{alice, bob, charlie, familyGrp} {
		if err := store.CreateHouseholdViewer(ctx, v); err != nil {
			t.Fatalf("CreateHouseholdViewer(%s): %v", v.Name, err)
		}
	}

	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:          "movie-demo-1",
		TMDBID:      9001,
		MediaType:   "movie",
		Title:       "Demo Movie",
		Year:        2026,
		DurationSec: 6000,
		AddedAt:     time.Now().UTC(),
	})
	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:            "tv-demo-s1e1",
		TMDBID:        9002,
		MediaType:     "tv",
		Title:         "Demo Show",
		SeasonNumber:  1,
		EpisodeNumber: 1,
		DurationSec:   3000,
		AddedAt:       time.Now().UTC(),
	})
	_ = store.UpsertLibraryItem(ctx, &CinemaLibraryItem{
		ID:            "tv-demo-s1e2",
		TMDBID:        9002,
		MediaType:     "tv",
		Title:         "Demo Show",
		SeasonNumber:  1,
		EpisodeNumber: 2,
		DurationSec:   3000,
		AddedAt:       time.Now().UTC(),
	})

	// 1. Alice pauses at 3000s (50%) -> in_progress, NOT watched
	saveBody, _ := json.Marshal(map[string]any{
		"viewer_id":    alice.ID,
		"position_sec": 3000,
		"duration_sec": 6000,
	})
	saveReq := httptest.NewRequest(http.MethodPut, "/api/watch-progress/movie-demo-1", bytes.NewReader(saveBody))
	saveReq.SetPathValue("id", "movie-demo-1")
	saveRec := httptest.NewRecorder()
	svc.handleSaveWatchProgress(saveRec, saveReq)
	if saveRec.Code != http.StatusOK {
		t.Fatalf("save progress status=%d body=%s", saveRec.Code, saveRec.Body.String())
	}
	ap, err := store.GetViewerWatchProgress(ctx, alice.ID, "movie-demo-1")
	if err != nil || ap.Watched || ap.PositionSec != 3000 {
		t.Fatalf("expected Alice at 3000s unwatched, got %+v err=%v", ap, err)
	}

	// 2. Branch from Alice's 3000s spot onto Bob -> Bob gets 3000s, Alice stays untouched even after Bob advances!
	brBody, _ := json.Marshal(map[string]any{
		"from_viewer_id": alice.ID,
		"to_viewer_id":   bob.ID,
	})
	brReq := httptest.NewRequest(http.MethodPost, "/api/watch-progress/movie-demo-1/branch", bytes.NewReader(brBody))
	brReq.SetPathValue("id", "movie-demo-1")
	brRec := httptest.NewRecorder()
	svc.handleBranchWatchProgress(brRec, brReq)
	if brRec.Code != http.StatusOK {
		t.Fatalf("branch status=%d body=%s", brRec.Code, brRec.Body.String())
	}
	bp, err := store.GetViewerWatchProgress(ctx, bob.ID, "movie-demo-1")
	if err != nil || bp.PositionSec != 3000 || bp.Watched {
		t.Fatalf("expected Bob branched at 3000s unwatched, got %+v err=%v", bp, err)
	}

	// Advance Bob to 4500s; Alice MUST remain parked at 3000s!
	advBody, _ := json.Marshal(map[string]any{
		"viewer_id":    bob.ID,
		"position_sec": 4500,
		"duration_sec": 6000,
	})
	advReq := httptest.NewRequest(http.MethodPut, "/api/watch-progress/movie-demo-1", bytes.NewReader(advBody))
	advReq.SetPathValue("id", "movie-demo-1")
	svc.handleSaveWatchProgress(httptest.NewRecorder(), advReq)

	apAfter, _ := store.GetViewerWatchProgress(ctx, alice.ID, "movie-demo-1")
	bpAfter, _ := store.GetViewerWatchProgress(ctx, bob.ID, "movie-demo-1")
	if apAfter.PositionSec != 3000 {
		t.Fatalf("branching mutated source viewer Alice position: got %v, want 3000", apAfter.PositionSec)
	}
	if bpAfter.PositionSec != 4500 {
		t.Fatalf("expected Bob advanced to 4500, got %v", bpAfter.PositionSec)
	}

	// 3. Family group reaches 90% (5400/6000) -> marks Family watched AND rolls watched=true down to Alice, Bob, Charlie!
	famBody, _ := json.Marshal(map[string]any{
		"viewer_id":    familyGrp.ID,
		"position_sec": 5400,
		"duration_sec": 6000,
	})
	famReq := httptest.NewRequest(http.MethodPut, "/api/watch-progress/movie-demo-1", bytes.NewReader(famBody))
	famReq.SetPathValue("id", "movie-demo-1")
	famRec := httptest.NewRecorder()
	svc.handleSaveWatchProgress(famRec, famReq)
	if famRec.Code != http.StatusOK {
		t.Fatalf("family 90%% save status=%d", famRec.Code)
	}
	for _, vid := range []string{familyGrp.ID, alice.ID, bob.ID, charlie.ID} {
		vp, err := store.GetViewerWatchProgress(ctx, vid, "movie-demo-1")
		if err != nil || !vp.Watched {
			t.Fatalf("expected viewer %s rolled down to watched=true, got %+v err=%v", vid, vp, err)
		}
	}

	// 4. Manual toggle unwatched for Charlie ONLY (Alice/Bob remain watched)
	togBody, _ := json.Marshal(map[string]any{"viewer_id": charlie.ID, "watched": false})
	togReq := httptest.NewRequest(http.MethodPut, "/api/watch-progress/movie-demo-1/watched", bytes.NewReader(togBody))
	togReq.SetPathValue("id", "movie-demo-1")
	togRec := httptest.NewRecorder()
	svc.handleToggleWatched(togRec, togReq)
	if togRec.Code != http.StatusOK {
		t.Fatalf("toggle unwatched status=%d", togRec.Code)
	}
	cp, _ := store.GetViewerWatchProgress(ctx, charlie.ID, "movie-demo-1")
	if cp.Watched || cp.PositionSec != 0 {
		t.Fatalf("expected Charlie unwatched at 0s, got %+v", cp)
	}
	apStill, _ := store.GetViewerWatchProgress(ctx, alice.ID, "movie-demo-1")
	if !apStill.Watched {
		t.Fatalf("expected Alice still watched after toggling Charlie unwatched")
	}

	// 5. Bulk TV Season toggle watched for Family -> rolls down to all 2 episodes for Family + Alice + Bob + Charlie
	bulkBody, _ := json.Marshal(map[string]any{"viewer_id": familyGrp.ID, "watched": true, "season_number": 1})
	bulkReq := httptest.NewRequest(http.MethodPut, "/api/watch-progress/tv/9002/watched", bytes.NewReader(bulkBody))
	bulkReq.SetPathValue("tmdbId", "9002")
	bulkRec := httptest.NewRecorder()
	svc.handleBulkToggleTVWatched(bulkRec, bulkReq)
	if bulkRec.Code != http.StatusOK {
		t.Fatalf("bulk tv watched status=%d body=%s", bulkRec.Code, bulkRec.Body.String())
	}
	for _, epID := range []string{"tv-demo-s1e1", "tv-demo-s1e2"} {
		for _, vid := range []string{familyGrp.ID, alice.ID, bob.ID, charlie.ID} {
			vp, err := store.GetViewerWatchProgress(ctx, vid, epID)
			if err != nil || !vp.Watched {
				t.Fatalf("expected bulk TV watched roll-down for %s on %s, got %+v err=%v", vid, epID, vp, err)
			}
		}
	}

	// 6. Verify ViewerStatusBadge hydration (initials + color + watched)
	badges := svc.buildViewerStatusesForItem(ctx, "movie-demo-1")
	foundAlice := false
	for _, b := range badges {
		if b.ViewerID == alice.ID {
			foundAlice = true
			if b.Initials != "AL" || !b.Watched || b.InProgress {
				t.Fatalf("unexpected Alice badge: %+v", b)
			}
		}
		if b.ViewerID == charlie.ID {
			t.Fatalf("expected unwatched Charlie excluded from active viewer_statuses, got %+v", b)
		}
	}
	if !foundAlice {
		t.Fatalf("expected Alice badge in viewer_statuses, got %+v", badges)
	}
}
