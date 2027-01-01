package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/ai"
)

type settingSpec struct {
	Key         string
	Label       string
	Group       string
	EnvVars     []string
	Default     string
	IsSecret    bool
	Placeholder string
}

var integrationSettingSpecs = []settingSpec{
	{Key: "tmdb_api_key", Label: "TMDB API Key or v4 Bearer Token", Group: "TMDB API (Discover & Metadata)", EnvVars: []string{"TMDB_API_KEY", "MEDIA_TMDB_API_KEY"}, IsSecret: true, Placeholder: "TMDB v3 API key or v4 JWT Read Access Token"},
	{Key: "tmdb_region", Label: "Watch Provider Region", Group: "TMDB API (Discover & Metadata)", EnvVars: []string{"TMDB_REGION"}, Default: "US", IsSecret: false, Placeholder: "US"},

	{Key: "gemini_api_key", Label: "Gemini API Key", Group: "Gemini AI (Audit & Assistant)", EnvVars: []string{"GEMINI_API_KEY", "MEDIA_GEMINI_API_KEY"}, IsSecret: true, Placeholder: "Optional — falls back to deterministic audit"},
	{Key: "gemini_model", Label: "Gemini Model", Group: "Gemini AI (Audit & Assistant)", EnvVars: []string{"GEMINI_MODEL", "MEDIA_GEMINI_MODEL"}, Default: "gemini-2.5-flash", IsSecret: false, Placeholder: "gemini-2.5-flash"},

	{Key: "media_root", Label: "Media Library Root Path", Group: "Media, Downloads & QSV Paths", EnvVars: []string{"MEDIA_ROOT"}, Default: "/media", IsSecret: false, Placeholder: "/media"},
	{Key: "media_subfolders", Label: "Scan Subfolders (comma-separated)", Group: "Media, Downloads & QSV Paths", EnvVars: []string{"MEDIA_SUBFOLDERS"}, Default: "", IsSecret: false, Placeholder: "Movies,TV (blank scans all of MEDIA_ROOT)"},
	{Key: "downloads_root", Label: "Native Usenet Downloads Root", Group: "Media, Downloads & QSV Paths", EnvVars: []string{"DOWNLOADS_ROOT", "MEDIA_DOWNLOADS_ROOT"}, Default: "/downloads", IsSecret: false, Placeholder: "/downloads"},
	{Key: "transcode_temp_dir", Label: "Transcode Temp Directory", Group: "Media, Downloads & QSV Paths", EnvVars: []string{"TRANSCODE_TEMP_DIR"}, Default: "/temp", IsSecret: false, Placeholder: "/temp"},
	{Key: "transcode_concurrency", Label: "QSV Worker Concurrency", Group: "Media, Downloads & QSV Paths", EnvVars: []string{"TRANSCODE_CONCURRENCY"}, Default: "1", IsSecret: false, Placeholder: "1"},
	{Key: "transcode_keep_backup", Label: "Keep Original .bak Before Swap", Group: "Media, Downloads & QSV Paths", EnvVars: []string{"TRANSCODE_KEEP_BACKUP"}, Default: "false", IsSecret: false, Placeholder: "false"},
	{Key: "usenet_speed_limit_kbps", Label: "Usenet Speed Cap (KB/s, 0=Unlimited)", Group: "Media, Downloads & QSV Paths", EnvVars: []string{"MEDIA_USENET_SPEED_LIMIT_KBPS"}, Default: "0", IsSecret: false, Placeholder: "0"},
}

// SettingsResolver resolves native Media config from env vars and encrypted DB overrides.
type SettingsResolver struct {
	store Store
	box   *SecretBox
}

// NewSettingsResolver builds a resolver backed by store + SecretBox.
func NewSettingsResolver(store Store, box *SecretBox) *SettingsResolver {
	return &SettingsResolver{store: store, box: box}
}

func specByKey(key string) (settingSpec, bool) {
	for _, s := range integrationSettingSpecs {
		if s.Key == key {
			return s, true
		}
	}
	return settingSpec{}, false
}

func firstEnv(vars []string) string {
	for _, k := range vars {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

func maskSecret(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if len(v) <= 6 {
		return "••••••"
	}
	return v[:3] + "••••••" + v[len(v)-3:]
}

// Resolve computes the active IntegrationConfig combining env defaults with encrypted DB overrides.
func (r *SettingsResolver) Resolve(ctx context.Context) IntegrationConfig {
	dbVals := make(map[string]string)
	if r != nil && r.store != nil {
		if recs, err := r.store.ListSettings(ctx); err == nil {
			for _, rec := range recs {
				val := rec.ValueEnc
				if strings.HasPrefix(val, encPrefix) && r.box != nil {
					if dec, err := r.box.Decrypt(val); err == nil {
						val = dec
					} else {
						val = ""
					}
				}
				if strings.TrimSpace(val) != "" {
					dbVals[rec.Key] = strings.TrimSpace(val)
				}
			}
		}
	}

	get := func(key string) string {
		if v, ok := dbVals[key]; ok && v != "" {
			return v
		}
		spec, ok := specByKey(key)
		if !ok {
			return ""
		}
		if v := firstEnv(spec.EnvVars); v != "" {
			return v
		}
		return spec.Default
	}

	subfolders := []string{}
	for _, part := range strings.Split(get("media_subfolders"), ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			subfolders = append(subfolders, p)
		}
	}

	concurrency, err := strconv.Atoi(get("transcode_concurrency"))
	if err != nil || concurrency < 1 {
		concurrency = 1
	}
	if concurrency > 8 {
		concurrency = 8
	}

	keepBackup := strings.EqualFold(get("transcode_keep_backup"), "true") || get("transcode_keep_backup") == "1"
	speedLimitKBPS, _ := strconv.ParseInt(get("usenet_speed_limit_kbps"), 10, 64)
	if speedLimitKBPS < 0 {
		speedLimitKBPS = 0
	}

	return IntegrationConfig{
		TMDBAPIKey:           get("tmdb_api_key"),
		TMDBRegion:           strings.ToUpper(get("tmdb_region")),
		GeminiAPIKey:         get("gemini_api_key"),
		GeminiModel:          get("gemini_model"),
		MediaRoot:            get("media_root"),
		MediaSubfolders:      subfolders,
		DownloadsRoot:        get("downloads_root"),
		TranscodeTempDir:     get("transcode_temp_dir"),
		TranscodeConcurrency: concurrency,
		TranscodeKeepBackup:  keepBackup,
		NewznabIndexersJSON:  strings.TrimSpace(os.Getenv("MEDIA_NEWZNAB_INDEXERS_JSON")),
		UsenetSpeedLimitKBPS: speedLimitKBPS,
		UsenetServersJSON:    strings.TrimSpace(os.Getenv("MEDIA_USENET_SERVERS_JSON")),
	}
}

// MaskedViews returns safe display metadata for every native setting (never leaking raw secrets).
func (r *SettingsResolver) MaskedViews(ctx context.Context) []SettingView {
	dbMap := make(map[string]string)
	if r != nil && r.store != nil {
		if recs, err := r.store.ListSettings(ctx); err == nil {
			for _, rec := range recs {
				val := rec.ValueEnc
				if strings.HasPrefix(val, encPrefix) && r.box != nil {
					if dec, err := r.box.Decrypt(val); err == nil {
						val = dec
					} else {
						val = ""
					}
				}
				if strings.TrimSpace(val) != "" {
					dbMap[rec.Key] = strings.TrimSpace(val)
				}
			}
		}
	}

	out := make([]SettingView, 0, len(integrationSettingSpecs))
	for _, spec := range integrationSettingSpecs {
		source := "unset"
		raw := ""
		if v, ok := dbMap[spec.Key]; ok && v != "" {
			source = "db"
			raw = v
		} else if v := firstEnv(spec.EnvVars); v != "" {
			source = "env"
			raw = v
		} else if spec.Default != "" {
			source = "default"
			raw = spec.Default
		}

		displayVal := raw
		if spec.IsSecret {
			displayVal = maskSecret(raw)
		}
		envName := ""
		if len(spec.EnvVars) > 0 {
			envName = spec.EnvVars[0]
		}
		out = append(out, SettingView{
			Key:         spec.Key,
			Label:       spec.Label,
			Group:       spec.Group,
			IsSecret:    spec.IsSecret,
			Configured:  raw != "",
			Source:      source,
			Value:       displayVal,
			EnvVar:      envName,
			Placeholder: spec.Placeholder,
		})
	}
	return out
}

// SaveOverrides encrypts and stores admin setting overrides. Empty string for a secret leaves it unchanged;
// pass clearKeys to remove a DB override and fall back to env vars.
func (r *SettingsResolver) SaveOverrides(ctx context.Context, updates map[string]string, clearKeys []string, userID string) error {
	for _, key := range clearKeys {
		if _, ok := specByKey(key); !ok {
			continue
		}
		if err := r.store.DeleteSetting(ctx, key); err != nil {
			return err
		}
	}
	for key, val := range updates {
		spec, ok := specByKey(key)
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(val)
		if spec.IsSecret && trimmed == "" {
			continue
		}
		if !spec.IsSecret && trimmed == "" {
			if err := r.store.DeleteSetting(ctx, key); err != nil {
				return err
			}
			continue
		}
		stored := trimmed
		if spec.IsSecret && r.box != nil {
			enc, err := r.box.Encrypt(trimmed)
			if err != nil {
				return fmt.Errorf("encrypt %s: %w", key, err)
			}
			stored = enc
		}
		if err := r.store.UpsertSetting(ctx, SettingRecord{
			Key:       key,
			ValueEnc:  stored,
			IsSecret:  spec.IsSecret,
			UpdatedBy: userID,
			UpdatedAt: time.Now().UTC(),
		}); err != nil {
			return err
		}
	}
	return nil
}

// IntegrationTestResult reports a live connectivity test for one native integration/subsystem.
type IntegrationTestResult struct {
	Service    string `json:"service"`
	Configured bool   `json:"configured"`
	OK         bool   `json:"ok"`
	Message    string `json:"message"`
}

// TestIntegrations checks connectivity for TMDB, Gemini AI, and local media/downloads/temp paths.
func (r *SettingsResolver) TestIntegrations(ctx context.Context, httpClient *http.Client) []IntegrationTestResult {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 8 * time.Second}
	}
	cfg := r.Resolve(ctx)
	results := make([]IntegrationTestResult, 0, 5)

	// 1. TMDB (supports both v4 JWT Bearer token and v3 api_key)
	if cfg.TMDBAPIKey == "" {
		results = append(results, IntegrationTestResult{Service: "tmdb", Configured: false, OK: false, Message: "TMDB API key not set"})
	} else {
		endpoint := tmdbDefaultBaseURL + "/configuration"
		if !isTMDBBearerToken(cfg.TMDBAPIKey) {
			endpoint += "?api_key=" + cfg.TMDBAPIKey
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		req.Header.Set("Accept", "application/json")
		if isTMDBBearerToken(cfg.TMDBAPIKey) {
			req.Header.Set("Authorization", "Bearer "+cfg.TMDBAPIKey)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			results = append(results, IntegrationTestResult{Service: "tmdb", Configured: true, OK: false, Message: err.Error()})
		} else {
			_ = resp.Body.Close()
			ok := resp.StatusCode >= 200 && resp.StatusCode < 300
			msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
			if ok {
				if isTMDBBearerToken(cfg.TMDBAPIKey) {
					msg = "Connected to TMDB API (v4 Bearer auth)"
				} else {
					msg = "Connected to TMDB API (v3 key auth)"
				}
			}
			results = append(results, IntegrationTestResult{Service: "tmdb", Configured: true, OK: ok, Message: msg})
		}
	}

	// 2. AI Provider (agy bridge primary + Gemini fallback)
	if !ai.IsConfigured(cfg.GeminiAPIKey) {
		results = append(results, IntegrationTestResult{Service: "gemini", Configured: false, OK: false, Message: "Optional — deterministic audit active"})
	} else {
		model := cfg.GeminiModel
		if model == "" {
			model = "gemini-2.5-flash"
		}
		pingPayload, _ := json.Marshal(map[string]any{
			"contents": []map[string]any{
				{"parts": []map[string]string{{"text": "Reply with OK."}}},
			},
			"generationConfig": map[string]any{
				"maxOutputTokens": 8,
				"temperature":     0,
			},
		})
		raw, err := ai.DoGeminiGenerateContent(ctx, ai.GeminiCallOptions{
			AppSlug:      "media",
			UserID:       "",
			ThreadID:     "",
			GeminiAPIKey: strings.TrimSpace(cfg.GeminiAPIKey),
			HTTPClient:   httpClient,
		}, model, pingPayload)
		if err != nil {
			results = append(results, IntegrationTestResult{Service: "gemini", Configured: true, OK: false, Message: err.Error()})
		} else {
			ok := raw != nil && raw.StatusCode >= 200 && raw.StatusCode < 300
			provider := "gemini"
			code := 0
			if raw != nil {
				code = raw.StatusCode
				if raw.Provider != "" {
					provider = raw.Provider
				}
			}
			msg := fmt.Sprintf("HTTP %d", code)
			if ok {
				msg = fmt.Sprintf("Connected to AI via %s (%s)", provider, model)
			}
			results = append(results, IntegrationTestResult{Service: "gemini", Configured: true, OK: ok, Message: msg})
		}
	}

	// 3. Storage Paths (/media, /downloads, /temp)
	missingPaths := make([]string, 0)
	for _, p := range []string{cfg.MediaRoot, cfg.DownloadsRoot, cfg.TranscodeTempDir} {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			missingPaths = append(missingPaths, p)
		}
	}
	if len(missingPaths) == 0 {
		results = append(results, IntegrationTestResult{
			Service:    "storage",
			Configured: true,
			OK:         true,
			Message:    fmt.Sprintf("Mounted: %s, %s, %s", cfg.MediaRoot, cfg.DownloadsRoot, cfg.TranscodeTempDir),
		})
	} else {
		results = append(results, IntegrationTestResult{
			Service:    "storage",
			Configured: true,
			OK:         false,
			Message:    "Missing or unreadable: " + strings.Join(missingPaths, ", "),
		})
	}

	return results
}
