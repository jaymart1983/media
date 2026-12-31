package domain

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (m *MemoryStore) UpsertWatchProgress(_ context.Context, wp *WatchProgress) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	wp.UpdatedAt = time.Now().UTC()
	m.progress[wp.UserID+":"+wp.LibraryItemID] = *wp
	return nil
}

func (m *MemoryStore) GetWatchProgress(_ context.Context, userID string, libraryItemID string) (*WatchProgress, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	wp, ok := m.progress[userID+":"+libraryItemID]
	if !ok {
		return nil, ErrNotFound
	}
	return &wp, nil
}

func (m *MemoryStore) ListWatchProgress(_ context.Context, userID string, limit int) ([]WatchProgress, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]WatchProgress, 0)
	for _, wp := range m.progress {
		if wp.UserID == userID {
			out = append(out, wp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) CreateTVPairingCode(_ context.Context, pc *TVPairingCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if pc.CreatedAt.IsZero() {
		pc.CreatedAt = time.Now().UTC()
	}
	m.pairCodes[pc.Code] = *pc
	return nil
}

func (m *MemoryStore) GetTVPairingCode(_ context.Context, code string) (*TVPairingCode, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	pc, ok := m.pairCodes[code]
	if !ok {
		return nil, ErrNotFound
	}
	return &pc, nil
}

func (m *MemoryStore) UpdateTVPairingCode(_ context.Context, pc *TVPairingCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pairCodes[pc.Code] = *pc
	return nil
}

func (m *MemoryStore) CreateTVDevice(_ context.Context, dev *TVDevice) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if dev.ID == "" {
		dev.ID = uuid.NewString()
	}
	if dev.CreatedAt.IsZero() {
		dev.CreatedAt = time.Now().UTC()
	}
	m.tvDevices[dev.ID] = *dev
	return nil
}

func (m *MemoryStore) GetTVDeviceByTokenHash(_ context.Context, tokenHash string) (*TVDevice, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, d := range m.tvDevices {
		if d.TokenHash == tokenHash && d.RevokedAt == nil {
			cp := d
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) ListTVDevices(_ context.Context, userID string) ([]TVDevice, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TVDevice, 0)
	for _, d := range m.tvDevices {
		if d.UserID == userID && d.RevokedAt == nil {
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, nil
}

func (m *MemoryStore) TouchTVDevice(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d, ok := m.tvDevices[id]; ok {
		now := time.Now().UTC()
		d.LastSeenAt = &now
		m.tvDevices[id] = d
	}
	return nil
}

func (m *MemoryStore) RevokeTVDevice(_ context.Context, id string, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.tvDevices[id]
	if !ok || d.UserID != userID {
		return ErrNotFound
	}
	now := time.Now().UTC()
	d.RevokedAt = &now
	m.tvDevices[id] = d
	return nil
}

func (m *MemoryStore) CreateTVAppDownloadCode(_ context.Context, c *TVAppDownloadCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now().UTC()
	}
	if c.Status == "" {
		c.Status = "active"
	}
	m.appCodes[c.ID] = *c
	return nil
}

func (m *MemoryStore) GetActiveTVAppDownloadCodeByHash(_ context.Context, codeHash string) (*TVAppDownloadCode, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	now := time.Now().UTC()
	for _, c := range m.appCodes {
		if c.CodeHash == codeHash && c.Status == "active" && c.ExpiresAt.After(now) {
			cp := c
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) ListTVAppDownloadCodes(_ context.Context, userID string, limit int) ([]TVAppDownloadCode, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TVAppDownloadCode, 0)
	now := time.Now().UTC()
	for _, c := range m.appCodes {
		if c.UserID == userID {
			if c.Status == "active" && !c.ExpiresAt.After(now) {
				c.Status = "expired"
			}
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) UpdateTVAppDownloadCode(_ context.Context, c *TVAppDownloadCode) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.appCodes[c.ID] = *c
	return nil
}

func (m *MemoryStore) IncrementFailedTVAppDownloadCodes(_ context.Context, maxFailures int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	for id, c := range m.appCodes {
		if c.Status == "active" && c.ExpiresAt.After(now) {
			c.FailedAttempts++
			if c.FailedAttempts >= maxFailures {
				c.Status = "invalidated"
			}
			m.appCodes[id] = c
		}
	}
	return nil
}

func (m *MemoryStore) RevokeTVAppDownloadCode(_ context.Context, id string, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.appCodes[id]
	if !ok || c.UserID != userID {
		return ErrNotFound
	}
	c.Status = "revoked"
	m.appCodes[id] = c
	return nil
}

func (m *MemoryStore) GetDiscoverCache(_ context.Context, key string) (*DiscoverCacheEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	ent, ok := m.discoverCache[key]
	if !ok {
		return nil, ErrNotFound
	}
	cp := ent
	cp.PayloadJSON = append([]byte(nil), ent.PayloadJSON...)
	return &cp, nil
}

func (m *MemoryStore) UpsertDiscoverCache(_ context.Context, entry *DiscoverCacheEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *entry
	cp.PayloadJSON = append([]byte(nil), entry.PayloadJSON...)
	m.discoverCache[entry.CacheKey] = cp
	return nil
}

func (m *MemoryStore) PruneExpiredDiscoverCache(_ context.Context) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	removed := 0
	for k, v := range m.discoverCache {
		if now.After(v.StaleUntil) {
			delete(m.discoverCache, k)
			removed++
		}
	}
	return removed, nil
}

func (m *MemoryStore) GetUserUIPrefs(ctx context.Context, userID string) (*UserUIPrefs, error) {
	return m.GetUserSurfaceUIPrefs(ctx, userID, "web")
}

func (m *MemoryStore) GetUserSurfaceUIPrefs(_ context.Context, userID, surface string) (*UserUIPrefs, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	surf := NormalizeUISurface(surface)
	if p, ok := m.uiPrefs[userID+":"+surf]; ok {
		cp := p
		return &cp, nil
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) UpsertUserUIPrefs(_ context.Context, prefs *UserUIPrefs) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	prefs.Surface = NormalizeUISurface(prefs.Surface)
	if strings.TrimSpace(prefs.ThemeID) == "" {
		prefs.ThemeID = "midnight"
	}
	prefs.UpdatedAt = time.Now().UTC()
	m.uiPrefs[prefs.UserID+":"+prefs.Surface] = *prefs
	return nil
}
