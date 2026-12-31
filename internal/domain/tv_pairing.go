package domain

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
)

const tvPairAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

type tvUserCtxKey struct{}

func generateTVPairCode() (string, error) {
	out := make([]byte, 6)
	max := big.NewInt(int64(len(tvPairAlphabet)))
	for i := range out {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = tvPairAlphabet[n.Int64()]
	}
	return string(out), nil
}

func generateRandomToken(prefix string, nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

func normalizeTVPairCode(raw string) string {
	var b strings.Builder
	b.Grow(6)
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func hashTVToken(raw string) string {
	sum := sha256.Sum256([]byte("media-tv-token-v1:" + strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:])
}

func extractTVToken(r *http.Request) string {
	hdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(hdr, "Bearer media_tv_") {
		return strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	}
	if q := strings.TrimSpace(r.URL.Query().Get("tv_token")); strings.HasPrefix(q, "media_tv_") {
		return q
	}
	return ""
}

// requireMediaOrTVAuth accepts either a normal authenticated session (cookie/PAT via authSvc)
// OR a valid paired TV device token (`Authorization: Bearer media_tv_...` or `?tv_token=media_tv_...`).
func (s *Service) requireMediaOrTVAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tvTok := extractTVToken(r); tvTok != "" {
			dev, err := s.store.GetTVDeviceByTokenHash(r.Context(), hashTVToken(tvTok))
			if err == nil && dev != nil && dev.RevokedAt == nil {
				go func(id string) { _ = s.store.TouchTVDevice(context.Background(), id) }(dev.ID)
				ctx := context.WithValue(r.Context(), tvUserCtxKey{}, dev.UserID)
				next(w, r.WithContext(ctx))
				return
			}
			writeJSONError(w, http.StatusUnauthorized, "invalid or revoked TV device token")
			return
		}
		if s.authSvc != nil {
			s.authSvc.RequireAuth(next).ServeHTTP(w, r)
			return
		}
		next(w, r)
	})
}

func (s *Service) registerTVPairingRoutes(mux *http.ServeMux, reqAuth func(http.HandlerFunc) http.Handler) {
	// Unauthenticated 10-foot TV pairing start & poll endpoints
	mux.HandleFunc("POST /api/tv/pair/start", s.handleTVPairStart)
	mux.HandleFunc("GET /api/tv/pair/poll", s.handleTVPairPoll)

	// Authenticated phone/browser approval & device management
	mux.Handle("POST /api/tv/pair/approve", reqAuth(s.handleTVPairApprove))
	mux.Handle("GET /api/tv/devices", reqAuth(s.handleListTVDevices))
	mux.Handle("DELETE /api/tv/devices/{id}", reqAuth(s.handleRevokeTVDevice))

	// TV session verification & live SSE stream endpoints (accepts Bearer/query TV token or normal session)
	mux.Handle("GET /api/tv/me", s.requireMediaOrTVAuth(s.handleTVMe))
	mux.Handle("GET /api/tv/events/stream", s.requireMediaOrTVAuth(s.handleTVEventStream))
}

func (s *Service) handleTVPairStart(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DeviceName string `json:"device_name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	name := strings.TrimSpace(in.DeviceName)
	if name == "" {
		name = "Living Room TV"
	}

	code, err := generateTVPairCode()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to mint code")
		return
	}
	pollSecret, err := generateRandomToken("poll_", 24)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to mint poll secret")
		return
	}

	expires := time.Now().UTC().Add(10 * time.Minute)
	pc := &TVPairingCode{
		Code:           code,
		PollSecretHash: hashTVToken(pollSecret),
		DeviceName:     name,
		Status:         "pending",
		ExpiresAt:      expires,
	}
	if err := s.store.CreateTVPairingCode(r.Context(), pc); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"code":        code,
		"poll_secret": pollSecret,
		"device_name": name,
		"expires_at":  expires,
		"pair_path":   "/pair",
	})
}

func (s *Service) handleTVPairPoll(w http.ResponseWriter, r *http.Request) {
	code := normalizeTVPairCode(r.URL.Query().Get("code"))
	secret := strings.TrimSpace(r.URL.Query().Get("secret"))
	if code == "" || secret == "" {
		writeJSONError(w, http.StatusBadRequest, "code and secret required")
		return
	}
	pc, err := s.store.GetTVPairingCode(r.Context(), code)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "pairing code not found")
		return
	}
	gotHash := hashTVToken(secret)
	if subtle.ConstantTimeCompare([]byte(gotHash), []byte(pc.PollSecretHash)) != 1 {
		writeJSONError(w, http.StatusUnauthorized, "invalid poll secret")
		return
	}
	if time.Now().UTC().After(pc.ExpiresAt) && pc.Status == "pending" {
		pc.Status = "expired"
		_ = s.store.UpdateTVPairingCode(r.Context(), pc)
		writeJSON(w, http.StatusOK, map[string]any{"status": "expired"})
		return
	}
	if pc.Status == "approved" && pc.ApprovedTokenEnc != "" {
		rawTok := pc.ApprovedTokenEnc
		if strings.HasPrefix(rawTok, encPrefix) && s.resolver.box != nil {
			if dec, err := s.resolver.box.Decrypt(rawTok); err == nil {
				rawTok = dec
			}
		}
		pc.Status = "redeemed"
		pc.ApprovedTokenEnc = ""
		_ = s.store.UpdateTVPairingCode(r.Context(), pc)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":       "approved",
			"device_token": rawTok,
			"device_name":  pc.DeviceName,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": pc.Status})
}

func (s *Service) handleTVPairApprove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code       string `json:"code"`
		DeviceName string `json:"device_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid approval payload")
		return
	}
	code := normalizeTVPairCode(in.Code)
	if len(code) != 6 {
		writeJSONError(w, http.StatusBadRequest, "enter the 6-character pairing code shown on your TV")
		return
	}
	pc, err := s.store.GetTVPairingCode(r.Context(), code)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "pairing code not found or expired")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if time.Now().UTC().After(pc.ExpiresAt) || pc.Status != "pending" {
		writeJSONError(w, http.StatusConflict, "pairing code is no longer pending")
		return
	}

	rawTok, err := generateRandomToken("media_tv_", 32)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to mint TV token")
		return
	}
	devName := strings.TrimSpace(in.DeviceName)
	if devName == "" {
		devName = pc.DeviceName
	}
	uid := userIDFromReq(r)
	dev := &TVDevice{
		UserID:     uid,
		DeviceName: devName,
		TokenHash:  hashTVToken(rawTok),
	}
	if err := s.store.CreateTVDevice(r.Context(), dev); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	encTok := rawTok
	if s.resolver.box != nil {
		if enc, err := s.resolver.box.Encrypt(rawTok); err == nil {
			encTok = enc
		}
	}
	pc.Status = "approved"
	pc.ApprovedUserID = uid
	pc.ApprovedTokenEnc = encTok
	pc.DeviceName = devName
	if err := s.store.UpdateTVPairingCode(r.Context(), pc); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"device": dev,
	})
}

func (s *Service) handleListTVDevices(w http.ResponseWriter, r *http.Request) {
	devs, err := s.store.ListTVDevices(r.Context(), userIDFromReq(r))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devs})
}

func (s *Service) handleRevokeTVDevice(w http.ResponseWriter, r *http.Request) {
	if err := s.store.RevokeTVDevice(r.Context(), r.PathValue("id"), userIDFromReq(r)); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "device not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Service) handleTVMe(w http.ResponseWriter, r *http.Request) {
	uid := userIDFromReq(r)
	name := ""
	if u, ok := auth.UserFromContext(r.Context()); ok {
		name = u.DisplayName
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"user_id":       uid,
		"display_name":  name,
	})
}

func (s *Service) handleTVEventStream(w http.ResponseWriter, r *http.Request) {
	if s.broker == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "SSE broker unavailable")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	uid := userIDFromReq(r)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, unsub := s.broker.Subscribe(uid)
	defer unsub()

	_, _ = fmt.Fprintf(w, "event: connected\ndata: {\"user_id\":%q}\n\n", uid)
	flusher.Flush()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", msg)
			flusher.Flush()
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}
