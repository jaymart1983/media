package domain

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

type countingCatalog struct {
	discoverCalls atomic.Int32
	searchCalls   atomic.Int32
	detailsCalls  atomic.Int32
	genresCalls   atomic.Int32
}

func (c *countingCatalog) Name() string                  { return "counting-tmdb" }
func (c *countingCatalog) Configured(context.Context) bool { return true }
func (c *countingCatalog) Providers(context.Context) []StreamingProvider {
	return []StreamingProvider{{ID: 8, Slug: "netflix", Name: "Netflix", Color: "#e50914"}}
}
func (c *countingCatalog) Genres(_ context.Context, mediaType string) ([]Genre, error) {
	c.genresCalls.Add(1)
	if mediaType == "tv" {
		return []Genre{{ID: 10765, Name: "Sci-Fi & Fantasy"}, {ID: 18, Name: "Drama"}}, nil
	}
	return []Genre{{ID: 878, Name: "Science Fiction"}, {ID: 28, Name: "Action"}}, nil
}
func (c *countingCatalog) Discover(_ context.Context, req DiscoverQuery) (*DiscoverResult, error) {
	c.discoverCalls.Add(1)
	mt := req.MediaType
	if mt == "" {
		mt = "movie"
	}
	return &DiscoverResult{
		Section:    req.ReleaseFilter,
		Region:     "US",
		Page:       1,
		TotalPages: 1,
		Configured: true,
		Items: []DiscoverItem{
			{TMDBID: 101, MediaType: mt, Title: "Cached Odyssey", Year: 2025, VoteAverage: 8.5, LocalStatus: LocalStatusNotInLibrary},
		},
	}, nil
}
func (c *countingCatalog) Search(_ context.Context, query string, mediaType string, page int) (*DiscoverResult, error) {
	c.searchCalls.Add(1)
	if mediaType == "tv" {
		return &DiscoverResult{
			Configured: true,
			Items:      []DiscoverItem{{TMDBID: 9001, MediaType: "tv", Title: "Cosmic Horizon", Year: 2025, PosterURL: "https://image.tmdb.org/t/p/w500/tv.jpg"}},
		}, nil
	}
	return &DiscoverResult{
		Configured: true,
		Items:      []DiscoverItem{{TMDBID: 101, MediaType: "movie", Title: "Cached Odyssey", Year: 2025, PosterURL: "https://image.tmdb.org/t/p/w500/mov.jpg"}},
	}, nil
}
func (c *countingCatalog) Details(_ context.Context, mediaType string, tmdbID int) (*TitleDetails, error) {
	c.detailsCalls.Add(1)
	if mediaType == "tv" {
		return &TitleDetails{
			TMDBID: tmdbID, MediaType: "tv", Title: "Cosmic Horizon", Year: 2025,
			Genres: []Genre{{ID: 10765, Name: "Sci-Fi & Fantasy"}},
		}, nil
	}
	return &TitleDetails{
		TMDBID: tmdbID, MediaType: "movie", Title: "Cached Odyssey", Year: 2025,
		Genres: []Genre{{ID: 878, Name: "Science Fiction"}, {ID: 28, Name: "Action"}},
	}, nil
}

type failOnHTTPCallLibrary struct {
	calls atomic.Int32
}

func (f *failOnHTTPCallLibrary) Name() string                  { return "plex-spy" }
func (f *failOnHTTPCallLibrary) Configured(context.Context) bool { return true }
func (f *failOnHTTPCallLibrary) Health(context.Context) LibraryHealth {
	return LibraryHealth{Configured: true, Reachable: true}
}
func (f *failOnHTTPCallLibrary) Inventory(context.Context) (*LibraryInventory, error) {
	f.calls.Add(1)
	return &LibraryInventory{MoviesByTMDB: map[int]LibraryItem{}, TVByTMDB: map[int]LibraryItem{}, ByTitleYear: map[string]LibraryItem{}}, nil
}
func (f *failOnHTTPCallLibrary) RefreshLibrary(context.Context, string) error { return nil }
func (f *failOnHTTPCallLibrary) ProxyPoster(context.Context, string) ([]byte, string, error) {
	return nil, "", ErrNotFound
}

type stubProbeEngine struct {
	probes atomic.Int32
}

func (s *stubProbeEngine) Name() string { return "stub-probe" }
func (s *stubProbeEngine) Capabilities(context.Context) TranscodeCapabilities {
	return TranscodeCapabilities{}
}
func (s *stubProbeEngine) ProbeFile(_ context.Context, filePath string) (*ProbeResult, error) {
	s.probes.Add(1)
	info, _ := os.Stat(filePath)
	sz := int64(1024)
	if info != nil {
		sz = info.Size()
	}
	return &ProbeResult{
		Container:     "matroska",
		SizeBytes:     sz,
		DurationSec:   3600,
		VideoCodec:    "hevc",
		Width:         3840,
		Height:        2160,
		HDR:           true,
		AudioCodec:    "eac3",
		AudioChannels: 6,
	}, nil
}
func (s *stubProbeEngine) EvaluateFile(*MediaFile, *TranscodeProfile, TranscodeCapabilities) TranscodePlan {
	return TranscodePlan{}
}
func (s *stubProbeEngine) Execute(context.Context, *TranscodeJob, *MediaFile, *TranscodeProfile, func(TranscodeProgress)) (*TranscodeOutcome, error) {
	return &TranscodeOutcome{Skipped: true}, nil
}

func TestDiscoverPersistentSWRCacheAndZeroLiveBlockingHTTP(t *testing.T) {
	store := NewMemoryStore()
	_ = store.UpsertLibraryItem(context.Background(), &CinemaLibraryItem{
		MediaType: "movie", TMDBID: 101, Title: "Cached Odyssey", Year: 2025,
		FilePath: "/media/Movies/Cached Odyssey (2025)/Cached Odyssey (2025).mkv",
		Genres:   []string{"Science Fiction", "Action"},
	})

	cat := &countingCatalog{}
	plexSpy := &failOnHTTPCallLibrary{}
	svc := NewService(Options{Store: store, Catalog: cat, Library: plexSpy})
	svc.crossRef.RefreshLocal(context.Background())

	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// 1. First Discover call populates persistent cache; ZERO calls to plexSpy on request path!
	req1 := httptest.NewRequest(http.MethodGet, "/api/discover?media_type=movie&release=current&page=1", nil)
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("discover1 status=%d body=%s", rec1.Code, rec1.Body.String())
	}
	var res1 DiscoverResult
	_ = json.Unmarshal(rec1.Body.Bytes(), &res1)
	if len(res1.Items) != 1 || res1.Items[0].LocalStatus != LocalStatusInLibrary {
		t.Fatalf("expected item enriched as in_library from in-memory crossRef, got %+v", res1.Items)
	}
	if plexSpy.calls.Load() != 0 {
		t.Fatalf("expected ZERO live Plex HTTP calls on Discover request path, got %d", plexSpy.calls.Load())
	}

	// 2. Second Discover call hits cache (zero additional TMDB calls)
	req2 := httptest.NewRequest(http.MethodGet, "/api/discover?media_type=movie&release=current&page=1", nil)
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("discover2 status=%d", rec2.Code)
	}
	if cat.discoverCalls.Load() != 1 {
		t.Fatalf("expected 1 TMDB discover call (2nd hit cache), got %d", cat.discoverCalls.Load())
	}

	// 3. Stale-while-revalidate: backdate expires_at (within stale_until) -> serves immediately & refreshes async
	key := makeCacheKey("discover", "", "movie", "current", "0", "0", "US", "1", "")
	svc.discoverCache.mu.Lock()
	ent := svc.discoverCache.mem[key]
	ent.ExpiresAt = time.Now().UTC().Add(-1 * time.Minute)
	ent.StaleUntil = time.Now().UTC().Add(12 * time.Hour)
	svc.discoverCache.mem[key] = ent
	svc.discoverCache.mu.Unlock()

	req3 := httptest.NewRequest(http.MethodGet, "/api/discover?media_type=movie&release=current&page=1", nil)
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("discover3 SWR status=%d", rec3.Code)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && cat.discoverCalls.Load() < 2 {
		time.Sleep(15 * time.Millisecond)
	}
	if cat.discoverCalls.Load() < 2 {
		t.Fatalf("expected async SWR background refresh to fire, calls=%d", cat.discoverCalls.Load())
	}

	// 4. Meta exposes personalized top library genres ("Your Genres")
	metaReq := httptest.NewRequest(http.MethodGet, "/api/discover/meta", nil)
	metaRec := httptest.NewRecorder()
	mux.ServeHTTP(metaRec, metaReq)
	if metaRec.Code != http.StatusOK {
		t.Fatalf("discover meta status=%d", metaRec.Code)
	}
	var meta struct {
		LibraryMovieGenres []LibraryGenreStat `json:"library_movie_genres"`
	}
	_ = json.Unmarshal(metaRec.Body.Bytes(), &meta)
	if len(meta.LibraryMovieGenres) != 2 {
		t.Fatalf("expected 2 library_movie_genres, got %+v", meta.LibraryMovieGenres)
	}
}

func TestShouldSkipMediaDirAndAsyncLibraryScanner(t *testing.T) {
	// Verify recycle / hidden / Synology / cache directories are skipped
	skippedDirs := []string{"#recycle", "@eaDir", ".radarr_recycle", ".tdarr_cache", ".Trash-1000", ".hidden", "#snapshot"}
	for _, d := range skippedDirs {
		if !shouldSkipMediaDir(d) {
			t.Fatalf("expected %q to be skipped", d)
		}
	}
	if shouldSkipMediaDir("Movies") || shouldSkipMediaDir("TV Shows") || shouldSkipMediaDir("Season 01") {
		t.Fatalf("normal media folders must NOT be skipped")
	}

	root := t.TempDir()
	// Create junk recycle/hidden dirs with video files that MUST be skipped
	for _, junk := range []string{"#recycle/Old.Movie.mkv", ".radarr_recycle/Del.mkv", ".tdarr_cache/tmp.mkv", "@eaDir/meta.mkv"} {
		p := filepath.Join(root, junk)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("junk"), 0o644)
	}
	// Create 1 Movie + 3 TV episodes of the same show
	validFiles := []string{
		"Movies/Cached Odyssey (2025)/Cached Odyssey (2025).mkv",
		"TV/Cosmic Horizon/Season 01/Cosmic Horizon - S01E01.mkv",
		"TV/Cosmic Horizon/Season 01/Cosmic Horizon - S01E02.mkv",
		"TV/Cosmic Horizon/Season 01/Cosmic Horizon - S01E03.mkv",
	}
	for _, rel := range validFiles {
		p := filepath.Join(root, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("valid-video-payload-"+rel), 0o644)
	}

	t.Setenv("MEDIA_ROOT", root)
	store := NewMemoryStore()
	cat := &countingCatalog{}
	eng := &stubProbeEngine{}
	svc := NewService(Options{Store: store, Catalog: cat, Engine: eng})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// 1. Trigger async POST /api/library/scan -> returns 202 Accepted immediately
	scanReq := httptest.NewRequest(http.MethodPost, "/api/library/scan", nil)
	scanRec := httptest.NewRecorder()
	mux.ServeHTTP(scanRec, scanReq)
	if scanRec.Code != http.StatusAccepted {
		t.Fatalf("POST /api/library/scan expected 202, got %d: %s", scanRec.Code, scanRec.Body.String())
	}

	// Poll GET /api/library/scan/status until done
	var st LibraryScanStatus
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		stReq := httptest.NewRequest(http.MethodGet, "/api/library/scan/status", nil)
		stRec := httptest.NewRecorder()
		mux.ServeHTTP(stRec, stReq)
		_ = json.Unmarshal(stRec.Body.Bytes(), &st)
		if !st.Running && st.Phase == "done" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if st.Phase != "done" || st.Total != 4 || st.Added != 4 || st.MoviesCount != 1 || st.TVCount != 3 {
		t.Fatalf("unexpected scan status after 1st run: %+v", st)
	}
	// Verify TMDB Search was deduplicated across all 3 TV episodes (only 2 total searches: 1 movie + 1 TV show!)
	if cat.searchCalls.Load() != 2 {
		t.Fatalf("expected 2 deduplicated TMDB searches (1 movie + 1 show across 3 eps), got %d", cat.searchCalls.Load())
	}

	// 2. Second incremental scan skips all 4 unchanged files (0 extra probes!)
	probesBefore := eng.probes.Load()
	st2, err := svc.libScanner.RunScanSync(context.Background(), false)
	if err != nil {
		t.Fatalf("RunScanSync incremental: %v", err)
	}
	if st2.Skipped != 4 || eng.probes.Load() != probesBefore {
		t.Fatalf("expected 4 skipped and 0 new probes on incremental scan, got st=%+v probes=%d", st2, eng.probes.Load()-probesBefore)
	}

	// 3. Unified GET /api/library returns all movies & shows with genres populated
	libReq := httptest.NewRequest(http.MethodGet, "/api/library", nil)
	libRec := httptest.NewRecorder()
	mux.ServeHTTP(libRec, libReq)
	if libRec.Code != http.StatusOK {
		t.Fatalf("GET /api/library status=%d", libRec.Code)
	}
	var libResp struct {
		Movies []CinemaLibraryItem `json:"movies"`
		Shows  []TVShowGroup       `json:"shows"`
	}
	_ = json.Unmarshal(libRec.Body.Bytes(), &libResp)
	if len(libResp.Movies) != 1 || len(libResp.Movies[0].Genres) != 2 || len(libResp.Shows) != 1 || libResp.Shows[0].EpisodeCount != 3 {
		t.Fatalf("unexpected /api/library response: %+v", libResp)
	}
}
