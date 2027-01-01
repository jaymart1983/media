package domain

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (m *MemoryStore) ListNZBBlocklist(_ context.Context, limit int) ([]NZBBlocklistEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		limit = 500
	}
	out := make([]NZBBlocklistEntry, 0, len(m.nzbBlocklist))
	for _, e := range m.nzbBlocklist {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) AddNZBBlocklist(_ context.Context, entry *NZBBlocklistEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.nzbBlocklist == nil {
		m.nzbBlocklist = make(map[string]NZBBlocklistEntry)
	}
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.MediaType == "" {
		entry.MediaType = "movie"
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	m.nzbBlocklist[entry.ID] = *entry
	return nil
}

func (m *MemoryStore) DeleteNZBBlocklist(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.nzbBlocklist, id)
	return nil
}

func hiddenMediaKey(mediaType string, tmdbID int) string {
	return fmt.Sprintf("%s:%d", strings.ToLower(strings.TrimSpace(mediaType)), tmdbID)
}

func (m *MemoryStore) ListHiddenMedia(_ context.Context) ([]HiddenMediaItem, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]HiddenMediaItem, 0, len(m.hiddenMedia))
	for _, h := range m.hiddenMedia {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (m *MemoryStore) UpsertHiddenMedia(_ context.Context, item *HiddenMediaItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hiddenMedia == nil {
		m.hiddenMedia = make(map[string]HiddenMediaItem)
	}
	item.CreatedAt = time.Now().UTC()
	k := hiddenMediaKey(item.MediaType, item.TMDBID)
	m.hiddenMedia[k] = *item
	return nil
}

func (m *MemoryStore) DeleteHiddenMedia(_ context.Context, mediaType string, tmdbID int) (*HiddenMediaItem, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := hiddenMediaKey(mediaType, tmdbID)
	existing, ok := m.hiddenMedia[k]
	if !ok {
		return nil, ErrNotFound
	}
	delete(m.hiddenMedia, k)
	cp := existing
	return &cp, nil
}

func (m *MemoryStore) RecordActivity(_ context.Context, entry *ActivityLogEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	cp := *entry
	if len(entry.Details) > 0 {
		cp.Details = make(map[string]any, len(entry.Details))
		for k, v := range entry.Details {
			cp.Details[k] = v
		}
	}
	m.activityLog = append(m.activityLog, cp)
	return nil
}

func (m *MemoryStore) ListActivityLog(_ context.Context, category string, query string, limit int) ([]ActivityLogEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		limit = 150
	}
	if limit > 500 {
		limit = 500
	}
	actions := activityActionsForCategory(category)
	actionSet := make(map[string]bool, len(actions))
	for _, a := range actions {
		actionSet[a] = true
	}
	q := strings.ToLower(strings.TrimSpace(query))

	out := make([]ActivityLogEntry, 0, len(m.activityLog))
	for i := len(m.activityLog) - 1; i >= 0; i-- {
		e := m.activityLog[i]
		if len(actionSet) > 0 && !actionSet[e.ActionType] {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(e.Title), q) &&
				!strings.Contains(strings.ToLower(e.Summary), q) &&
				!strings.Contains(strings.ToLower(e.UserEmail), q) &&
				!strings.Contains(strings.ToLower(e.ActionType), q) {
				continue
			}
		}
		out = append(out, e)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
