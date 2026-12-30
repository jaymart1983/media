package domain

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/db"
)

func TestPostgresStoreRoundTrip(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping live PostgreSQL 16 store test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer pool.Close()

	store := NewPostgresStore(pool)

	// 1. Default profile seeded by migration 0008
	prof, err := store.GetDefaultTranscodeProfile(ctx)
	if err != nil || prof == nil {
		t.Fatalf("GetDefaultTranscodeProfile: %v", err)
	}
	if prof.TargetAudioCodec != "eac3" || prof.TargetAudioBitrate != "384k" {
		t.Fatalf("unexpected default profile: %+v", prof)
	}

	// 2. Settings upsert + delete
	if err := store.UpsertSetting(ctx, SettingRecord{
		Key:       "tmdb_region",
		ValueEnc:  "US",
		IsSecret:  false,
		UpdatedBy: "pg-test",
	}); err != nil {
		t.Fatalf("UpsertSetting: %v", err)
	}
	settings, err := store.ListSettings(ctx)
	if err != nil || len(settings) == 0 {
		t.Fatalf("ListSettings: %v (len=%d)", err, len(settings))
	}

	// 3. MediaFile upsert + filter + job + stats
	mf := &MediaFile{
		FilePath:        "/media/Movies/PGTest.mkv",
		RelPath:         "Movies/PGTest.mkv",
		LibraryFolder:   "Movies",
		FileName:        "PGTest.mkv",
		Container:       "matroska",
		SizeBytes:       4 << 30,
		DurationSec:     5400,
		VideoCodec:      "h264",
		Width:           1920,
		Height:          1080,
		AudioCodec:      "aac",
		AudioProfile:    "HE-AAC",
		AudioChannels:   6,
		AudioDefaultOK:  false,
		AudioStreams:    []AudioStreamInfo{{AudioIndex: 0, Codec: "aac", Profile: "HE-AAC", Channels: 6, Language: "eng", IsHEAAC: true}},
		ComplianceFlags: []string{FlagNonHEVC, FlagHEAAC51, FlagMissingDefaultAudio},
		NeedsTranscode:  true,
	}
	if err := store.UpsertMediaFile(ctx, mf); err != nil {
		t.Fatalf("UpsertMediaFile: %v", err)
	}
	listed, total, err := store.ListMediaFiles(ctx, FlagHEAAC51, "PGTest", 10, 0)
	if err != nil || total < 1 || len(listed) < 1 {
		t.Fatalf("ListMediaFiles: total=%d err=%v", total, err)
	}

	job := &TranscodeJob{
		FileID:        mf.ID,
		FilePath:      mf.FilePath,
		ProfileID:     prof.ID,
		Status:        JobStatusQueued,
		Mode:          JobModeDryRun,
		PlannedAction: "Video -> HEVC (CPU libx265)",
		OriginalBytes: mf.SizeBytes,
		CreatedBy:     "pg-test",
	}
	if err := store.CreateTranscodeJob(ctx, job); err != nil {
		t.Fatalf("CreateTranscodeJob: %v", err)
	}
	stats, err := store.GetTranscodeStats(ctx)
	if err != nil || stats.TotalFiles < 1 || stats.HEAAC51Count < 1 {
		t.Fatalf("GetTranscodeStats: %+v err=%v", stats, err)
	}

	// 4. Audit run + findings + resolve
	run := &AuditRun{
		Trigger:          "manual",
		Status:           "completed",
		AIProvider:       "deterministic",
		ExecutiveSummary: "PG roundtrip audit summary",
		Recommendations:  []string{"Normalize HE-AAC 5.1"},
		Metrics:          map[string]any{"total_files": 1},
		FindingsCount:    1,
		CriticalCount:    1,
		TriggeredBy:      "pg-test",
	}
	if err := store.CreateAuditRun(ctx, run); err != nil {
		t.Fatalf("CreateAuditRun: %v", err)
	}
	finding := AuditFinding{
		RunID:      run.ID,
		Category:   "transcode",
		Severity:   "critical",
		Title:      "HE-AAC 5.1 test finding",
		Detail:     "Test detail",
		FixAction:  FixActionQueueTranscode,
		FixPayload: map[string]any{"file_id": mf.ID},
	}
	if err := store.InsertAuditFindings(ctx, []AuditFinding{finding}); err != nil {
		t.Fatalf("InsertAuditFindings: %v", err)
	}
	latest, err := store.GetLatestAuditRun(ctx)
	if err != nil || len(latest.Findings) != 1 {
		t.Fatalf("GetLatestAuditRun: %v", err)
	}
	if err := store.ResolveAuditFinding(ctx, latest.Findings[0].ID); err != nil {
		t.Fatalf("ResolveAuditFinding: %v", err)
	}

	// 5. Phase 2 Cinema Library, Newznab Indexers, Watchlist & Download Activities
	ix := &NewznabIndexer{Name: "PGIndexer", BaseURL: "https://idx.example", APIKey: "enc-key", Categories: "2000,5000", Priority: 10, Enabled: true}
	if err := store.UpsertNewznabIndexer(ctx, ix); err != nil {
		t.Fatalf("UpsertNewznabIndexer: %v", err)
	}
	libItem := &CinemaLibraryItem{
		MediaType: "movie", TMDBID: 777, Title: "PG Cinema Film", SortTitle: "pg cinema film",
		Year: 2026, FilePath: "/media/Movies/PG Cinema Film (2026)/PG Cinema Film (2026).mkv",
		VideoCodec: "hevc", Width: 3840, Height: 2160, HDR: true, AudioCodec: "eac3", AudioChannels: 6,
	}
	if err := store.UpsertLibraryItem(ctx, libItem); err != nil {
		t.Fatalf("UpsertLibraryItem: %v", err)
	}
	wl := &WatchlistItem{UserID: "pg-test", TMDBID: 888, MediaType: "movie", Title: "Upcoming Film", Year: 2027, ReleaseDate: "2027-06-01", AutoDownload: true}
	if err := store.UpsertWatchlistItem(ctx, wl); err != nil {
		t.Fatalf("UpsertWatchlistItem: %v", err)
	}
	act := &DownloadActivity{UserID: "pg-test", TMDBID: 777, MediaType: "movie", Title: "PG Cinema Film", Stage: "ready", ProgressPct: 100, LibraryItemID: libItem.ID}
	if err := store.CreateDownloadActivity(ctx, act); err != nil {
		t.Fatalf("CreateDownloadActivity: %v", err)
	}

	// 6. Phase 3 Watch Progress & 6-Char TV Pairing / Devices
	wp := &WatchProgress{UserID: "pg-test", LibraryItemID: libItem.ID, PositionSec: 420, DurationSec: 7200, Completed: false, AudioTrack: 0, SubtitleTrack: -1}
	if err := store.UpsertWatchProgress(ctx, wp); err != nil {
		t.Fatalf("UpsertWatchProgress: %v", err)
	}
	gotWP, err := store.GetWatchProgress(ctx, "pg-test", libItem.ID)
	if err != nil || gotWP.PositionSec != 420 {
		t.Fatalf("GetWatchProgress: %+v err=%v", gotWP, err)
	}
	wpList, err := store.ListWatchProgress(ctx, "pg-test", 10)
	if err != nil || len(wpList) < 1 {
		t.Fatalf("ListWatchProgress: len=%d err=%v", len(wpList), err)
	}

	pc := &TVPairingCode{
		Code:           "PG42TV",
		PollSecretHash: hashTVToken("poll-secret-pg"),
		DeviceName:     "PG Living Room TV",
		Status:         "pending",
		ExpiresAt:      time.Now().UTC().Add(10 * time.Minute),
	}
	if err := store.CreateTVPairingCode(ctx, pc); err != nil {
		t.Fatalf("CreateTVPairingCode: %v", err)
	}
	gotPC, err := store.GetTVPairingCode(ctx, "PG42TV")
	if err != nil || gotPC.DeviceName != "PG Living Room TV" {
		t.Fatalf("GetTVPairingCode: %+v err=%v", gotPC, err)
	}
	gotPC.Status = "approved"
	gotPC.ApprovedUserID = "pg-test"
	if err := store.UpdateTVPairingCode(ctx, gotPC); err != nil {
		t.Fatalf("UpdateTVPairingCode: %v", err)
	}

	dev := &TVDevice{UserID: "pg-test", DeviceName: "PG Living Room TV", TokenHash: hashTVToken("media_tv_pgtest123")}
	if err := store.CreateTVDevice(ctx, dev); err != nil {
		t.Fatalf("CreateTVDevice: %v", err)
	}
	gotDev, err := store.GetTVDeviceByTokenHash(ctx, dev.TokenHash)
	if err != nil || gotDev.ID != dev.ID {
		t.Fatalf("GetTVDeviceByTokenHash: %+v err=%v", gotDev, err)
	}
	devs, err := store.ListTVDevices(ctx, "pg-test")
	if err != nil || len(devs) < 1 {
		t.Fatalf("ListTVDevices: len=%d err=%v", len(devs), err)
	}
	if err := store.RevokeTVDevice(ctx, dev.ID, "pg-test"); err != nil {
		t.Fatalf("RevokeTVDevice: %v", err)
	}

	// 7. Phase 3B 4-Digit TV APK Download Codes
	dlCode := &TVAppDownloadCode{
		UserID:    "pg-test",
		CodeHash:  hashAppDownloadCode("4242"),
		Status:    "active",
		ExpiresAt: time.Now().UTC().Add(10 * time.Minute),
	}
	if err := store.CreateTVAppDownloadCode(ctx, dlCode); err != nil {
		t.Fatalf("CreateTVAppDownloadCode: %v", err)
	}
	gotDL, err := store.GetActiveTVAppDownloadCodeByHash(ctx, dlCode.CodeHash)
	if err != nil || gotDL.ID != dlCode.ID {
		t.Fatalf("GetActiveTVAppDownloadCodeByHash: %+v err=%v", gotDL, err)
	}
	if err := store.IncrementFailedTVAppDownloadCodes(ctx, 5); err != nil {
		t.Fatalf("IncrementFailedTVAppDownloadCodes: %v", err)
	}
	if err := store.RevokeTVAppDownloadCode(ctx, dlCode.ID, "pg-test"); err != nil {
		t.Fatalf("RevokeTVAppDownloadCode: %v", err)
	}

	// 8. Phase 4 Persistent Discover SWR Cache (0012_discover_cache)
	now := time.Now().UTC()
	dc := &DiscoverCacheEntry{
		CacheKey:    "pg-discover-test-key",
		Kind:        "discover",
		PayloadJSON: []byte(`{"section":"current","items":[]}`),
		FetchedAt:   now,
		ExpiresAt:   now.Add(4 * time.Hour),
		StaleUntil:  now.Add(24 * time.Hour),
	}
	if err := store.UpsertDiscoverCache(ctx, dc); err != nil {
		t.Fatalf("UpsertDiscoverCache: %v", err)
	}
	gotDC, err := store.GetDiscoverCache(ctx, dc.CacheKey)
	if err != nil || gotDC.CacheKey != dc.CacheKey {
		t.Fatalf("GetDiscoverCache: %+v err=%v", gotDC, err)
	}

	// 9. Phase 5 Trailers & User UI Preferences (0013_trailers_and_ui_prefs)
	prefs := &UserUIPrefs{
		UserID:           "pg-test",
		AutoplayTrailers: true,
		TrailerDelaySec:  5,
		GridColumns:      7,
	}
	if err := store.UpsertUserUIPrefs(ctx, prefs); err != nil {
		t.Fatalf("UpsertUserUIPrefs: %v", err)
	}
	gotPrefs, err := store.GetUserUIPrefs(ctx, "pg-test")
	if err != nil || gotPrefs.GridColumns != 7 || !gotPrefs.AutoplayTrailers || gotPrefs.TrailerDelaySec != 5 {
		t.Fatalf("GetUserUIPrefs: %+v err=%v", gotPrefs, err)
	}
}
