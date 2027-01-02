package domain

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (m *MemoryStore) ensureDefaultViewersLocked() {
	if m.viewers == nil {
		m.viewers = make(map[string]HouseholdViewer)
		now := time.Now().UTC()
		defaults := []HouseholdViewer{
			{ID: uuid.NewString(), Name: "Family", AvatarColor: "#10b981", MaxRating: "PG", SortOrder: 1, CreatedAt: now, UpdatedAt: now},
			{ID: uuid.NewString(), Name: "Adults", AvatarColor: "#7c3aed", MaxRating: "", SortOrder: 2, CreatedAt: now, UpdatedAt: now},
			{ID: uuid.NewString(), Name: "Emily", AvatarColor: "#ec4899", MaxRating: "", SortOrder: 3, CreatedAt: now, UpdatedAt: now},
			{ID: uuid.NewString(), Name: "Jason", AvatarColor: "#3b82f6", MaxRating: "", SortOrder: 4, CreatedAt: now, UpdatedAt: now},
			{ID: uuid.NewString(), Name: "Hayden", AvatarColor: "#f59e0b", MaxRating: "PG", SortOrder: 5, CreatedAt: now, UpdatedAt: now},
		}
		for _, v := range defaults {
			m.viewers[v.ID] = v
		}
	}
}

func (m *MemoryStore) ListHouseholdViewers(_ context.Context) ([]HouseholdViewer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureDefaultViewersLocked()
	counts := make(map[string]int)
	for _, ev := range m.viewerEvents {
		counts[ev.ViewerID]++
	}
	out := make([]HouseholdViewer, 0, len(m.viewers))
	for _, v := range m.viewers {
		v.WatchCount = counts[v.ID]
		if v.MemberViewerIDs == nil {
			v.MemberViewerIDs = []string{}
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

func (m *MemoryStore) GetHouseholdViewer(_ context.Context, id string) (*HouseholdViewer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureDefaultViewersLocked()
	if v, ok := m.viewers[id]; ok {
		cp := v
		return &cp, nil
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) CreateHouseholdViewer(_ context.Context, v *HouseholdViewer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureDefaultViewersLocked()
	if strings.TrimSpace(v.ID) == "" {
		v.ID = uuid.NewString()
	}
	if strings.TrimSpace(v.AvatarColor) == "" {
		v.AvatarColor = "#7c3aed"
	}
	now := time.Now().UTC()
	v.CreatedAt = now
	v.UpdatedAt = now
	m.viewers[v.ID] = *v
	return nil
}

func (m *MemoryStore) UpdateHouseholdViewer(_ context.Context, v *HouseholdViewer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureDefaultViewersLocked()
	cur, ok := m.viewers[v.ID]
	if !ok {
		return ErrNotFound
	}
	v.CreatedAt = cur.CreatedAt
	v.UpdatedAt = time.Now().UTC()
	m.viewers[v.ID] = *v
	return nil
}

func (m *MemoryStore) DeleteHouseholdViewer(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ensureDefaultViewersLocked()
	if _, ok := m.viewers[id]; !ok {
		return ErrNotFound
	}
	delete(m.viewers, id)
	return nil
}

func (m *MemoryStore) RecordViewerWatchEvent(_ context.Context, ev *ViewerWatchEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(ev.ID) == "" {
		ev.ID = uuid.NewString()
	}
	ev.WatchedAt = time.Now().UTC()
	m.viewerEvents = append([]ViewerWatchEvent{*ev}, m.viewerEvents...)
	return nil
}

func (m *MemoryStore) ListViewerWatchEvents(_ context.Context, viewerID string, limit int) ([]ViewerWatchEvent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		limit = 100
	}
	out := make([]ViewerWatchEvent, 0)
	for _, ev := range m.viewerEvents {
		if ev.ViewerID == viewerID {
			out = append(out, ev)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func viewerProgressKey(viewerID, libraryItemID string) string {
	return viewerID + ":" + libraryItemID
}

func (m *MemoryStore) UpsertViewerWatchProgress(_ context.Context, p *ViewerWatchProgress) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.viewerProgress == nil {
		m.viewerProgress = make(map[string]ViewerWatchProgress)
	}
	now := time.Now().UTC()
	cp := *p
	cp.UpdatedAt = now
	if cp.Watched && cp.WatchedAt == nil {
		cp.WatchedAt = &now
	} else if !cp.Watched {
		cp.WatchedAt = nil
	}
	if prev, ok := m.viewerProgress[viewerProgressKey(cp.ViewerID, cp.LibraryItemID)]; ok {
		if cp.DurationSec <= 0 {
			cp.DurationSec = prev.DurationSec
		}
	}
	m.viewerProgress[viewerProgressKey(cp.ViewerID, cp.LibraryItemID)] = cp
	p.WatchedAt = cp.WatchedAt
	p.UpdatedAt = cp.UpdatedAt
	return nil
}

func (m *MemoryStore) GetViewerWatchProgress(_ context.Context, viewerID, libraryItemID string) (*ViewerWatchProgress, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if p, ok := m.viewerProgress[viewerProgressKey(viewerID, libraryItemID)]; ok {
		cp := p
		return &cp, nil
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) ListViewerWatchProgressByItem(_ context.Context, libraryItemID string) ([]ViewerWatchProgress, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ViewerWatchProgress, 0)
	for _, p := range m.viewerProgress {
		if p.LibraryItemID == libraryItemID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func (m *MemoryStore) ListAllViewerWatchProgress(_ context.Context) ([]ViewerWatchProgress, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ViewerWatchProgress, 0, len(m.viewerProgress))
	for _, p := range m.viewerProgress {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}
