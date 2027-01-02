package domain

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultTVAppRepo          = "jaymart1983/media"
	defaultTVAppTag           = "tv-latest"
	defaultTVAppAssetName     = "media-tv-latest.apk"
	defaultTVAppVersionNum    = 1
	defaultTVAppVersionStr    = "1.0.0"
	appDownloadCodeTTL        = 10 * time.Minute
	appSignedTokenTTL         = 5 * time.Minute
	appMaxFailedAttemptsPerIP = 5
	appRateLimitWindow        = 10 * time.Minute
)

// TVAppVersion describes the latest sideloadable Google TV / Chromecast Hybrid APK build.
type TVAppVersion struct {
	VersionCode int    `json:"version_code"`
	VersionName string `json:"version_name"`
	APKURL      string `json:"apk_url"`
	Notes       string `json:"notes"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

type tvAppReleaseCache struct {
	mu          sync.Mutex
	fetchedAt   time.Time
	cached      *TVAppVersion
	downloadURL string
}

type appRedeemRateLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

func newAppRedeemRateLimiter() *appRedeemRateLimiter {
	return &appRedeemRateLimiter{
		failures: make(map[string][]time.Time),
	}
}

func (rl *appRedeemRateLimiter) isBlocked(ip string, now time.Time) (bool, int) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	cutoff := now.Add(-appRateLimitWindow)
	prev := rl.failures[ip]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) == 0 {
		delete(rl.failures, ip)
		return false, 0
	}
	rl.failures[ip] = kept
	if len(kept) >= appMaxFailedAttemptsPerIP {
		retryAfter := int(time.Until(kept[0].Add(appRateLimitWindow)).Seconds())
		if retryAfter < 1 {
			retryAfter = 1
		}
		return true, retryAfter
	}
	return false, 0
}

func (rl *appRedeemRateLimiter) recordFailure(ip string, now time.Time) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	cutoff := now.Add(-appRateLimitWindow)
	prev := rl.failures[ip]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	rl.failures[ip] = kept
}

func (rl *appRedeemRateLimiter) clearIP(ip string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.failures, ip)
}

var globalTVAppCache tvAppReleaseCache

func generate4DigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%04d", n.Int64()), nil
}

func hashAppDownloadCode(code string) string {
	sum := sha256.Sum256([]byte("media-tv-app-dl-code-v1:" + strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

func clientIPFromReq(r *http.Request) string {
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		return cf
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		if p := strings.TrimSpace(parts[0]); p != "" {
			return p
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	if strings.TrimSpace(r.RemoteAddr) != "" {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return "unknown"
}

func (s *Service) signingKeyBytes() []byte {
	if s.cfg != nil && len(s.cfg.SessionKey) > 0 {
		sum := sha256.Sum256(append([]byte("media-apk-dl-v1:"), s.cfg.SessionKey...))
		return sum[:]
	}
	if k := strings.TrimSpace(os.Getenv("MEDIA_TOKEN_ENCRYPTION_KEY")); k != "" {
		sum := sha256.Sum256([]byte("media-apk-dl-v1:" + k))
		return sum[:]
	}
	sum := sha256.Sum256([]byte("media-ephemeral-apk-signing-key"))
	return sum[:]
}

func (s *Service) mintSignedAPKDownloadToken(codeID string, ttl time.Duration) string {
	exp := time.Now().UTC().Add(ttl).Unix()
	payload := fmt.Sprintf("%s.%d", codeID, exp)
	if s.resolver != nil && s.resolver.box != nil {
		if enc, err := s.resolver.box.Encrypt("apk-dl-v1:" + payload); err == nil {
			return base64.RawURLEncoding.EncodeToString([]byte(enc))
		}
	}
	mac := hmac.New(sha256.New, s.signingKeyBytes())
	_, _ = mac.Write([]byte("apk-dl-v1:" + payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig
}

type tvProvisionClaim struct {
	CodeID      string
	Code        string
	CodeHash    string
	ClaimSecret string
	UserID      string
	DeviceName  string
	ServerURL   string
	ExpiresAt   time.Time
	Used        bool
}

type tvProvisionStore struct {
	mu       sync.Mutex
	byCodeID map[string]*tvProvisionClaim
	byHash   map[string]*tvProvisionClaim
	bySecret map[string]*tvProvisionClaim
}

func newTVProvisionStore() *tvProvisionStore {
	return &tvProvisionStore{
		byCodeID: make(map[string]*tvProvisionClaim),
		byHash:   make(map[string]*tvProvisionClaim),
		bySecret: make(map[string]*tvProvisionClaim),
	}
}

func (p *tvProvisionStore) put(c *tvProvisionClaim) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now().UTC()
	for id, old := range p.byCodeID {
		if now.After(old.ExpiresAt) || old.Used {
			delete(p.byCodeID, id)
			delete(p.byHash, old.CodeHash)
			delete(p.bySecret, old.ClaimSecret)
		}
	}
	cp := *c
	p.byCodeID[cp.CodeID] = &cp
	if cp.CodeHash != "" {
		p.byHash[cp.CodeHash] = &cp
	}
	if cp.ClaimSecret != "" {
		p.bySecret[cp.ClaimSecret] = &cp
	}
}

func (p *tvProvisionStore) getByCodeID(codeID string) (*tvProvisionClaim, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.byCodeID[codeID]
	if !ok || c.Used || time.Now().UTC().After(c.ExpiresAt) {
		return nil, false
	}
	cp := *c
	return &cp, true
}

func (p *tvProvisionStore) revokeByCodeID(codeID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c, ok := p.byCodeID[codeID]; ok {
		c.Used = true
		delete(p.byCodeID, codeID)
		delete(p.byHash, c.CodeHash)
		delete(p.bySecret, c.ClaimSecret)
	}
}

func (p *tvProvisionStore) consume(code, claimSecret string) (*tvProvisionClaim, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now().UTC()
	var c *tvProvisionClaim
	if strings.TrimSpace(claimSecret) != "" {
		if hit, ok := p.bySecret[strings.TrimSpace(claimSecret)]; ok {
			if strings.TrimSpace(code) == "" || subtle.ConstantTimeCompare([]byte(hit.Code), []byte(strings.TrimSpace(code))) == 1 {
				c = hit
			}
		}
	} else if strings.TrimSpace(code) != "" {
		if hit, ok := p.byHash[hashAppDownloadCode(code)]; ok {
			c = hit
		}
	}
	if c == nil || c.Used || now.After(c.ExpiresAt) {
		return nil, false
	}
	c.Used = true
	cp := *c
	delete(p.byCodeID, c.CodeID)
	delete(p.byHash, c.CodeHash)
	delete(p.bySecret, c.ClaimSecret)
	return &cp, true
}

func (s *Service) publicBaseURL(r *http.Request) string {
	for _, envKey := range []string{"MEDIA_PUBLIC_URL", "PUBLIC_BASE_URL"} {
		if v := strings.TrimRight(strings.TrimSpace(os.Getenv(envKey)), "/"); v != "" {
			return v
		}
	}
	if r == nil {
		return ""
	}
	host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = strings.TrimSpace(r.Host)
	}
	if host == "" {
		return ""
	}
	proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))
	if proto == "" {
		if r.TLS != nil || (!strings.HasPrefix(host, "localhost") && !strings.HasPrefix(host, "127.0.0.1")) {
			proto = "https"
		} else {
			proto = "http"
		}
	}
	return proto + "://" + host
}

func (s *Service) parseSignedAPKDownloadToken(token string) (string, bool) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return "", false
	}
	// 1. Try AEAD SecretBox token if present
	if !strings.Contains(tok, ".") && s.resolver != nil && s.resolver.box != nil {
		rawEnc, err := base64.RawURLEncoding.DecodeString(tok)
		if err != nil {
			return "", false
		}
		plain, err := s.resolver.box.Decrypt(string(rawEnc))
		if err != nil || !strings.HasPrefix(plain, "apk-dl-v1:") {
			return "", false
		}
		fields := strings.Split(strings.TrimPrefix(plain, "apk-dl-v1:"), ".")
		if len(fields) != 2 {
			return "", false
		}
		expUnix, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || time.Now().UTC().Unix() > expUnix {
			return "", false
		}
		return fields[0], true
	}

	// 2. Fallback HMAC-SHA256 signed token
	parts := strings.Split(tok, ".")
	if len(parts) != 2 {
		return "", false
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, s.signingKeyBytes())
	_, _ = mac.Write([]byte("apk-dl-v1:" + string(rawPayload)))
	wantSig := mac.Sum(nil)
	if subtle.ConstantTimeCompare(gotSig, wantSig) != 1 {
		return "", false
	}
	fields := strings.Split(string(rawPayload), ".")
	if len(fields) != 2 {
		return "", false
	}
	expUnix, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || time.Now().UTC().Unix() > expUnix {
		return "", false
	}
	return fields[0], true
}

func (s *Service) verifySignedAPKDownloadToken(token string) bool {
	_, ok := s.parseSignedAPKDownloadToken(token)
	return ok
}

func (s *Service) registerTVAppRoutes(
	mux *http.ServeMux,
	reqAuth func(http.HandlerFunc) http.Handler,
	reqAdmin func(http.HandlerFunc) http.Handler,
) {
	// Authenticated 4-digit APK download code management (/link page)
	mux.Handle("POST /api/app/codes", reqAuth(s.handleCreateAppDownloadCode))
	mux.Handle("GET /api/app/codes", reqAuth(s.handleListAppDownloadCodes))
	mux.Handle("DELETE /api/app/codes/{id}", reqAuth(s.handleRevokeAppDownloadCode))

	// Unauthenticated brute-force-protected code redemption & HMAC-signed APK stream (/app page)
	// NEVER exposes unauthenticated public APK downloads!
	mux.HandleFunc("POST /api/app/redeem", s.handleRedeemAppDownloadCode)
	mux.HandleFunc("GET /app/download", s.handleSignedAPKDownload)

	// Authenticated TV App Self-Updater (requires paired Bearer TV device token or user session)
	mux.Handle("GET /api/tv/app/version.json", s.requireMediaOrTVAuth(s.handleTVAppVersion))
	mux.Handle("GET /api/tv-app/latest", s.requireMediaOrTVAuth(s.handleTVAppVersion))
	mux.Handle("GET /api/tv/app/latest.apk", s.requireMediaOrTVAuth(s.handleTVAppLatestAPK))

	// Persistent TV Remote Button Mappings (synced between Postgres & Android TV SharedPreferences)
	mux.Handle("GET /api/tv/remote-buttons", s.requireMediaOrTVAuth(s.handleGetTVRemoteButtons))
	mux.Handle("PUT /api/tv/remote-buttons", s.requireMediaOrTVAuth(s.handlePutTVRemoteButtons))

	// Admin 1-Click LAN ADB Push to Chromecasts (strictly RFC1918 LAN IPs only)
	mux.Handle("GET /api/admin/adb/status", reqAdmin(s.handleADBStatus))
	mux.Handle("POST /api/admin/adb/push", reqAdmin(s.handleADBPush))
	mux.Handle("GET /api/admin/adb/jobs/{id}", reqAdmin(s.handleGetADBJob))
}

func (s *Service) resolveTVAppVersion(ctx context.Context) (TVAppVersion, string) {
	repo := strings.TrimSpace(os.Getenv("MEDIA_TV_APP_REPO"))
	if repo == "" {
		repo = defaultTVAppRepo
	}
	upstreamURL := "https://github.com/" + repo + "/releases/download/" + defaultTVAppTag + "/" + defaultTVAppAssetName

	ver := TVAppVersion{
		VersionCode: defaultTVAppVersionNum,
		VersionName: defaultTVAppVersionStr,
		APKURL:      "/api/tv/app/latest.apk",
		Notes:       "Google TV Hybrid APK: 10-foot /tv Cinema UI + Native Media3/ExoPlayer (4K HDR, HEVC, EAC3 5.1, WebVTT subtitles) + Authenticated Self-Updater.",
	}

	if rawCode := strings.TrimSpace(os.Getenv("MEDIA_TV_APP_VERSION_CODE")); rawCode != "" {
		if n, err := strconv.Atoi(rawCode); err == nil && n > 0 {
			ver.VersionCode = n
		}
	}
	if vName := strings.TrimSpace(os.Getenv("MEDIA_TV_APP_VERSION_NAME")); vName != "" {
		ver.VersionName = vName
	}
	if customAPK := strings.TrimSpace(os.Getenv("MEDIA_TV_APP_APK_URL")); customAPK != "" {
		upstreamURL = customAPK
	}
	if notes := strings.TrimSpace(os.Getenv("MEDIA_TV_APP_NOTES")); notes != "" {
		ver.Notes = notes
	}

	if strings.TrimSpace(os.Getenv("MEDIA_TV_APP_VERSION_CODE")) == "" && strings.TrimSpace(os.Getenv("MEDIA_TV_APP_APK_URL")) == "" && strings.TrimSpace(os.Getenv("MEDIA_TV_APP_DISABLE_GH_LOOKUP")) != "1" {
		if gh, dlURL := fetchGitHubTVReleaseCached(ctx, repo); gh != nil {
			if gh.VersionCode > 0 {
				ver.VersionCode = gh.VersionCode
			}
			if gh.VersionName != "" {
				ver.VersionName = gh.VersionName
			}
			if dlURL != "" {
				upstreamURL = dlURL
			}
			if gh.Notes != "" {
				ver.Notes = gh.Notes
			}
			ver.UpdatedAt = gh.UpdatedAt
		}
	}

	return ver, upstreamURL
}

func fetchGitHubTVReleaseCached(ctx context.Context, repo string) (*TVAppVersion, string) {
	globalTVAppCache.mu.Lock()
	if globalTVAppCache.cached != nil && time.Since(globalTVAppCache.fetchedAt) < 15*time.Minute {
		cp := *globalTVAppCache.cached
		dl := globalTVAppCache.downloadURL
		globalTVAppCache.mu.Unlock()
		return &cp, dl
	}
	globalTVAppCache.mu.Unlock()

	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	apiURL := "https://api.github.com/repos/" + repo + "/releases/tags/" + defaultTVAppTag
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, ""
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "jaymart1983-media-tv-updater")

	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			_ = resp.Body.Close()
		}
		return nil, ""
	}
	defer resp.Body.Close()

	var payload struct {
		Name        string `json:"name"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
			UpdatedAt          string `json:"updated_at"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, ""
	}

	out := &TVAppVersion{
		UpdatedAt: payload.PublishedAt,
	}
	dlURL := ""
	for _, a := range payload.Assets {
		if strings.HasSuffix(strings.ToLower(a.Name), ".apk") && a.BrowserDownloadURL != "" {
			dlURL = a.BrowserDownloadURL
			if a.UpdatedAt != "" {
				out.UpdatedAt = a.UpdatedAt
			}
			break
		}
	}

	for _, line := range strings.Split(payload.Body, "\n") {
		trim := strings.TrimSpace(line)
		lower := strings.ToLower(trim)
		if strings.HasPrefix(lower, "version_code:") {
			if n, err := strconv.Atoi(strings.TrimSpace(trim[len("version_code:"):])); err == nil && n > 0 {
				out.VersionCode = n
			}
		} else if strings.HasPrefix(lower, "version_name:") {
			out.VersionName = strings.TrimSpace(trim[len("version_name:"):])
		}
	}
	if out.VersionName == "" && strings.TrimSpace(payload.Name) != "" {
		out.VersionName = strings.TrimSpace(payload.Name)
	}

	globalTVAppCache.mu.Lock()
	globalTVAppCache.cached = out
	globalTVAppCache.downloadURL = dlURL
	globalTVAppCache.fetchedAt = time.Now()
	globalTVAppCache.mu.Unlock()
	return out, dlURL
}

// ensureCachedAPK returns a local filesystem path to the signed media-tv-latest.apk,
// honoring MEDIA_TV_APP_APK_PATH if configured or caching from the GitHub release asset under /temp/tv-app.
func (s *Service) ensureCachedAPK(ctx context.Context) (string, error) {
	if explicit := strings.TrimSpace(os.Getenv("MEDIA_TV_APP_APK_PATH")); explicit != "" {
		if info, err := os.Stat(explicit); err == nil && info.Size() > 0 {
			return explicit, nil
		}
		return "", fmt.Errorf("configured MEDIA_TV_APP_APK_PATH not found: %s", explicit)
	}

	cfg := s.resolver.Resolve(ctx)
	tempBase := cfg.TranscodeTempDir
	if tempBase == "" {
		tempBase = os.TempDir()
	}
	cacheDir := filepath.Join(tempBase, "tv-app")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	cachePath := filepath.Join(cacheDir, defaultTVAppAssetName)
	if info, err := os.Stat(cachePath); err == nil && info.Size() > 0 && time.Since(info.ModTime()) < 15*time.Minute {
		return cachePath, nil
	}

	_, upstreamURL := s.resolveTVAppVersion(ctx)
	dlCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, upstreamURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "jaymart1983-media-tv-updater")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if info, statErr := os.Stat(cachePath); statErr == nil && info.Size() > 0 {
			return cachePath, nil
		}
		return "", fmt.Errorf("download latest APK: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if info, statErr := os.Stat(cachePath); statErr == nil && info.Size() > 0 {
			return cachePath, nil
		}
		return "", fmt.Errorf("upstream APK release returned HTTP %d", resp.StatusCode)
	}

	tmpPath := cachePath + ".part"
	f, err := os.Create(tmpPath)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return cachePath, nil
}

func (s *Service) serveAPKFile(w http.ResponseWriter, r *http.Request) {
	apkPath, err := s.ensureCachedAPK(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "TV APK is not yet published or reachable: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="media-tv-latest.apk"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, apkPath)
}

func (s *Service) handleCreateAppDownloadCode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DeviceName string `json:"device_name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	devName := strings.TrimSpace(in.DeviceName)
	if devName == "" {
		devName = "Living Room TV"
	}

	code, err := generate4DigitCode()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to generate code")
		return
	}
	claimSecret, err := generateRandomToken("clm_", 20)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to mint claim secret")
		return
	}

	uid := userIDFromReq(r)
	rec := &TVAppDownloadCode{
		UserID:    uid,
		CodeHash:  hashAppDownloadCode(code),
		Status:    "active",
		ExpiresAt: time.Now().UTC().Add(appDownloadCodeTTL),
	}
	if err := s.store.CreateTVAppDownloadCode(r.Context(), rec); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.provisionClaims != nil {
		s.provisionClaims.put(&tvProvisionClaim{
			CodeID:      rec.ID,
			Code:        code,
			CodeHash:    rec.CodeHash,
			ClaimSecret: claimSecret,
			UserID:      uid,
			DeviceName:  devName,
			ServerURL:   s.publicBaseURL(r),
			ExpiresAt:   time.Now().UTC().Add(30 * time.Minute),
		})
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":            rec.ID,
		"code":          code,
		"device_name":   devName,
		"expires_at":    rec.ExpiresAt,
		"download_page": "/app",
	})
}

func (s *Service) handleListAppDownloadCodes(w http.ResponseWriter, r *http.Request) {
	codes, err := s.store.ListTVAppDownloadCodes(r.Context(), userIDFromReq(r), 15)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"codes": codes})
}

func (s *Service) handleRevokeAppDownloadCode(w http.ResponseWriter, r *http.Request) {
	codeID := r.PathValue("id")
	if err := s.store.RevokeTVAppDownloadCode(r.Context(), codeID, userIDFromReq(r)); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "download code not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if s.provisionClaims != nil {
		s.provisionClaims.revokeByCodeID(codeID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleRedeemAppDownloadCode(w http.ResponseWriter, r *http.Request) {
	ip := clientIPFromReq(r)
	now := time.Now().UTC()
	if blocked, retrySec := s.appLimiter.isBlocked(ip, now); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(retrySec))
		writeJSONError(w, http.StatusTooManyRequests, "Too many failed attempts. Please wait 10 minutes and generate a new code on /link.")
		return
	}

	var in struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid code payload")
		return
	}
	digits := strings.TrimSpace(in.Code)
	if len(digits) != 4 {
		s.appLimiter.recordFailure(ip, now)
		_ = s.store.IncrementFailedTVAppDownloadCodes(r.Context(), appMaxFailedAttemptsPerIP)
		writeJSONError(w, http.StatusBadRequest, "Enter the 4-digit numeric code shown on /link.")
		return
	}
	for _, ch := range digits {
		if ch < '0' || ch > '9' {
			s.appLimiter.recordFailure(ip, now)
			_ = s.store.IncrementFailedTVAppDownloadCodes(r.Context(), appMaxFailedAttemptsPerIP)
			writeJSONError(w, http.StatusBadRequest, "Code must contain 4 numeric digits.")
			return
		}
	}

	rec, err := s.store.GetActiveTVAppDownloadCodeByHash(r.Context(), hashAppDownloadCode(digits))
	if err != nil || rec == nil {
		s.appLimiter.recordFailure(ip, now)
		_ = s.store.IncrementFailedTVAppDownloadCodes(r.Context(), appMaxFailedAttemptsPerIP)
		writeJSONError(w, http.StatusUnauthorized, "Invalid, expired, or already used code. Generate a fresh code on /link.")
		return
	}

	// Single-use consumption
	usedAt := now
	rec.Status = "used"
	rec.UsedAt = &usedAt
	if err := s.store.UpdateTVAppDownloadCode(r.Context(), rec); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.appLimiter.clearIP(ip)

	signedToken := s.mintSignedAPKDownloadToken(rec.ID, appSignedTokenTTL)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"download_url":   "/app/download?token=" + signedToken,
		"filename":       defaultTVAppAssetName,
		"expires_in_sec": int(appSignedTokenTTL.Seconds()),
	})
}

func (s *Service) handleSignedAPKDownload(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimSpace(r.URL.Query().Get("token"))
	codeID, ok := s.parseSignedAPKDownloadToken(tok)
	if !ok {
		writeJSONError(w, http.StatusForbidden, "Download link is invalid or expired. Generate a new 4-digit code on /link.")
		return
	}
	apkPath, err := s.ensureCachedAPK(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "TV APK is not yet published or reachable: "+err.Error())
		return
	}
	// If an active provisioning claim exists for this 4-digit code, stamp the server URL +
	// approved link code right into the APK Signing Block (preserving v2/v3 signature!) so
	// the TV app connects and links automatically on first launch.
	if s.provisionClaims != nil {
		if claim, found := s.provisionClaims.getByCodeID(codeID); found {
			serverURL := claim.ServerURL
			if serverURL == "" {
				serverURL = s.publicBaseURL(r)
			}
			if serverURL != "" {
				if stamped, stampErr := StampAPKFileProvisioning(apkPath, APKProvisionPayload{
					ServerURL:   serverURL,
					LinkCode:    claim.Code,
					ClaimSecret: claim.ClaimSecret,
					DeviceName:  claim.DeviceName,
				}); stampErr == nil {
					w.Header().Set("Content-Type", "application/vnd.android.package-archive")
					w.Header().Set("Content-Disposition", `attachment; filename="media-tv-latest.apk"`)
					w.Header().Set("Cache-Control", "no-store")
					w.Header().Set("Content-Length", strconv.Itoa(len(stamped)))
					_, _ = w.Write(stamped)
					return
				}
			}
		}
	}
	s.serveAPKFile(w, r)
}

const tvRemoteButtonsSettingKey = "tv_remote_button_mappings"

// RemoteButtonMapping represents a persistent Android TV remote button -> action/app binding.
type RemoteButtonMapping struct {
	KeyCode    int    `json:"key_code"`
	ScanCode   int    `json:"scan_code,omitempty"`
	KeyName    string `json:"key_name,omitempty"`
	Label      string `json:"label"`
	Action     string `json:"action"`
	AppPackage string `json:"app_package,omitempty"`
	AppLabel   string `json:"app_label,omitempty"`
}

func (s *Service) handleTVAppVersion(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("force") == "1" || r.URL.Query().Get("refresh") == "1" {
		globalTVAppCache.mu.Lock()
		globalTVAppCache.cached = nil
		globalTVAppCache.fetchedAt = time.Time{}
		globalTVAppCache.mu.Unlock()
	}
	ver, _ := s.resolveTVAppVersion(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, ver)
}

func (s *Service) handleTVAppLatestAPK(w http.ResponseWriter, r *http.Request) {
	s.serveAPKFile(w, r)
}

func (s *Service) handleGetTVRemoteButtons(w http.ResponseWriter, r *http.Request) {
	recs, err := s.store.ListSettings(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	mappings := make([]RemoteButtonMapping, 0)
	for _, rec := range recs {
		if rec.Key == tvRemoteButtonsSettingKey && strings.TrimSpace(rec.ValueEnc) != "" {
			_ = json.Unmarshal([]byte(rec.ValueEnc), &mappings)
			break
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"mappings": mappings})
}

func (s *Service) handlePutTVRemoteButtons(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mappings []RemoteButtonMapping `json:"mappings"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid remote buttons payload")
		return
	}
	clean := make([]RemoteButtonMapping, 0, len(in.Mappings))
	seen := make(map[int]bool, len(in.Mappings))
	for _, m := range in.Mappings {
		if m.KeyCode <= 0 || seen[m.KeyCode] {
			continue
		}
		act := strings.TrimSpace(m.Action)
		lbl := strings.TrimSpace(m.Label)
		if lbl == "" {
			lbl = fmt.Sprintf("Button #%d", m.KeyCode)
		}
		if len(lbl) > 80 {
			lbl = lbl[:80]
		}
		if len(act) > 160 {
			act = act[:160]
		}
		seen[m.KeyCode] = true
		clean = append(clean, RemoteButtonMapping{
			KeyCode:    m.KeyCode,
			ScanCode:   m.ScanCode,
			KeyName:    strings.TrimSpace(m.KeyName),
			Label:      lbl,
			Action:     act,
			AppPackage: strings.TrimSpace(m.AppPackage),
			AppLabel:   strings.TrimSpace(m.AppLabel),
		})
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.store.UpsertSetting(r.Context(), SettingRecord{
		Key:       tvRemoteButtonsSettingKey,
		ValueEnc:  string(raw),
		IsSecret:  false,
		UpdatedBy: userIDFromReq(r),
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mappings": clean})
}
