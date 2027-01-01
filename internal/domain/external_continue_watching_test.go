package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExternalContinueWatchingLifecycle(t *testing.T) {
	store := NewMemoryStore()
	svc := NewService(Options{Store: store})
	mux := http.NewServeMux()
	svc.Register(mux, nil)

	// 1. Report an unfinished YouTube video (40% watched)
	body := `{"package_name":"com.google.android.youtube.tv","title":"Building a Homelab Server","subtitle":"Tech Channel","position_sec":240,"duration_sec":600,"source":"media_session"}`
	req := httptest.NewRequest(http.MethodPost, "/api/continue-watching/external", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var saved ExternalWatchProgress
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if saved.AppName != "YouTube" || saved.Completed || saved.ProgressPct < 39 || saved.ProgressPct > 41 {
		t.Fatalf("unexpected saved external progress: %+v", saved)
	}

	// 2. Verify it appears in GET list
	listReq := httptest.NewRequest(http.MethodGet, "/api/continue-watching/external", nil)
	listRec := httptest.NewRecorder()
	mux.ServeHTTP(listRec, listReq)
	var listResp struct {
		Items []ExternalWatchProgress `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil || len(listResp.Items) != 1 {
		t.Fatalf("expected 1 external item, got %d (%s)", len(listResp.Items), listRec.Body.String())
	}

	// 3. Report same video at 95% -> auto-completes and disappears from unfinished Continue Watching
	doneBody := `{"package_name":"com.google.android.youtube.tv","title":"Building a Homelab Server","subtitle":"Tech Channel","position_sec":570,"duration_sec":600,"source":"media_session"}`
	doneReq := httptest.NewRequest(http.MethodPost, "/api/continue-watching/external", bytes.NewBufferString(doneBody))
	doneRec := httptest.NewRecorder()
	mux.ServeHTTP(doneRec, doneReq)
	if doneRec.Code != http.StatusOK {
		t.Fatalf("expected 200 on completion update, got %d", doneRec.Code)
	}

	remaining, err := store.ListExternalWatchProgress(context.Background(), "anonymous", 10)
	if err != nil {
		t.Fatalf("list err: %v", err)
	}
	if len(remaining) != 0 {
		t.Fatalf("expected completed item to drop out of Continue Watching, got %+v", remaining)
	}
}
