package domain

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
)

func (m *MemoryStore) UpsertExternalWatchProgress(_ context.Context, p *ExternalWatchProgress) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.externalWatch == nil {
		m.externalWatch = make(map[string]ExternalWatchProgress)
	}
	key := p.UserID + "|" + p.PackageName + "|" + p.ContentKey
	if existing, ok := m.externalWatch[key]; ok {
		p.ID = existing.ID
		if p.ArtworkURL == "" {
			p.ArtworkURL = existing.ArtworkURL
		}
		if p.DeepLinkURL == "" {
			p.DeepLinkURL = existing.DeepLinkURL
		}
		if p.TMDBID == 0 {
			p.TMDBID = existing.TMDBID
		}
	} else if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now().UTC()
	}
	m.externalWatch[key] = *p
	return nil
}

func (m *MemoryStore) ListExternalWatchProgress(_ context.Context, userID string, limit int) ([]ExternalWatchProgress, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if limit <= 0 {
		limit = 20
	}
	out := make([]ExternalWatchProgress, 0)
	for _, p := range m.externalWatch {
		if p.UserID == userID && !p.Completed {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) DeleteExternalWatchProgress(_ context.Context, userID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, p := range m.externalWatch {
		if p.ID == id && p.UserID == userID {
			delete(m.externalWatch, k)
			return nil
		}
	}
	return ErrNotFound
}
