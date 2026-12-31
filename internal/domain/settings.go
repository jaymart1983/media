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
	{Key: "tmdb_api_key", Label: "TMDB API Key or v4 Bearer Token", Group: "Streaming Explorer (TMDB)", EnvVars: []string{"TMDB_API_KEY", "MEDIA_TMDB_API_KEY"}, IsSecret: true, Placeholder: "TMDB v3 API key or v4 JWT Read Access Token"},
	{Key: "tmdb_region", Label: "Watch Provider Region", Group: "Streaming Explorer (TMDB)", EnvVars: []string{"TMDB_REGION"}, Default: "US", IsSecret: false, Placeholder: "US"},

	{Key: "plex_url", Label: "Plex Base URL", Group: "Library (Plex)", EnvVars: []string{"PLEX_URL", "MEDIA_PLEX_URL"}, IsSecret: false, Placeholder: "http://host.docker.internal:32400"},
	{Key: "plex_token", Label: "Plex X-Plex-Token", Group: "Library (Plex)", EnvVars: []string{"PLEX_TOKEN", "MEDIA_PLEX_TOKEN"}, IsSecret: true, Placeholder: "Plex token"},
	{Key: "plex_web_url", Label: "Plex Web UI URL (optional deep links)", Group: "Library (Plex)", EnvVars: []string{"PLEX_WEB_URL"}, IsSecret: false, Placeholder: "https://app.plex.tv"},

	{Key: "radarr_url", Label: "Radarr Base URL", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"RADARR_URL", "MEDIA_RADARR_URL"}, IsSecret: false, Placeholder: "http://host.docker.internal:7878"},
	{Key: "radarr_api_key", Label: "Radarr API Key", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"RADARR_API_KEY", "MEDIA_RADARR_API_KEY"}, IsSecret: true, Placeholder: "Radarr API key"},
	{Key: "radarr_web_url", Label: "Radarr Web UI URL (optional deep links)", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"RADARR_WEB_URL"}, IsSecret: false, Placeholder: "http://localhost:7878"},

	{Key: "sonarr_url", Label: "Sonarr Base URL", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"SONARR_URL", "MEDIA_SONARR_URL"}, IsSecret: false, Placeholder: "http://host.docker.internal:8989"},
	{Key: "sonarr_api_key", Label: "Sonarr API Key", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"SONARR_API_KEY", "MEDIA_SONARR_API_KEY"}, IsSecret: true, Placeholder: "Sonarr API key"},
	{Key: "sonarr_web_url", Label: "Sonarr Web UI URL (optional deep links)", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"SONARR_WEB_URL"}, IsSecret: false, Placeholder: "http://localhost:8989"},

	{Key: "nzbget_url", Label: "NZBGet Base URL", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"NZBGET_URL", "MEDIA_NZBGET_URL"}, IsSecret: false, Placeholder: "http://host.docker.internal:6789"},
	{Key: "nzbget_username", Label: "NZBGet Username", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"NZBGET_USERNAME", "MEDIA_NZBGET_USERNAME"}, IsSecret: false, Placeholder: "nzbget"},
	{Key: "nzbget_password", Label: "NZBGet Password", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"NZBGET_PASSWORD", "MEDIA_NZBGET_PASSWORD"}, IsSecret: true, Placeholder: "NZBGet password"},
	{Key: "download_engine", Label: "Download Engine Mode", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"MEDIA_DOWNLOAD_ENGINE"}, Default: "", IsSecret: false, Placeholder: "native_usenet | nzbget | arr"},
	{Key: "usenet_speed_limit_kbps", Label: "Usenet Speed Limit (KB/s, 0=Unlimited)", Group: "Acquisition (Radarr / Sonarr / NZBGet)", EnvVars: []string{"MEDIA_USENET_SPEED_LIMIT_KBPS"}, Default: "0", IsSecret: false, Placeholder: "0"},

	{Key: "gemini_api_key", Label: "Gemini API Key", Group: "AI Media Audit (Gemini)", EnvVars: []string{"GEMINI_API_KEY", "MEDIA_GEMINI_API_KEY"}, IsSecret: true, Placeholder: "Optional — falls back to deterministic audit"},
	{Key: "gemini_model", Label: "Gemini Model", Group: "AI Media Audit (Gemini)", EnvVars: []string{"GEMINI_MODEL", "MEDIA_GEMINI_MODEL"}, Default: "gemini-2.5-flash", IsSecret: false, Placeholder: "gemini-2.5-flash"},

	{Key: "media_root", Label: "Media Root Path", Group: "Transcoder Paths & Workers", EnvVars: []string{"MEDIA_ROOT"}, Default: "/media", IsSecret: false, Placeholder: "/media"},
	{Key: "media_subfolders", Label: "Scan Subfolders (comma-separated)", Group: "Transcoder Paths & Workers", EnvVars: []string{"MEDIA_SUBFOLDERS"}, Default: "", IsSecret: false, Placeholder: "Movies,TV (blank scans all of MEDIA_ROOT)"},
	{Key: "downloads_root", Label: "NZBGet Downloads Root", Group: "Transcoder Paths & Workers", EnvVars: []string{"DOWNLOADS_ROOT", "MEDIA_DOWNLOADS_ROOT"}, Default: "/downloads", IsSecret: false, Placeholder: "/downloads"},
	{Key: "transcode_temp_dir", Label: "Transcode Temp Directory", Group: "Transcoder Paths & Workers", EnvVars: []string{"TRANSCODE_TEMP_DIR"}, Default: "/temp", IsSecret: false, Placeholder: "/temp"},
	{Key: "transcode_concurrency", Label: "Worker Concurrency", Group: "Transcoder Paths & Workers", EnvVars: []string{"TRANSCODE_CONCURRENCY"}, Default: "1", IsSecret: false, Placeholder: "1"},
	{Key: "transcode_keep_backup", Label: "Keep Original .bak Before Swap", Group: "Transcoder Paths & Workers", EnvVars: []string{"TRANSCODE_KEEP_BACKUP"}, Default: "false", IsSecret: false, Placeholder: "false"},
}

// SettingsResolver resolves integration config from env vars and encrypted DB overrides.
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
		PlexURL:              strings.TrimRight(get("plex_url"), "/"),
		PlexToken:            get("plex_token"),
		PlexWebURL:           strings.TrimRight(get("plex_web_url"), "/"),
		SonarrURL:            strings.TrimRight(get("sonarr_url"), "/"),
		SonarrAPIKey:         get("sonarr_api_key"),
		SonarrWebURL:         strings.TrimRight(get("sonarr_web_url"), "/"),
		RadarrURL:            strings.TrimRight(get("radarr_url"), "/"),
		RadarrAPIKey:         get("radarr_api_key"),
		RadarrWebURL:         strings.TrimRight(get("radarr_web_url"), "/"),
		NZBGetURL:            strings.TrimRight(get("nzbget_url"), "/"),
		NZBGetUsername:       get("nzbget_username"),
		NZBGetPassword:       get("nzbget_password"),
		GeminiAPIKey:         get("gemini_api_key"),
		GeminiModel:          get("gemini_model"),
		MediaRoot:            get("media_root"),
		MediaSubfolders:      subfolders,
		DownloadsRoot:        get("downloads_root"),
		TranscodeTempDir:     get("transcode_temp_dir"),
		TranscodeConcurrency: concurrency,
		TranscodeKeepBackup:  keepBackup,
		NewznabIndexersJSON:  strings.TrimSpace(os.Getenv("MEDIA_NEWZNAB_INDEXERS_JSON")),
		DownloadEngine:       strings.ToLower(strings.TrimSpace(get("download_engine"))),
		UsenetSpeedLimitKBPS: speedLimitKBPS,
		UsenetServersJSON:    strings.TrimSpace(os.Getenv("MEDIA_USENET_SERVERS_JSON")),
	}
}

// MaskedViews returns safe display metadata for every integration setting (never leaking raw secrets).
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

// IntegrationTestResult reports a live connectivity test for one integration.
type IntegrationTestResult struct {
	Service    string `json:"service"`
	Configured bool   `json:"configured"`
	OK         bool   `json:"ok"`
	Message    string `json:"message"`
}

// TestIntegrations checks connectivity for configured external services.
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

	// 2. Plex
	if cfg.PlexURL == "" || cfg.PlexToken == "" {
		results = append(results, IntegrationTestResult{Service: "plex", Configured: false, OK: false, Message: "Plex URL or token not set"})
	} else {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, cfg.PlexURL+"/identity", nil)
		req.Header.Set("X-Plex-Token", cfg.PlexToken)
		req.Header.Set("Accept", "application/json")
		resp, err := httpClient.Do(req)
		if err != nil {
			results = append(results, IntegrationTestResult{Service: "plex", Configured: true, OK: false, Message: err.Error()})
		} else {
			_ = resp.Body.Close()
			ok := resp.StatusCode >= 200 && resp.StatusCode < 300
			msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
			if ok {
				msg = "Connected to Plex Media Server"
			}
			results = append(results, IntegrationTestResult{Service: "plex", Configured: true, OK: ok, Message: msg})
		}
	}

	// 3. Radarr
	results = append(results, testArrService(ctx, httpClient, "radarr", cfg.RadarrURL, cfg.RadarrAPIKey))
	// 4. Sonarr
	results = append(results, testArrService(ctx, httpClient, "sonarr", cfg.SonarrURL, cfg.SonarrAPIKey))

	// 5. NZBGet
	if cfg.NZBGetURL == "" {
		results = append(results, IntegrationTestResult{Service: "nzbget", Configured: false, OK: false, Message: "NZBGet URL not set"})
	} else {
		payload := strings.NewReader(`{"method":"version","params":[],"id":1}`)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, cfg.NZBGetURL+"/jsonrpc", payload)
		req.Header.Set("Content-Type", "application/json")
		if cfg.NZBGetUsername != "" || cfg.NZBGetPassword != "" {
			req.SetBasicAuth(cfg.NZBGetUsername, cfg.NZBGetPassword)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			results = append(results, IntegrationTestResult{Service: "nzbget", Configured: true, OK: false, Message: err.Error()})
		} else {
			var parsed struct {
				Result string `json:"result"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&parsed)
			_ = resp.Body.Close()
			ok := resp.StatusCode >= 200 && resp.StatusCode < 300 && parsed.Result != ""
			msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
			if ok {
				msg = "Connected to NZBGet v" + parsed.Result
			}
			results = append(results, IntegrationTestResult{Service: "nzbget", Configured: true, OK: ok, Message: msg})
		}
	}

	return results
}

func testArrService(ctx context.Context, httpClient *http.Client, name, baseURL, apiKey string) IntegrationTestResult {
	if baseURL == "" || apiKey == "" {
		return IntegrationTestResult{Service: name, Configured: false, OK: false, Message: strings.ToUpper(name[:1]) + name[1:] + " URL or API key not set"}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v3/system/status", nil)
	req.Header.Set("X-Api-Key", apiKey)
	resp, err := httpClient.Do(req)
	if err != nil {
		return IntegrationTestResult{Service: name, Configured: true, OK: false, Message: err.Error()}
	}
	var parsed struct {
		Version string `json:"version"`
		AppName string `json:"appName"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&parsed)
	_ = resp.Body.Close()
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
	if ok {
		msg = fmt.Sprintf("Connected to %s %s", parsed.AppName, parsed.Version)
	}
	return IntegrationTestResult{Service: name, Configured: true, OK: ok, Message: strings.TrimSpace(msg)}
}
