package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

type adbJobStore struct {
	mu   sync.RWMutex
	jobs map[string]*ADBPushJob
}

func newADBJobStore() *adbJobStore {
	return &adbJobStore{jobs: make(map[string]*ADBPushJob)}
}

func (a *adbJobStore) set(job *ADBPushJob) {
	a.mu.Lock()
	cp := *job
	a.jobs[job.ID] = &cp
	a.mu.Unlock()
}

func (a *adbJobStore) get(id string) (*ADBPushJob, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	j, ok := a.jobs[id]
	if !ok {
		return nil, false
	}
	cp := *j
	return &cp, true
}

// validateRFC1918ADBTarget strictly validates that target is an RFC1918 private IPv4 LAN address
// with optional TCP port (default 5555). Rejects hostnames, public IPs, loopback, link-local,
// CGNAT, and IPv6 to eliminate SSRF vectors.
func validateRFC1918ADBTarget(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("Chromecast LAN IP is required")
	}
	if strings.ContainsAny(trimmed, " \t\r\n/\\@?#") {
		return "", errors.New("invalid characters in target address")
	}

	host := trimmed
	port := 5555
	if strings.Contains(trimmed, ":") {
		h, pStr, err := net.SplitHostPort(trimmed)
		if err != nil {
			return "", errors.New("target must be an IPv4 address or IPv4:port")
		}
		p, err := strconv.Atoi(pStr)
		if err != nil || p < 1 || p > 65535 {
			return "", errors.New("port must be between 1 and 65535")
		}
		host = h
		port = p
	}

	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.Is4() {
		return "", errors.New("target must be a literal RFC1918 private IPv4 address (no hostnames or IPv6)")
	}
	b := addr.As4()
	isRFC1918 := (b[0] == 10) ||
		(b[0] == 172 && b[1] >= 16 && b[1] <= 31) ||
		(b[0] == 192 && b[1] == 168)
	if !isRFC1918 {
		return "", errors.New("only RFC1918 private LAN IPs (10/8, 172.16/12, 192.168/16) are permitted for LAN ADB push")
	}
	return fmt.Sprintf("%s:%d", addr.String(), port), nil
}

func resolveADBKeyDir() string {
	dir := strings.TrimSpace(os.Getenv("MEDIA_ADB_KEY_DIR"))
	if dir == "" {
		dir = "/data/adb"
	}
	return dir
}

func runADBCommand(ctx context.Context, keyDir string, args ...string) (string, error) {
	_ = os.MkdirAll(filepath.Join(keyDir, ".android"), 0o700)
	cmd := exec.CommandContext(ctx, "adb", args...)
	env := os.Environ()
	filtered := make([]string, 0, len(env)+2)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "HOME=") && !strings.HasPrefix(kv, "ANDROID_USER_HOME=") {
			filtered = append(filtered, kv)
		}
	}
	filtered = append(filtered, "HOME="+keyDir, "ANDROID_USER_HOME="+filepath.Join(keyDir, ".android"))
	cmd.Env = filtered

	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

func (s *Service) handleADBStatus(w http.ResponseWriter, r *http.Request) {
	_, err := exec.LookPath("adb")
	keyDir := resolveADBKeyDir()
	keyPath := filepath.Join(keyDir, ".android", "adbkey")
	_, keyErr := os.Stat(keyPath)
	writeJSON(w, http.StatusOK, map[string]any{
		"adb_available":  err == nil,
		"key_dir":        keyDir,
		"keypair_exists": keyErr == nil,
	})
}

func (s *Service) handleADBPush(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target     string `json:"target"`
		DeviceName string `json:"device_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid ADB push payload")
		return
	}
	target, err := validateRFC1918ADBTarget(in.Target)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := exec.LookPath("adb"); err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "adb binary is not installed in this container")
		return
	}

	// Mint an auto-provisioning claim so the pushed APK automatically connects & links on launch!
	var provision *APKProvisionPayload
	if serverURL := s.publicBaseURL(r); serverURL != "" && s.provisionClaims != nil {
		if code, cErr := generate4DigitCode(); cErr == nil {
			if secret, sErr := generateRandomToken("clm_", 20); sErr == nil {
				devName := strings.TrimSpace(in.DeviceName)
				if devName == "" {
					devName = "Living Room TV"
				}
				uid := userIDFromReq(r)
				codeID := uuid.NewString()
				s.provisionClaims.put(&tvProvisionClaim{
					CodeID:      codeID,
					Code:        code,
					CodeHash:    hashAppDownloadCode(code),
					ClaimSecret: secret,
					UserID:      uid,
					DeviceName:  devName,
					ServerURL:   serverURL,
					ExpiresAt:   time.Now().UTC().Add(30 * time.Minute),
				})
				provision = &APKProvisionPayload{
					ServerURL:   serverURL,
					LinkCode:    code,
					ClaimSecret: secret,
					DeviceName:  devName,
				}
			}
		}
	}

	job := &ADBPushJob{
		ID:        uuid.NewString(),
		Target:    target,
		Stage:     "preparing",
		Message:   "Fetching latest Media TV APK…",
		UpdatedAt: time.Now().UTC(),
	}
	s.adbJobs.set(job)
	s.broadcastADBJob(job)

	go s.executeADBPush(job, provision)

	writeJSON(w, http.StatusAccepted, map[string]any{"job": job})
}

func (s *Service) handleGetADBJob(w http.ResponseWriter, r *http.Request) {
	job, ok := s.adbJobs.get(r.PathValue("id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "ADB job not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job})
}

func (s *Service) broadcastADBJob(job *ADBPushJob) {
	if s.broker != nil {
		s.broker.Broadcast(sse.Event{Type: "adb.push_updated", Data: job})
	}
}

func (s *Service) executeADBPush(job *ADBPushJob, provision *APKProvisionPayload) {
	update := func(stage, msg, out string) {
		job.Stage = stage
		job.Message = msg
		if out != "" {
			job.Output = out
		}
		job.UpdatedAt = time.Now().UTC()
		s.adbJobs.set(job)
		s.broadcastADBJob(job)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	apkPath, err := s.ensureCachedAPK(ctx)
	if err != nil {
		update("failed", "Could not fetch latest APK: "+err.Error(), "")
		return
	}

	installPath := apkPath
	if provision != nil && provision.ServerURL != "" {
		if stampedBytes, stampErr := StampAPKFileProvisioning(apkPath, *provision); stampErr == nil {
			tmpPath := filepath.Join(os.TempDir(), "media-tv-stamped-"+job.ID+".apk")
			if wErr := os.WriteFile(tmpPath, stampedBytes, 0o600); wErr == nil {
				installPath = tmpPath
				defer func() { _ = os.Remove(tmpPath) }()
			}
		}
	}

	keyDir := resolveADBKeyDir()
	update("connecting", "Connecting to "+job.Target+" via LAN ADB…", "")
	connOut, connErr := runADBCommand(ctx, keyDir, "connect", job.Target)
	if connErr != nil || strings.Contains(strings.ToLower(connOut), "unable to connect") || strings.Contains(strings.ToLower(connOut), "failed to connect") {
		update("failed", "Failed to connect to "+job.Target+". Ensure Wireless/USB Debugging is enabled on your TV.", connOut)
		return
	}

	// Check authorization state; if first-time RSA prompt on TV, poll up to 45s
	authorized := false
	for attempt := 0; attempt < 15; attempt++ {
		devOut, _ := runADBCommand(ctx, keyDir, "devices")
		for _, line := range strings.Split(devOut, "\n") {
			if strings.HasPrefix(line, job.Target) {
				if strings.Contains(line, "\tdevice") {
					authorized = true
					break
				}
				if strings.Contains(line, "unauthorized") {
					update("authorizing", "Authorize the RSA USB Debugging prompt on your TV screen (select 'Always allow')…", devOut)
				}
			}
		}
		if authorized {
			break
		}
		select {
		case <-ctx.Done():
			update("failed", "Timed out waiting for TV RSA authorization.", "")
			return
		case <-time.After(3 * time.Second):
		}
	}
	if !authorized {
		update("failed", "TV did not authorize the ADB RSA key in time. Re-try and accept the prompt on screen.", "")
		return
	}

	update("installing", "Pushing & installing auto-linked media-tv-latest.apk onto "+job.Target+"…", "")
	instOut, instErr := runADBCommand(ctx, keyDir, "-s", job.Target, "install", "-r", installPath)
	if instErr != nil || !strings.Contains(instOut, "Success") {
		update("failed", "ADB install failed on "+job.Target, instOut)
		return
	}

	update("installed", "Installed & auto-linked Media TV successfully! Launch 'Media' on your Chromecast.", instOut)
}
