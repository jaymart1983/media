package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PlexLibraryProvider implements LibraryProvider against Plex Media Server REST API.
type PlexLibraryProvider struct {
	resolver   *SettingsResolver
	httpClient *http.Client
}

// NewPlexLibraryProvider creates a Plex library provider.
func NewPlexLibraryProvider(resolver *SettingsResolver, httpClient *http.Client) *PlexLibraryProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &PlexLibraryProvider{resolver: resolver, httpClient: httpClient}
}

func (p *PlexLibraryProvider) Name() string { return "plex" }

func (p *PlexLibraryProvider) Configured(ctx context.Context) bool {
	cfg := p.resolver.Resolve(ctx)
	return cfg.PlexURL != "" && cfg.PlexToken != ""
}

func (p *PlexLibraryProvider) doJSON(ctx context.Context, path string, out any) error {
	cfg := p.resolver.Resolve(ctx)
	if cfg.PlexURL == "" || cfg.PlexToken == "" {
		return fmt.Errorf("plex not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.PlexURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Plex-Token", cfg.PlexToken)
	req.Header.Set("Accept", "application/json")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("plex HTTP %d on %s", resp.StatusCode, path)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func normalizeTitleYearKey(mediaType, title string, year int) string {
	norm := strings.ToLower(strings.TrimSpace(title))
	return fmt.Sprintf("%s:%s:%d", mediaType, norm, year)
}

func (p *PlexLibraryProvider) Health(ctx context.Context) LibraryHealth {
	inv, err := p.Inventory(ctx)
	if err != nil {
		return LibraryHealth{
			Configured: p.Configured(ctx),
			Reachable:  false,
			Error:      err.Error(),
		}
	}
	return inv.Health
}

func (p *PlexLibraryProvider) Inventory(ctx context.Context) (*LibraryInventory, error) {
	inv := &LibraryInventory{
		MoviesByTMDB: make(map[int]LibraryItem),
		TVByTMDB:     make(map[int]LibraryItem),
		ByTitleYear:  make(map[string]LibraryItem),
		Health: LibraryHealth{
			Configured: p.Configured(ctx),
		},
	}
	if !inv.Health.Configured {
		return inv, nil
	}

	var rootResp struct {
		MediaContainer struct {
			FriendlyName string `json:"friendlyName"`
			Version      string `json:"version"`
		} `json:"MediaContainer"`
	}
	if err := p.doJSON(ctx, "/", &rootResp); err != nil {
		inv.Health.Error = err.Error()
		return inv, err
	}
	inv.Health.Reachable = true
	inv.Health.ServerName = rootResp.MediaContainer.FriendlyName
	inv.Health.Version = rootResp.MediaContainer.Version

	var secResp struct {
		MediaContainer struct {
			Directory []struct {
				Key   string `json:"key"`
				Title string `json:"title"`
				Type  string `json:"type"`
			} `json:"Directory"`
		} `json:"MediaContainer"`
	}
	if err := p.doJSON(ctx, "/library/sections", &secResp); err != nil {
		inv.Health.Error = err.Error()
		return inv, err
	}

	for _, dir := range secResp.MediaContainer.Directory {
		if dir.Type != "movie" && dir.Type != "show" {
			continue
		}
		var itemsResp struct {
			MediaContainer struct {
				Size     int `json:"size"`
				Metadata []struct {
					RatingKey string `json:"ratingKey"`
					Title     string `json:"title"`
					Year      int    `json:"year"`
					AddedAt   int64  `json:"addedAt"`
					Duration  int64  `json:"duration"`
					Thumb     string `json:"thumb"`
					Guid      []struct {
						ID string `json:"id"`
					} `json:"Guid"`
				} `json:"Metadata"`
			} `json:"MediaContainer"`
		}
		if err := p.doJSON(ctx, "/library/sections/"+dir.Key+"/all?includeGuids=1", &itemsResp); err != nil {
			continue
		}
		count := len(itemsResp.MediaContainer.Metadata)
		inv.Health.TotalItems += count
		inv.Health.Sections = append(inv.Health.Sections, LibrarySection{
			Key:   dir.Key,
			Title: dir.Title,
			Type:  dir.Type,
			Count: count,
		})
		mt := "movie"
		if dir.Type == "show" {
			mt = "tv"
		}
		for _, md := range itemsResp.MediaContainer.Metadata {
			posterProxy := ""
			if strings.HasPrefix(md.Thumb, "/") {
				posterProxy = "/api/poster?path=" + url.QueryEscape(md.Thumb)
			}
			item := LibraryItem{
				RatingKey:       md.RatingKey,
				Title:           md.Title,
				Year:            md.Year,
				Type:            mt,
				AddedAt:         md.AddedAt,
				DurationMinutes: int(md.Duration / 60000),
				ThumbPath:       md.Thumb,
				PosterURL:       posterProxy,
			}
			for _, g := range md.Guid {
				if strings.HasPrefix(g.ID, "tmdb://") {
					if id, err := strconv.Atoi(strings.TrimPrefix(g.ID, "tmdb://")); err == nil {
						item.TMDBID = id
					}
				} else if strings.HasPrefix(g.ID, "imdb://") {
					item.IMDBID = strings.TrimPrefix(g.ID, "imdb://")
				}
			}
			if item.TMDBID > 0 {
				if mt == "movie" {
					inv.MoviesByTMDB[item.TMDBID] = item
				} else {
					inv.TVByTMDB[item.TMDBID] = item
				}
			}
			inv.ByTitleYear[normalizeTitleYearKey(mt, item.Title, item.Year)] = item
		}
	}

	var recentResp struct {
		MediaContainer struct {
			Metadata []struct {
				RatingKey string `json:"ratingKey"`
				Title     string `json:"title"`
				Year      int    `json:"year"`
				Type      string `json:"type"`
				AddedAt   int64  `json:"addedAt"`
				Thumb     string `json:"thumb"`
			} `json:"Metadata"`
		} `json:"MediaContainer"`
	}
	if err := p.doJSON(ctx, "/library/recentlyAdded?X-Plex-Container-Start=0&X-Plex-Container-Size=10", &recentResp); err == nil {
		for _, md := range recentResp.MediaContainer.Metadata {
			posterProxy := ""
			if strings.HasPrefix(md.Thumb, "/") {
				posterProxy = "/api/poster?path=" + url.QueryEscape(md.Thumb)
			}
			inv.Health.RecentlyAdded = append(inv.Health.RecentlyAdded, LibraryItem{
				RatingKey: md.RatingKey,
				Title:     md.Title,
				Year:      md.Year,
				Type:      md.Type,
				AddedAt:   md.AddedAt,
				ThumbPath: md.Thumb,
				PosterURL: posterProxy,
			})
		}
	}

	return inv, nil
}

func (p *PlexLibraryProvider) RefreshLibrary(ctx context.Context, sectionKey string) error {
	if !p.Configured(ctx) {
		return nil
	}
	if strings.TrimSpace(sectionKey) != "" {
		return p.doJSON(ctx, "/library/sections/"+sectionKey+"/refresh", nil)
	}
	return p.doJSON(ctx, "/library/sections/all/refresh", nil)
}

// ProxyPoster fetches a Plex artwork asset server-side using X-Plex-Token so the token never reaches the browser.
func (p *PlexLibraryProvider) ProxyPoster(ctx context.Context, plexPath string) ([]byte, string, error) {
	cfg := p.resolver.Resolve(ctx)
	if cfg.PlexURL == "" || cfg.PlexToken == "" {
		return nil, "", fmt.Errorf("plex not configured")
	}
	clean := strings.TrimSpace(plexPath)
	if !strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "//") || strings.Contains(clean, "..") || strings.ContainsAny(clean, "\r\n") {
		return nil, "", fmt.Errorf("invalid plex poster path")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.PlexURL+clean, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("X-Plex-Token", cfg.PlexToken)
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("plex poster HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, "", err
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "image/") {
		ct = "image/jpeg"
	}
	return data, ct, nil
}
