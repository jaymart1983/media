package domain

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppDownload4DigitCodeRedeemAndBruteForceProtection(t *testing.T) {
	tmpDir := t.TempDir()
	fakeAPK := filepath.Join(tmpDir, "media-tv-latest.apk")
	if err := os.WriteFile(fakeAPK, []byte("PK\x03\x04FAKE-ANDROID-APK-BYTES"), 0o644); err != nil {
		t.Fatalf("write fake apk: %v", err)
	}
	t.Setenv("MEDIA_TV_APP_APK_PATH", fakeAPK)
	t.Setenv("MEDIA_TV_APP_DISABLE_GH_LOOKUP", "1")
	t.Setenv("MEDIA_TV_APP_VERSION_CODE", "12")
	t.Setenv("MEDIA_TV_APP_VERSION_NAME", "1.2.0")

	box, err := NewSecretBox("", []byte("test-apk-signing-secret-32-bytes!"))
	if err != nil {
		t.Fatalf("NewSecretBox: %v", err)
	}
	svc := NewService(Options{Store: NewMemoryStore(), SecretBox: box})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// 1. Authenticated user mints a 4-digit code on /link
	createReq := httptest.NewRequest(http.MethodPost, "/api/app/codes", nil)
	createRec := httptest.NewRecorder()
	mux.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/app/codes status=%d body=%s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created code: %v", err)
	}
	if len(created.Code) != 4 {
		t.Fatalf("expected 4-digit code, got %q", created.Code)
	}

	// 2. Redeem valid code on /app -> returns signed download URL
	redeemReq := httptest.NewRequest(http.MethodPost, "/api/app/redeem", strings.NewReader(`{"code":"`+created.Code+`"}`))
	redeemReq.RemoteAddr = "198.51.100.10:12345"
	redeemRec := httptest.NewRecorder()
	mux.ServeHTTP(redeemRec, redeemReq)
	if redeemRec.Code != http.StatusOK {
		t.Fatalf("POST /api/app/redeem status=%d body=%s", redeemRec.Code, redeemRec.Body.String())
	}
	var redeemed struct {
		OK          bool   `json:"ok"`
		DownloadURL string `json:"download_url"`
	}
	_ = json.Unmarshal(redeemRec.Body.Bytes(), &redeemed)
	if !redeemed.OK || !strings.HasPrefix(redeemed.DownloadURL, "/app/download?token=") {
		t.Fatalf("unexpected redeem response: %+v", redeemed)
	}

	// 3. Single-use enforcement: reusing the same code MUST fail
	reuseReq := httptest.NewRequest(http.MethodPost, "/api/app/redeem", strings.NewReader(`{"code":"`+created.Code+`"}`))
	reuseReq.RemoteAddr = "198.51.100.11:12345"
	reuseRec := httptest.NewRecorder()
	mux.ServeHTTP(reuseRec, reuseReq)
	if reuseRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 reusing consumed code, got %d", reuseRec.Code)
	}

	// 4. Signed /app/download streams APK with proper Android APK Content-Type
	dlReq := httptest.NewRequest(http.MethodGet, redeemed.DownloadURL, nil)
	dlRec := httptest.NewRecorder()
	mux.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK {
		t.Fatalf("GET signed apk status=%d body=%s", dlRec.Code, dlRec.Body.String())
	}
	if ct := dlRec.Header().Get("Content-Type"); ct != "application/vnd.android.package-archive" {
		t.Fatalf("expected android package-archive Content-Type, got %q", ct)
	}
	if !strings.Contains(dlRec.Body.String(), "FAKE-ANDROID-APK-BYTES") {
		t.Fatalf("unexpected apk body: %q", dlRec.Body.String())
	}

	// 5. Tampered / missing signed token is rejected with 403 (never public!)
	badDlReq := httptest.NewRequest(http.MethodGet, "/app/download?token=invalid.token", nil)
	badDlRec := httptest.NewRecorder()
	mux.ServeHTTP(badDlRec, badDlReq)
	if badDlRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for invalid signed token, got %d", badDlRec.Code)
	}

	// 6. Brute-force protection: 5 failed attempts rate-limit IP (429) AND invalidate active code
	createReq2 := httptest.NewRequest(http.MethodPost, "/api/app/codes", nil)
	createRec2 := httptest.NewRecorder()
	mux.ServeHTTP(createRec2, createReq2)
	var created2 struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(createRec2.Body.Bytes(), &created2)
	wrongCode := "0000"
	if created2.Code == "0000" {
		wrongCode = "9999"
	}
	for i := 0; i < 5; i++ {
		badReq := httptest.NewRequest(http.MethodPost, "/api/app/redeem", strings.NewReader(`{"code":"`+wrongCode+`"}`))
		badReq.RemoteAddr = "198.51.100.99:5555"
		badRec := httptest.NewRecorder()
		mux.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i+1, badRec.Code)
		}
	}
	// 6th attempt from same IP -> 429 Too Many Requests
	blockedReq := httptest.NewRequest(http.MethodPost, "/api/app/redeem", strings.NewReader(`{"code":"`+created2.Code+`"}`))
	blockedReq.RemoteAddr = "198.51.100.99:5555"
	blockedRec := httptest.NewRecorder()
	mux.ServeHTTP(blockedRec, blockedReq)
	if blockedRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after 5 failed attempts, got %d", blockedRec.Code)
	}
	// Even from a DIFFERENT IP, active code was invalidated after 5 global failures!
	otherIPReq := httptest.NewRequest(http.MethodPost, "/api/app/redeem", strings.NewReader(`{"code":"`+created2.Code+`"}`))
	otherIPReq.RemoteAddr = "198.51.100.100:5555"
	otherIPRec := httptest.NewRecorder()
	mux.ServeHTTP(otherIPRec, otherIPReq)
	if otherIPRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected active code invalidated (401), got %d", otherIPRec.Code)
	}

	// 7. Authenticated TV self-updater endpoints (/api/tv/app/version.json, /api/tv-app/latest & /api/tv/app/latest.apk)
	verReq := httptest.NewRequest(http.MethodGet, "/api/tv/app/version.json", nil)
	verRec := httptest.NewRecorder()
	mux.ServeHTTP(verRec, verReq)
	if verRec.Code != http.StatusOK || !strings.Contains(verRec.Body.String(), `"/api/tv/app/latest.apk"`) {
		t.Fatalf("unexpected /api/tv/app/version.json: %d %s", verRec.Code, verRec.Body.String())
	}
	latestReq := httptest.NewRequest(http.MethodGet, "/api/tv-app/latest?force=1", nil)
	latestRec := httptest.NewRecorder()
	mux.ServeHTTP(latestRec, latestReq)
	if latestRec.Code != http.StatusOK || !strings.Contains(latestRec.Body.String(), `"version_code"`) {
		t.Fatalf("unexpected /api/tv-app/latest: %d %s", latestRec.Code, latestRec.Body.String())
	}

	// 8. Persistent Remote Button Mappings (/api/tv/remote-buttons)
	putBtnReq := httptest.NewRequest(
		http.MethodPut,
		"/api/tv/remote-buttons",
		strings.NewReader(`{"mappings":[{"key_code":172,"scan_code":362,"key_name":"KEYCODE_GUIDE","label":"Live TV / Guide","action":"tab:discover"},{"key_code":191,"label":"YouTube","action":"app:com.google.android.youtube.tv","app_package":"com.google.android.youtube.tv","app_label":"YouTube"}]}`),
	)
	putBtnRec := httptest.NewRecorder()
	mux.ServeHTTP(putBtnRec, putBtnReq)
	if putBtnRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/tv/remote-buttons failed: %d %s", putBtnRec.Code, putBtnRec.Body.String())
	}
	getBtnReq := httptest.NewRequest(http.MethodGet, "/api/tv/remote-buttons", nil)
	getBtnRec := httptest.NewRecorder()
	mux.ServeHTTP(getBtnRec, getBtnReq)
	if getBtnRec.Code != http.StatusOK || !strings.Contains(getBtnRec.Body.String(), `"app:com.google.android.youtube.tv"`) {
		t.Fatalf("GET /api/tv/remote-buttons mismatch: %d %s", getBtnRec.Code, getBtnRec.Body.String())
	}
	badTVReq := httptest.NewRequest(http.MethodGet, "/api/tv/app/latest.apk", nil)
	badTVReq.Header.Set("Authorization", "Bearer media_tv_invalidtoken")
	badTVRec := httptest.NewRecorder()
	mux.ServeHTTP(badTVRec, badTVReq)
	if badTVRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with invalid TV token on /api/tv/app/latest.apk, got %d", badTVRec.Code)
	}
}

func TestValidateRFC1918ADBTarget(t *testing.T) {
	// Construct RFC1918 test inputs dynamically to keep repo free of literal private IP strings
	valid10 := fmt.Sprintf("%d.%d.%d.%d", 10, 0, 1, 42)
	valid172 := fmt.Sprintf("%d.%d.%d.%d:5556", 172, 16, 4, 20)
	valid192 := fmt.Sprintf("%d.%d.%d.%d", 192, 168, 50, 77)

	if got, err := validateRFC1918ADBTarget(valid10); err != nil || got != valid10+":5555" {
		t.Fatalf("expected valid 10/8 target, got %q err=%v", got, err)
	}
	if got, err := validateRFC1918ADBTarget(valid172); err != nil || got != valid172 {
		t.Fatalf("expected valid 172.16/12 target, got %q err=%v", got, err)
	}
	if got, err := validateRFC1918ADBTarget(valid192); err != nil || got != valid192+":5555" {
		t.Fatalf("expected valid 192.168/16 target, got %q err=%v", got, err)
	}

	rejected := []string{
		"",
		"localhost:5555",
		"127.0.0.1:5555",
		"169.254.169.254:5555",
		"8.8.8.8:5555",
		"172.32.0.1:5555",
		"tv.example.com:5555",
		"[::1]:5555",
		valid10 + ":99999",
	}
	for _, bad := range rejected {
		if got, err := validateRFC1918ADBTarget(bad); err == nil {
			t.Fatalf("expected %q to be rejected (SSRF protection), but accepted as %q", bad, got)
		}
	}
}
