package domain

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (m *MemoryStore) ListNewznabIndexers(_ context.Context) ([]NewznabIndexer, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]NewznabIndexer, 0, len(m.indexers))
	for _, ix := range m.indexers {
		out = append(out, ix)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (m *MemoryStore) UpsertNewznabIndexer(_ context.Context, idx *NewznabIndexer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if idx.ID == "" {
		for id, existing := range m.indexers {
			if strings.EqualFold(existing.Name, idx.Name) {
				idx.ID = id
				idx.CreatedAt = existing.CreatedAt
				break
			}
		}
	}
	if idx.ID == "" {
		idx.ID = uuid.NewString()
		idx.CreatedAt = now
	}
	idx.UpdatedAt = now
	m.indexers[idx.ID] = *idx
	return nil
}

func (m *MemoryStore) DeleteNewznabIndexer(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.indexers, id)
	return nil
}

func (m *MemoryStore) UpsertLibraryItem(_ context.Context, item *CinemaLibraryItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if item.FilePath != "" {
		for id, existing := range m.libraryItems {
			if existing.FilePath == item.FilePath {
				item.ID = id
				if item.AddedAt.IsZero() {
					item.AddedAt = existing.AddedAt
				}
				break
			}
		}
	}
	if item.ID == "" {
		item.ID = uuid.NewString()
	}
	if item.AddedAt.IsZero() {
		item.AddedAt = now
	}
	item.UpdatedAt = now
	m.libraryItems[item.ID] = *item
	return nil
}

func (m *MemoryStore) GetLibraryItem(_ context.Context, id string) (*CinemaLibraryItem, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	it, ok := m.libraryItems[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &it, nil
}

func (m *MemoryStore) DeleteLibraryItem(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.libraryItems, id)
	return nil
}

func (m *MemoryStore) ListLibraryItems(_ context.Context, mediaType string, query string, limit int) ([]CinemaLibraryItem, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]CinemaLibraryItem, 0, len(m.libraryItems))
	for _, it := range m.libraryItems {
		if mediaType != "" && mediaType != "all" && it.MediaType != mediaType {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(it.Title), q) && !strings.Contains(strings.ToLower(it.EpisodeTitle), q) {
			continue
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].AddedAt.After(out[j].AddedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) DeleteMissingLibraryItems(_ context.Context, seenPaths map[string]struct{}) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	removed := 0
	for id, it := range m.libraryItems {
		if it.FilePath == "" {
			continue
		}
		if _, ok := seenPaths[it.FilePath]; !ok {
			delete(m.libraryItems, id)
			removed++
		}
	}
	return removed, nil
}

func (m *MemoryStore) UpsertWatchlistItem(_ context.Context, item *WatchlistItem) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for id, existing := range m.watchlist {
		if existing.MediaType == item.MediaType && existing.TMDBID == item.TMDBID {
			item.ID = id
			item.CreatedAt = existing.CreatedAt
			break
		}
	}
	if item.ID == "" {
		item.ID = uuid.NewString()
		item.CreatedAt = now
	}
	item.UpdatedAt = now
	m.watchlist[item.ID] = *item
	return nil
}

func (m *MemoryStore) ListWatchlistItems(_ context.Context, status string) ([]WatchlistItem, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]WatchlistItem, 0, len(m.watchlist))
	for _, w := range m.watchlist {
		if status != "" && status != "all" && w.Status != status {
			continue
		}
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (m *MemoryStore) DeleteWatchlistItem(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.watchlist, id)
	return nil
}

func (m *MemoryStore) CreateDownloadActivity(_ context.Context, act *DownloadActivity) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	if act.ID == "" {
		act.ID = uuid.NewString()
	}
	if act.CreatedAt.IsZero() {
		act.CreatedAt = now
	}
	act.UpdatedAt = now
	m.activities[act.ID] = *act
	return nil
}

func (m *MemoryStore) UpdateDownloadActivity(_ context.Context, act *DownloadActivity) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	act.UpdatedAt = time.Now().UTC()
	m.activities[act.ID] = *act
	return nil
}

func (m *MemoryStore) GetDownloadActivity(_ context.Context, id string) (*DownloadActivity, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	act, ok := m.activities[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &act, nil
}

func (m *MemoryStore) ListDownloadActivities(_ context.Context, limit int) ([]DownloadActivity, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DownloadActivity, 0, len(m.activities))
	for _, a := range m.activities {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) DeleteDownloadActivity(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.activities[id]; !ok {
		return ErrNotFound
	}
	delete(m.activities, id)
	return nil
}
