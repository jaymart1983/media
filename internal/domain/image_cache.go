package domain

import (
	"container/list"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	rxTMDBImagePath = regexp.MustCompile(`^/[A-Za-z0-9_-]+\.(jpg|jpeg|png|webp)$`)
	allowedTMDBSize = map[string]bool{
		"w185":  true,
		"w342":  true,
		"w500":  true,
		"w780":  true,
		"w1280": true,
	}
)

type imgCacheItem struct {
	key         string
	data        []byte
	contentType string
}

// TMDBImageCache provides a fast 2-tier (in-memory LRU + local disk) cache proxy for public TMDB artwork
// so Chromecast / Android TV WebViews load w185 thumbnails over LAN in ~1-2ms even when WebView HTTP cache is disabled.
type TMDBImageCache struct {
	dir        string
	httpClient *http.Client
	maxMem     int

	mu    sync.Mutex
	lru   *list.List
	items map[string]*list.Element
}

// NewTMDBImageCache constructs a bounded in-memory + disk TMDB image cache.
func NewTMDBImageCache(baseTempDir string) *TMDBImageCache {
	dir := ""
	if strings.TrimSpace(baseTempDir) != "" {
		candidate := filepath.Join(strings.TrimSpace(baseTempDir), "tmdb-img-cache")
		if err := os.MkdirAll(candidate, 0o755); err == nil {
			dir = candidate
		}
	}
	return &TMDBImageCache{
		dir:        dir,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		maxMem:     512,
		lru:        list.New(),
		items:      make(map[string]*list.Element, 512),
	}
}

func (c *TMDBImageCache) getMem(key string) (*imgCacheItem, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.lru.MoveToFront(el)
		return el.Value.(*imgCacheItem), true
	}
	return nil, false
}

func (c *TMDBImageCache) putMem(item *imgCacheItem) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[item.key]; ok {
		c.lru.MoveToFront(el)
		el.Value = item
		return
	}
	el := c.lru.PushFront(item)
	c.items[item.key] = el
	for c.lru.Len() > c.maxMem {
		back := c.lru.Back()
		if back == nil {
			break
		}
		c.lru.Remove(back)
		old := back.Value.(*imgCacheItem)
		delete(c.items, old.key)
	}
}

func contentTypeFromPath(p string) string {
	lower := strings.ToLower(p)
	switch {
	case strings.HasSuffix(lower, ".png"):
		return "image/png"
	case strings.HasSuffix(lower, ".webp"):
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

// Fetch returns image bytes and Content-Type from memory, disk, or TMDB CDN (strictly allowlisted).
func (c *TMDBImageCache) Fetch(ctx context.Context, size, imgPath string) ([]byte, string, error) {
	size = strings.TrimSpace(size)
	imgPath = strings.TrimSpace(imgPath)
	if !allowedTMDBSize[size] {
		return nil, "", fmt.Errorf("unsupported image size")
	}
	if !rxTMDBImagePath.MatchString(imgPath) {
		return nil, "", fmt.Errorf("invalid image path")
	}

	key := size + imgPath
	if hit, ok := c.getMem(key); ok {
		return hit.data, hit.contentType, nil
	}

	diskFile := ""
	if c.dir != "" {
		diskFile = filepath.Join(c.dir, size+"_"+strings.TrimPrefix(imgPath, "/"))
		if raw, err := os.ReadFile(diskFile); err == nil && len(raw) > 0 {
			ct := contentTypeFromPath(imgPath)
			c.putMem(&imgCacheItem{key: key, data: raw, contentType: ct})
			return raw, ct, nil
		}
	}

	upstream := "https://image.tmdb.org/t/p/" + size + imgPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("tmdb image HTTP %d", resp.StatusCode)
	}
	// Cap single image at 4MB for safety
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil || len(raw) == 0 {
		return nil, "", fmt.Errorf("empty image body")
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "image/") {
		ct = contentTypeFromPath(imgPath)
	}

	c.putMem(&imgCacheItem{key: key, data: raw, contentType: ct})
	if diskFile != "" {
		tmp := diskFile + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o644); err == nil {
			_ = os.Rename(tmp, diskFile)
		}
	}
	return raw, ct, nil
}
