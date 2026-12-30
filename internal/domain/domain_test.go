package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

func TestSecretBoxAndSettingsResolver(t *testing.T) {
	box, err := NewSecretBox("", []byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	enc, err := box.Encrypt("super-secret-tmdb-key")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if !strings.HasPrefix(enc, encPrefix) || strings.Contains(enc, "super-secret") {
		t.Fatalf("unexpected ciphertext: %s", enc)
	}
	dec, err := box.Decrypt(enc)
	if err != nil || dec != "super-secret-tmdb-key" {
		t.Fatalf("Decrypt got %q err=%v", dec, err)
	}

	t.Setenv("TMDB_API_KEY", "env-tmdb-key")
	store := NewMemoryStore()
	resolver := NewSettingsResolver(store, box)

	cfg := resolver.Resolve(context.Background())
	if cfg.TMDBAPIKey != "env-tmdb-key" {
		t.Fatalf("expected env fallback, got %q", cfg.TMDBAPIKey)
	}

	if err := resolver.SaveOverrides(context.Background(), map[string]string{
		"tmdb_api_key": "db-override-key-999",
		"tmdb_region":  "gb",
	}, nil, "admin-1"); err != nil {
		t.Fatalf("SaveOverrides: %v", err)
	}

	cfg = resolver.Resolve(context.Background())
	if cfg.TMDBAPIKey != "db-override-key-999" || cfg.TMDBRegion != "GB" {
		t.Fatalf("expected DB overrides, got key=%q region=%q", cfg.TMDBAPIKey, cfg.TMDBRegion)
	}

	views := resolver.MaskedViews(context.Background())
	for _, v := range views {
		if v.Key == "tmdb_api_key" {
			if strings.Contains(v.Value, "override") {
				t.Fatalf("secret leaked in MaskedViews: %q", v.Value)
			}
			if v.Source != "db" || !v.Configured {
				t.Fatalf("unexpected view metadata: %+v", v)
			}
		}
	}
}

func TestFFprobeParsingAndTranscodePlanning(t *testing.T) {
	sampleProbe := `{
		"format": {
			"format_name": "matroska,webm",
			"duration": "3600.5",
			"size": "5368709120"
		},
		"streams": [
			{
				"index": 0,
				"codec_type": "video",
				"codec_name": "h264",
				"profile": "High",
				"width": 1920,
				"height": 1080,
				"color_transfer": "bt709",
				"disposition": {"default": 1}
			},
			{
				"index": 1,
				"codec_type": "audio",
				"codec_name": "aac",
				"profile": "HE-AAC",
				"channels": 6,
				"channel_layout": "5.1",
				"tags": {"language": "spa"},
				"disposition": {"default": 1}
			},
			{
				"index": 2,
				"codec_type": "audio",
				"codec_name": "aac",
				"profile": "HE-AAC",
				"channels": 6,
				"channel_layout": "5.1",
				"tags": {"language": "eng", "title": "English 5.1"},
				"disposition": {"default": 0}
			}
		]
	}`

	probe, err := ParseFFprobeJSON([]byte(sampleProbe))
	if err != nil {
		t.Fatalf("ParseFFprobeJSON: %v", err)
	}
	if probe.VideoCodec != "h264" || probe.Width != 1920 || probe.Height != 1080 {
		t.Fatalf("unexpected video probe: %+v", probe)
	}
	if probe.AudioDefaultOK {
		t.Fatalf("expected AudioDefaultOK=false because English track is not default")
	}
	if len(probe.AudioStreams) != 2 || !probe.AudioStreams[1].IsHEAAC {
		t.Fatalf("expected HE-AAC detection on audio streams: %+v", probe.AudioStreams)
	}

	mf := &MediaFile{
		ID:             "file-1",
		FilePath:       "/media/Movies/Sample.mkv",
		RelPath:        "Movies/Sample.mkv",
		FileName:       "Sample.mkv",
		SizeBytes:      5368709120,
		DurationSec:    3600.5,
		VideoCodec:     probe.VideoCodec,
		AudioCodec:     probe.AudioCodec,
		AudioProfile:   probe.AudioProfile,
		AudioChannels:  probe.AudioChannels,
		AudioDefaultOK: probe.AudioDefaultOK,
		AudioStreams:   probe.AudioStreams,
	}

	store := NewMemoryStore()
	prof, _ := store.GetDefaultTranscodeProfile(context.Background())
	flags, needs := ComputeComplianceFlags(mf, prof)
	if !needs {
		t.Fatalf("expected needs_transcode=true")
	}
	flagSet := strings.Join(flags, ",")
	for _, want := range []string{FlagNonHEVC, FlagHEAAC51, FlagMissingDefaultAudio} {
		if !strings.Contains(flagSet, want) {
			t.Fatalf("missing compliance flag %q in %v", want, flags)
		}
	}

	engine := NewFFmpegTranscodeEngine(NewSettingsResolver(store, nil))

	// With QSV available
	qsvPlan := engine.EvaluateFile(mf, prof, TranscodeCapabilities{
		FFmpegAvailable: true,
		QSVAvailable:    true,
		ActiveEncoder:   "hevc_qsv",
	})
	if !qsvPlan.NeedsWork || qsvPlan.VideoAction != "hevc_qsv" {
		t.Fatalf("expected hevc_qsv plan, got %+v", qsvPlan)
	}
	if !strings.Contains(qsvPlan.CommandString, "eac3") || !strings.Contains(qsvPlan.CommandString, "384k") || !strings.Contains(qsvPlan.CommandString, "-disposition:a:0 default") {
		t.Fatalf("expected EAC3 5.1 384k + disposition:a:0 default in command: %s", qsvPlan.CommandString)
	}

	// Without QSV -> graceful CPU fallback
	cpuPlan := engine.EvaluateFile(mf, prof, TranscodeCapabilities{
		FFmpegAvailable: true,
		QSVAvailable:    false,
		ActiveEncoder:   "libx265",
	})
	if cpuPlan.VideoAction != "libx265" {
		t.Fatalf("expected CPU libx265 fallback, got %+v", cpuPlan)
	}

	// Already HEVC + compliant EAC3 + English default -> skipped
	compliant := &MediaFile{
		FilePath:       "/media/Movies/Clean.mkv",
		VideoCodec:     "hevc",
		AudioDefaultOK: true,
		AudioStreams: []AudioStreamInfo{
			{AudioIndex: 0, Codec: "eac3", Channels: 6, Language: "eng", IsDefault: true},
		},
	}
	skipPlan := engine.EvaluateFile(compliant, prof, TranscodeCapabilities{FFmpegAvailable: true, QSVAvailable: true})
	if skipPlan.NeedsWork {
		t.Fatalf("expected compliant file to be skipped, got %+v", skipPlan)
	}
}

func TestAtomicReplaceMediaFile(t *testing.T) {
	dir := t.TempDir()
	orig := filepath.Join(dir, "movie.mp4")
	tempOut := filepath.Join(dir, "encoded.mkv")
	dest := filepath.Join(dir, "movie.mkv")

	if err := os.WriteFile(orig, []byte("original-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tempOut, []byte("new-hevc-data"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := atomicReplaceMediaFile(tempOut, orig, dest, true); err != nil {
		t.Fatalf("atomicReplaceMediaFile: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != "new-hevc-data" {
		t.Fatalf("expected new-hevc-data at %s, got %q err=%v", dest, string(got), err)
	}
	if _, err := os.Stat(orig + ".bak"); err != nil {
		t.Fatalf("expected backup file %s.bak to exist: %v", orig, err)
	}
}

func TestDiscoverCrossRefAuditAndMCPTools(t *testing.T) {
	// Mock TMDB, Plex, Radarr, Sonarr, NZBGet, and Gemini servers.
	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/tmdb/trending"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"page": 1, "total_pages": 1, "total_results": 2,
				"results": []map[string]any{
					{"id": 101, "media_type": "movie", "title": "Prism Horizon", "release_date": "2026-05-01", "vote_average": 8.4},
					{"id": 202, "media_type": "tv", "name": "Signal Drift", "first_air_date": "2026-02-14", "vote_average": 8.1},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/tmdb/movie/101"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": 101, "title": "Prism Horizon", "release_date": "2026-05-01", "runtime": 124,
				"overview": "Sci-fi cinema showcase.", "vote_average": 8.4,
				"watch/providers": map[string]any{
					"results": map[string]any{
						"US": map[string]any{
							"flatrate": []map[string]any{{"provider_id": 8, "provider_name": "Netflix"}},
						},
					},
				},
			})
		case r.URL.Path == "/plex/":
			_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{"friendlyName": "HomePlex", "version": "1.41"}})
		case r.URL.Path == "/plex/library/sections":
			_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{
				"Directory": []map[string]any{{"key": "1", "title": "Movies", "type": "movie"}},
			}})
		case r.URL.Path == "/plex/library/sections/1/all":
			_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{
				"Metadata": []map[string]any{
					{"ratingKey": "99", "title": "Prism Horizon", "year": 2026, "Guid": []map[string]any{{"id": "tmdb://101"}}},
				},
			}})
		case strings.HasPrefix(r.URL.Path, "/plex/library/recentlyAdded"):
			_ = json.NewEncoder(w).Encode(map[string]any{"MediaContainer": map[string]any{"Metadata": []any{}}})
		case strings.HasPrefix(r.URL.Path, "/plex/library/sections/all/refresh"):
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/radarr/api/v3/movie":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 10, "title": "Missing Classic", "tmdbId": 999, "monitored": true, "hasFile": false},
			})
		case strings.HasPrefix(r.URL.Path, "/radarr/api/v3/movie/lookup/tmdb"):
			_ = json.NewEncoder(w).Encode(map[string]any{"title": "New SciFi", "tmdbId": 555})
		case r.URL.Path == "/radarr/api/v3/qualityprofile":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "name": "HD-1080p"}})
		case r.URL.Path == "/radarr/api/v3/rootfolder":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "path": "/media/Movies", "freeSpace": 1000000}})
		case r.URL.Path == "/radarr/api/v3/queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"records": []any{}})
		case r.URL.Path == "/radarr/api/v3/health":
			_ = json.NewEncoder(w).Encode([]any{})
		case r.URL.Path == "/radarr/api/v3/command":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 1})
		case r.URL.Path == "/sonarr/api/v3/series":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 20, "title": "Signal Drift", "tmdbId": 202, "monitored": true, "statistics": map[string]any{"episodeCount": 8, "episodeFileCount": 0}},
			})
		case r.URL.Path == "/sonarr/api/v3/queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"records": []any{}})
		case r.URL.Path == "/sonarr/api/v3/health":
			_ = json.NewEncoder(w).Encode([]any{})
		case r.URL.Path == "/sonarr/api/v3/command":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 2})
		case r.URL.Path == "/nzbget/jsonrpc":
			var rpc struct {
				Method string `json:"method"`
			}
			_ = json.NewDecoder(r.Body).Decode(&rpc)
			switch rpc.Method {
			case "status":
				_ = json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"DownloadPaused": true}})
			case "listgroups":
				_ = json.NewEncoder(w).Encode(map[string]any{"result": []map[string]any{{"NZBID": 7, "NZBName": "Stalled.Release", "Status": "PAUSED", "Health": 1000}}})
			case "history":
				_ = json.NewEncoder(w).Encode(map[string]any{"result": []any{}})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"result": true})
			}
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer mockSrv.Close()

	store := NewMemoryStore()
	box, _ := NewSecretBox("", []byte("0123456789abcdef0123456789abcdef"))
	resolver := NewSettingsResolver(store, box)
	_ = resolver.SaveOverrides(context.Background(), map[string]string{
		"tmdb_api_key":   "test-tmdb",
		"plex_url":       mockSrv.URL + "/plex",
		"plex_token":     "test-plex-tok",
		"radarr_url":     mockSrv.URL + "/radarr",
		"radarr_api_key": "test-radarr",
		"sonarr_url":     mockSrv.URL + "/sonarr",
		"sonarr_api_key": "test-sonarr",
		"nzbget_url":     mockSrv.URL + "/nzbget",
	}, nil, "admin")

	// Seed a non-compliant HE-AAC 5.1 media file
	_ = store.UpsertMediaFile(context.Background(), &MediaFile{
		FilePath:        "/media/Movies/Problem.mkv",
		RelPath:         "Movies/Problem.mkv",
		FileName:        "Problem.mkv",
		SizeBytes:       6 << 30,
		VideoCodec:      "h264",
		AudioCodec:      "aac",
		AudioProfile:    "HE-AAC",
		AudioChannels:   6,
		AudioDefaultOK:  false,
		AudioStreams:    []AudioStreamInfo{{AudioIndex: 0, Codec: "aac", Profile: "HE-AAC", Channels: 6, Language: "eng", IsHEAAC: true}},
		ComplianceFlags: []string{FlagNonHEVC, FlagHEAAC51, FlagMissingDefaultAudio},
		NeedsTranscode:  true,
	})

	tmdb := NewTMDBProvider(resolver, mockSrv.Client())
	tmdb.SetBaseURL(mockSrv.URL + "/tmdb")
	plex := NewPlexLibraryProvider(resolver, mockSrv.Client())
	arr := NewArrAcquisitionProvider(resolver, mockSrv.Client())
	engine := NewFFmpegTranscodeEngine(resolver)

	cfg := &config.Config{
		AppSlug:      "media",
		AppName:      "Media",
		PublicOrigin: "https://media.example.com",
		SessionKey:   []byte("0123456789abcdef0123456789abcdef"),
	}
	authStore := auth.NewMemoryStore()
	authSvc := auth.NewService(cfg, authStore, nil)
	mcpSrv := mcp.NewServer(cfg, mcp.NewMemoryStore(), authSvc, authStore)

	svc := NewService(Options{
		Config:      cfg,
		Store:       store,
		SecretBox:   box,
		Broker:      sse.NewBroker(),
		Catalog:     tmdb,
		Library:     plex,
		Acquisition: arr,
		Engine:      engine,
	})

	mux := http.NewServeMux()
	svc.Register(mux, mcpSrv)
	svc.crossRef.RefreshLocal(context.Background())
	svc.crossRef.RefreshRemote(context.Background())

	// 1. Test /api/discover cross-referencing Plex (In Library) + Sonarr (Monitored)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/discover?section=trending", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/discover status=%d body=%s", rec.Code, rec.Body.String())
	}
	var disc DiscoverResult
	if err := json.Unmarshal(rec.Body.Bytes(), &disc); err != nil {
		t.Fatal(err)
	}
	if len(disc.Items) != 2 {
		t.Fatalf("expected 2 discover items, got %d", len(disc.Items))
	}
	if disc.Items[0].LocalStatus != LocalStatusInLibrary {
		t.Fatalf("expected Prism Horizon to be in_library, got %q", disc.Items[0].LocalStatus)
	}
	if disc.Items[1].LocalStatus != LocalStatusMonitored {
		t.Fatalf("expected Signal Drift to be monitored, got %q", disc.Items[1].LocalStatus)
	}

	// 2. Test /api/audit/run + 1-click fix
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/audit/run", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/audit/run status=%d body=%s", rec.Code, rec.Body.String())
	}
	var auditDetail AuditRunDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &auditDetail); err != nil {
		t.Fatal(err)
	}
	if auditDetail.Run.FindingsCount < 3 || auditDetail.Run.ExecutiveSummary == "" {
		t.Fatalf("expected rich audit findings & summary, got %+v", auditDetail.Run)
	}

	// Apply 1-click transcode fix on HE-AAC finding
	fixed := false
	for _, f := range auditDetail.Findings {
		if f.FixAction == FixActionQueueTranscode {
			fRec := httptest.NewRecorder()
			mux.ServeHTTP(fRec, httptest.NewRequest(http.MethodPost, "/api/audit/findings/"+f.ID+"/fix", nil))
			if fRec.Code != http.StatusOK {
				t.Fatalf("POST fix failed status=%d body=%s", fRec.Code, fRec.Body.String())
			}
			fixed = true
			break
		}
	}
	if !fixed {
		t.Fatalf("expected a queue_transcode finding to fix")
	}

	// 3. Test dry-run enqueue via HTTP API
	files, _, _ := store.ListMediaFiles(context.Background(), "all", "", 10, 0)
	body, _ := json.Marshal(map[string]any{"file_ids": []string{files[0].ID}, "mode": JobModeDryRun})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/transcode/jobs", bytes.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/transcode/jobs status=%d body=%s", rec.Code, rec.Body.String())
	}
}
