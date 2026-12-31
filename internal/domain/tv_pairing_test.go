package domain

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeTVPairCodeAndDashInsensitiveApprovePoll(t *testing.T) {
	cases := map[string]string{
		"ETK6T7":    "ETK6T7",
		"ETK-6T7":   "ETK6T7",
		"etk-6t7":   "ETK6T7",
		" etk 6t7 ": "ETK6T7",
		"etk--6t7":  "ETK6T7",
	}
	for in, want := range cases {
		if got := normalizeTVPairCode(in); got != want {
			t.Errorf("normalizeTVPairCode(%q) = %q, want %q", in, got, want)
		}
	}

	svc := NewService(Options{Store: NewMemoryStore()})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// 1. Start pairing
	startReq := httptest.NewRequest(http.MethodPost, "/api/tv/pair/start", bytes.NewBufferString(`{"device_name":"Living Room Chromecast"}`))
	startRec := httptest.NewRecorder()
	mux.ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusCreated {
		t.Fatalf("start status = %d, body = %s", startRec.Code, startRec.Body.String())
	}
	var startResp struct {
		Code       string `json:"code"`
		PollSecret string `json:"poll_secret"`
	}
	if err := json.Unmarshal(startRec.Body.Bytes(), &startResp); err != nil {
		t.Fatalf("decode start resp: %v", err)
	}
	if len(startResp.Code) != 6 {
		t.Fatalf("expected 6-char code, got %q", startResp.Code)
	}

	// 2. Approve using lowercase dashed format (e.g. "etk-6t7")
	dashedLower := startResp.Code[:3] + "-" + startResp.Code[3:]
	approveBody, _ := json.Marshal(map[string]string{
		"code":        " " + dashedLower + " ",
		"device_name": "Living Room TV",
	})
	approveReq := httptest.NewRequest(http.MethodPost, "/api/tv/pair/approve", bytes.NewReader(approveBody))
	approveRec := httptest.NewRecorder()
	mux.ServeHTTP(approveRec, approveReq)
	if approveRec.Code != http.StatusOK {
		t.Fatalf("approve status = %d, body = %s", approveRec.Code, approveRec.Body.String())
	}

	// 3. Poll using dashed format
	pollReq := httptest.NewRequest(http.MethodGet, "/api/tv/pair/poll?code="+dashedLower+"&secret="+startResp.PollSecret, nil)
	pollRec := httptest.NewRecorder()
	mux.ServeHTTP(pollRec, pollReq)
	if pollRec.Code != http.StatusOK {
		t.Fatalf("poll status = %d, body = %s", pollRec.Code, pollRec.Body.String())
	}
	var pollResp struct {
		Status      string `json:"status"`
		DeviceToken string `json:"device_token"`
	}
	if err := json.Unmarshal(pollRec.Body.Bytes(), &pollResp); err != nil {
		t.Fatalf("decode poll resp: %v", err)
	}
	if pollResp.Status != "approved" || pollResp.DeviceToken == "" {
		t.Fatalf("expected approved with device_token, got %+v", pollResp)
	}
}
