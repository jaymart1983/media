package domain

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

func cloneMediaFlowRecord(in MediaFlowRecord) MediaFlowRecord {
	raw, err := json.Marshal(in)
	if err != nil {
		return in
	}
	var out MediaFlowRecord
	if json.Unmarshal(raw, &out) != nil {
		return in
	}
	return out
}

func (m *MemoryStore) ListMediaFlows(_ context.Context) ([]MediaFlowRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]MediaFlowRecord, 0, len(m.mediaFlows))
	for _, f := range m.mediaFlows {
		out = append(out, cloneMediaFlowRecord(f))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

func (m *MemoryStore) GetMediaFlow(_ context.Context, id string) (*MediaFlowRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	f, ok := m.mediaFlows[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := cloneMediaFlowRecord(f)
	return &cp, nil
}

func (m *MemoryStore) UpsertMediaFlow(_ context.Context, f *MediaFlowRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mediaFlows == nil {
		m.mediaFlows = make(map[string]MediaFlowRecord)
	}
	if strings.TrimSpace(f.ID) == "" {
		f.ID = "flow_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	}
	if f.Kind == "" {
		f.Kind = MediaFlowKindCustom
	}
	if f.Graph.Version == 0 {
		f.Graph.Version = 1
	}
	now := time.Now().UTC()
	if existing, ok := m.mediaFlows[f.ID]; ok {
		f.CreatedAt = existing.CreatedAt
		if f.LastRunAt == nil {
			f.LastRunAt = existing.LastRunAt
		}
	} else if f.CreatedAt.IsZero() {
		f.CreatedAt = now
	}
	f.UpdatedAt = now
	m.mediaFlows[f.ID] = cloneMediaFlowRecord(*f)
	return nil
}

func (m *MemoryStore) DeleteMediaFlow(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.mediaFlows[id]; !ok {
		return ErrNotFound
	}
	delete(m.mediaFlows, id)
	return nil
}

func (m *MemoryStore) RecordMediaFlowRun(_ context.Context, run *MediaFlowRunRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if run.ID == "" {
		run.ID = uuid.NewString()
	}
	if run.CreatedAt.IsZero() {
		run.CreatedAt = time.Now().UTC()
	}
	m.mediaFlowRuns = append([]MediaFlowRunRecord{*run}, m.mediaFlowRuns...)
	if len(m.mediaFlowRuns) > 200 {
		m.mediaFlowRuns = m.mediaFlowRuns[:200]
	}
	if f, ok := m.mediaFlows[run.FlowID]; ok {
		ts := run.CreatedAt
		f.LastRunAt = &ts
		m.mediaFlows[run.FlowID] = f
	}
	return nil
}

func (m *MemoryStore) ListMediaFlowRuns(_ context.Context, flowID string, limit int) ([]MediaFlowRunRecord, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		limit = 20
	}
	var out []MediaFlowRunRecord
	for _, r := range m.mediaFlowRuns {
		if r.FlowID == flowID {
			out = append(out, r)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}
