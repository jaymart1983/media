package domain

import (
	"context"
	"sort"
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
