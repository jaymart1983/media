package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ArrAcquisitionProvider implements AcquisitionProvider against Radarr v3, Sonarr v3, and NZBGet JSON-RPC.
type ArrAcquisitionProvider struct {
	resolver   *SettingsResolver
	httpClient *http.Client
}

// NewArrAcquisitionProvider builds a Radarr/Sonarr/NZBGet acquisition provider.
func NewArrAcquisitionProvider(resolver *SettingsResolver, httpClient *http.Client) *ArrAcquisitionProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 12 * time.Second}
	}
	return &ArrAcquisitionProvider{resolver: resolver, httpClient: httpClient}
}

func (a *ArrAcquisitionProvider) Name() string { return "arr-nzbget" }

func (a *ArrAcquisitionProvider) Configured(ctx context.Context) bool {
	cfg := a.resolver.Resolve(ctx)
	return (cfg.RadarrURL != "" && cfg.RadarrAPIKey != "") || (cfg.SonarrURL != "" && cfg.SonarrAPIKey != "")
}

func (a *ArrAcquisitionProvider) arrRequest(ctx context.Context, method, baseURL, apiKey, path string, body any, out any) error {
	var bodyReader *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(raw)
	} else {
		bodyReader = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("X-Api-Key", apiKey)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d on %s", resp.StatusCode, path)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (a *ArrAcquisitionProvider) nzbgetRPC(ctx context.Context, cfg IntegrationConfig, method string, params []any, out any) error {
	if cfg.NZBGetURL == "" {
		return fmt.Errorf("nzbget not configured")
	}
	if params == nil {
		params = []any{}
	}
	payload, _ := json.Marshal(map[string]any{
		"version": "1.1",
		"method":  method,
		"params":  params,
		"id":      1,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.NZBGetURL+"/jsonrpc", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.NZBGetUsername != "" || cfg.NZBGetPassword != "" {
		req.SetBasicAuth(cfg.NZBGetUsername, cfg.NZBGetPassword)
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("nzbget HTTP %d", resp.StatusCode)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (a *ArrAcquisitionProvider) StatusSnapshot(ctx context.Context) (*AcquisitionSnapshot, error) {
	cfg := a.resolver.Resolve(ctx)
	snap := &AcquisitionSnapshot{
		RadarrConfigured: cfg.RadarrURL != "" && cfg.RadarrAPIKey != "",
		SonarrConfigured: cfg.SonarrURL != "" && cfg.SonarrAPIKey != "",
		NZBGetConfigured: cfg.NZBGetURL != "",
		MoviesByTMDB:     make(map[int]ArrItemStatus),
		TVByTMDB:         make(map[int]ArrItemStatus),
	}

	// Radarr
	if snap.RadarrConfigured {
		var movies []struct {
			ID              int    `json:"id"`
			Title           string `json:"title"`
			TMDBID          int    `json:"tmdbId"`
			Monitored       bool   `json:"monitored"`
			HasFile         bool   `json:"hasFile"`
			Path            string `json:"path"`
			Status          string `json:"status"`
			InCinemas       string `json:"inCinemas"`
			DigitalRelease  string `json:"digitalRelease"`
			PhysicalRelease string `json:"physicalRelease"`
			Runtime         int    `json:"runtime"`
			MovieFile       *struct {
				ID           int    `json:"id"`
				Path         string `json:"path"`
				RelativePath string `json:"relativePath"`
				ReleaseGroup string `json:"releaseGroup"`
				Quality      struct {
					Quality struct {
						Name string `json:"name"`
					} `json:"quality"`
				} `json:"quality"`
				MediaInfo struct {
					VideoCodec string `json:"videoCodec"`
				} `json:"mediaInfo"`
			} `json:"movieFile"`
		}
		if err := a.arrRequest(ctx, http.MethodGet, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/movie", nil, &movies); err != nil {
			snap.RadarrError = err.Error()
		} else {
			snap.RadarrReachable = true
			snap.RadarrMovieCount = len(movies)
			for _, m := range movies {
				st := ArrItemStatus{
					TMDBID:          m.TMDBID,
					ExternalID:      m.ID,
					Title:           m.Title,
					Monitored:       m.Monitored,
					HasFile:         m.HasFile,
					Service:         "radarr",
					Path:            m.Path,
					Status:          m.Status,
					InCinemas:       m.InCinemas,
					DigitalRelease:  m.DigitalRelease,
					PhysicalRelease: m.PhysicalRelease,
					RuntimeMinutes:  m.Runtime,
				}
				if m.MovieFile != nil {
					st.MovieFileID = m.MovieFile.ID
					st.FilePath = m.MovieFile.Path
					if st.FilePath == "" && m.MovieFile.RelativePath != "" {
						st.FilePath = strings.TrimRight(m.Path, "/") + "/" + m.MovieFile.RelativePath
					}
					st.ReleaseGroup = m.MovieFile.ReleaseGroup
					st.QualityName = m.MovieFile.Quality.Quality.Name
					st.VideoCodec = strings.ToLower(m.MovieFile.MediaInfo.VideoCodec)
				}
				if m.Monitored && !m.HasFile {
					snap.RadarrMissing++
					snap.MissingMovies = append(snap.MissingMovies, st)
				}
				if m.TMDBID > 0 {
					snap.MoviesByTMDB[m.TMDBID] = st
				}
			}
			// Radarr queue
			var queue struct {
				Records []struct {
					ID                    int    `json:"id"`
					MovieID               int    `json:"movieId"`
					Title                 string `json:"title"`
					Status                string `json:"status"`
					TrackedDownloadStatus string `json:"trackedDownloadStatus"`
					ErrorMessage          string `json:"errorMessage"`
				} `json:"records"`
			}
			if err := a.arrRequest(ctx, http.MethodGet, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/queue?pageSize=100", nil, &queue); err == nil {
				for _, rec := range queue.Records {
					for tmdbID, st := range snap.MoviesByTMDB {
						if st.ExternalID == rec.MovieID {
							st.Downloading = true
							snap.MoviesByTMDB[tmdbID] = st
						}
					}
					if strings.EqualFold(rec.TrackedDownloadStatus, "warning") || strings.EqualFold(rec.TrackedDownloadStatus, "error") || rec.ErrorMessage != "" {
						reason := rec.ErrorMessage
						if reason == "" {
							reason = "Queue status: " + rec.TrackedDownloadStatus
						}
						snap.QueueProblems = append(snap.QueueProblems, QueueProblem{
							Service:   "radarr",
							ID:        rec.MovieID,
							Title:     rec.Title,
							Status:    rec.Status,
							Reason:    reason,
							FixAction: FixActionRadarrSearch,
						})
					}
				}
			}
			// Radarr health
			var health []struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			}
			if err := a.arrRequest(ctx, http.MethodGet, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/health", nil, &health); err == nil {
				for _, h := range health {
					snap.HealthIssues = append(snap.HealthIssues, HealthIssue{Service: "radarr", Type: h.Type, Message: h.Message})
				}
			}
		}
	}

	// Sonarr
	if snap.SonarrConfigured {
		var series []struct {
			ID         int    `json:"id"`
			Title      string `json:"title"`
			TMDBID     int    `json:"tmdbId"`
			Monitored  bool   `json:"monitored"`
			Path       string `json:"path"`
			Statistics struct {
				EpisodeFileCount int `json:"episodeFileCount"`
				EpisodeCount     int `json:"episodeCount"`
			} `json:"statistics"`
		}
		if err := a.arrRequest(ctx, http.MethodGet, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/series", nil, &series); err != nil {
			snap.SonarrError = err.Error()
		} else {
			snap.SonarrReachable = true
			snap.SonarrSeriesCount = len(series)
			for _, s := range series {
				missing := s.Statistics.EpisodeCount - s.Statistics.EpisodeFileCount
				if missing < 0 {
					missing = 0
				}
				st := ArrItemStatus{
					TMDBID:       s.TMDBID,
					ExternalID:   s.ID,
					Title:        s.Title,
					Monitored:    s.Monitored,
					HasFile:      s.Statistics.EpisodeFileCount > 0,
					MissingCount: missing,
					Service:      "sonarr",
					Path:         s.Path,
				}
				if s.Monitored && missing > 0 {
					snap.SonarrMissing += missing
					snap.MissingSeries = append(snap.MissingSeries, st)
				}
				if s.TMDBID > 0 {
					snap.TVByTMDB[s.TMDBID] = st
				}
			}
			var queue struct {
				Records []struct {
					ID                    int    `json:"id"`
					SeriesID              int    `json:"seriesId"`
					Title                 string `json:"title"`
					Status                string `json:"status"`
					TrackedDownloadStatus string `json:"trackedDownloadStatus"`
					ErrorMessage          string `json:"errorMessage"`
				} `json:"records"`
			}
			if err := a.arrRequest(ctx, http.MethodGet, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/queue?pageSize=100", nil, &queue); err == nil {
				for _, rec := range queue.Records {
					for tmdbID, st := range snap.TVByTMDB {
						if st.ExternalID == rec.SeriesID {
							st.Downloading = true
							snap.TVByTMDB[tmdbID] = st
						}
					}
					if strings.EqualFold(rec.TrackedDownloadStatus, "warning") || strings.EqualFold(rec.TrackedDownloadStatus, "error") || rec.ErrorMessage != "" {
						reason := rec.ErrorMessage
						if reason == "" {
							reason = "Queue status: " + rec.TrackedDownloadStatus
						}
						snap.QueueProblems = append(snap.QueueProblems, QueueProblem{
							Service:   "sonarr",
							ID:        rec.SeriesID,
							Title:     rec.Title,
							Status:    rec.Status,
							Reason:    reason,
							FixAction: FixActionSonarrSearch,
						})
					}
				}
			}
			var health []struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			}
			if err := a.arrRequest(ctx, http.MethodGet, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/health", nil, &health); err == nil {
				for _, h := range health {
					snap.HealthIssues = append(snap.HealthIssues, HealthIssue{Service: "sonarr", Type: h.Type, Message: h.Message})
				}
			}
		}
	}

	// NZBGet
	if snap.NZBGetConfigured {
		var statusResp struct {
			Result struct {
				DownloadPaused bool `json:"DownloadPaused"`
			} `json:"result"`
		}
		if err := a.nzbgetRPC(ctx, cfg, "status", nil, &statusResp); err != nil {
			snap.NZBGetError = err.Error()
		} else {
			snap.NZBGetReachable = true
			snap.NZBGetPaused = statusResp.Result.DownloadPaused
			var groupsResp struct {
				Result []struct {
					NZBID   int    `json:"NZBID"`
					NZBName string `json:"NZBName"`
					Status  string `json:"Status"`
					Health  int    `json:"Health"`
				} `json:"result"`
			}
			if err := a.nzbgetRPC(ctx, cfg, "listgroups", nil, &groupsResp); err == nil {
				snap.NZBGetQueueCount = len(groupsResp.Result)
				for _, g := range groupsResp.Result {
					if strings.EqualFold(g.Status, "PAUSED") || g.Health < 850 {
						snap.QueueProblems = append(snap.QueueProblems, QueueProblem{
							Service:   "nzbget",
							ID:        g.NZBID,
							Title:     g.NZBName,
							Status:    g.Status,
							Reason:    fmt.Sprintf("NZBGet item status=%s health=%d", g.Status, g.Health),
							FixAction: FixActionNZBGetResume,
						})
					}
				}
			}
			var histResp struct {
				Result []struct {
					NZBID        int    `json:"NZBID"`
					Name         string `json:"Name"`
					Status       string `json:"Status"`
					ParStatus    string `json:"ParStatus"`
					UnpackStatus string `json:"UnpackStatus"`
				} `json:"result"`
			}
			if err := a.nzbgetRPC(ctx, cfg, "history", []any{false}, &histResp); err == nil {
				checked := 0
				for _, h := range histResp.Result {
					if checked >= 30 {
						break
					}
					checked++
					stUp := strings.ToUpper(h.Status)
					parFail := strings.EqualFold(h.ParStatus, "FAILURE")
					unpackFail := strings.EqualFold(h.UnpackStatus, "FAILURE")
					if strings.HasPrefix(stUp, "FAILURE") || parFail || unpackFail {
						reason := fmt.Sprintf("NZBGet history failure: status=%s par=%s unpack=%s", h.Status, h.ParStatus, h.UnpackStatus)
						snap.QueueProblems = append(snap.QueueProblems, QueueProblem{
							Service:   "nzbget",
							ID:        h.NZBID,
							Title:     h.Name,
							Status:    h.Status,
							Reason:    reason,
							FixAction: FixActionNZBGetRetry,
						})
					}
				}
			}
		}
	}

	return snap, nil
}

func (a *ArrAcquisitionProvider) ListProfilesAndFolders(ctx context.Context, mediaType string) (*ArrOptions, error) {
	cfg := a.resolver.Resolve(ctx)
	service := "radarr"
	baseURL, apiKey := cfg.RadarrURL, cfg.RadarrAPIKey
	if mediaType == "tv" {
		service = "sonarr"
		baseURL, apiKey = cfg.SonarrURL, cfg.SonarrAPIKey
	}
	opts := &ArrOptions{
		Service:         service,
		Configured:      baseURL != "" && apiKey != "",
		QualityProfiles: []ArrQualityProfile{},
		RootFolders:     []ArrRootFolder{},
	}
	if !opts.Configured {
		return opts, nil
	}
	if err := a.arrRequest(ctx, http.MethodGet, baseURL, apiKey, "/api/v3/qualityprofile", nil, &opts.QualityProfiles); err != nil {
		return opts, err
	}
	if err := a.arrRequest(ctx, http.MethodGet, baseURL, apiKey, "/api/v3/rootfolder", nil, &opts.RootFolders); err != nil {
		return opts, err
	}
	return opts, nil
}

func (a *ArrAcquisitionProvider) RequestTitle(ctx context.Context, req RequestTitleInput) (*RequestTitleResult, error) {
	cfg := a.resolver.Resolve(ctx)
	if req.MediaType == "tv" {
		if cfg.SonarrURL == "" || cfg.SonarrAPIKey == "" {
			return nil, fmt.Errorf("Sonarr is not configured yet. Configure SONARR_URL and SONARR_API_KEY in Settings -> Integrations.")
		}
		var lookup []map[string]any
		if err := a.arrRequest(ctx, http.MethodGet, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/series/lookup?term=tmdb:"+strconv.Itoa(req.TMDBID), nil, &lookup); err != nil {
			return nil, fmt.Errorf("sonarr lookup failed: %w", err)
		}
		if len(lookup) == 0 {
			return nil, fmt.Errorf("series not found in Sonarr lookup for TMDB ID %d", req.TMDBID)
		}
		series := lookup[0]
		profileID := req.QualityProfileID
		rootFolder := req.RootFolderPath
		if profileID == 0 || rootFolder == "" {
			opts, err := a.ListProfilesAndFolders(ctx, "tv")
			if err == nil {
				if profileID == 0 && len(opts.QualityProfiles) > 0 {
					profileID = opts.QualityProfiles[0].ID
				}
				if rootFolder == "" && len(opts.RootFolders) > 0 {
					rootFolder = opts.RootFolders[0].Path
				}
			}
		}
		series["qualityProfileId"] = profileID
		series["rootFolderPath"] = rootFolder
		series["monitored"] = true
		series["addOptions"] = map[string]any{
			"searchForMissingEpisodes": req.SearchNow,
		}
		var created struct {
			ID    int    `json:"id"`
			Title string `json:"title"`
		}
		if err := a.arrRequest(ctx, http.MethodPost, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/series", series, &created); err != nil {
			return nil, fmt.Errorf("sonarr add series failed: %w", err)
		}
		return &RequestTitleResult{
			Service:    "sonarr",
			ExternalID: created.ID,
			Status:     "requested",
			Message:    fmt.Sprintf("Added %q to Sonarr and started search.", created.Title),
		}, nil
	}

	// Movie -> Radarr
	if cfg.RadarrURL == "" || cfg.RadarrAPIKey == "" {
		return nil, fmt.Errorf("Radarr is not configured yet. Configure RADARR_URL and RADARR_API_KEY in Settings -> Integrations.")
	}
	var movie map[string]any
	if err := a.arrRequest(ctx, http.MethodGet, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/movie/lookup/tmdb?tmdbId="+strconv.Itoa(req.TMDBID), nil, &movie); err != nil {
		return nil, fmt.Errorf("radarr lookup failed: %w", err)
	}
	profileID := req.QualityProfileID
	rootFolder := req.RootFolderPath
	if profileID == 0 || rootFolder == "" {
		opts, err := a.ListProfilesAndFolders(ctx, "movie")
		if err == nil {
			if profileID == 0 && len(opts.QualityProfiles) > 0 {
				profileID = opts.QualityProfiles[0].ID
			}
			if rootFolder == "" && len(opts.RootFolders) > 0 {
				rootFolder = opts.RootFolders[0].Path
			}
		}
	}
	movie["qualityProfileId"] = profileID
	movie["rootFolderPath"] = rootFolder
	movie["monitored"] = true
	movie["addOptions"] = map[string]any{
		"searchForMovie": req.SearchNow,
	}
	var created struct {
		ID    int    `json:"id"`
		Title string `json:"title"`
	}
	if err := a.arrRequest(ctx, http.MethodPost, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/movie", movie, &created); err != nil {
		return nil, fmt.Errorf("radarr add movie failed: %w", err)
	}
	return &RequestTitleResult{
		Service:    "radarr",
		ExternalID: created.ID,
		Status:     "requested",
		Message:    fmt.Sprintf("Added %q to Radarr and started search.", created.Title),
	}, nil
}

func (a *ArrAcquisitionProvider) TriggerSearch(ctx context.Context, service string, externalID int) error {
	cfg := a.resolver.Resolve(ctx)
	switch service {
	case "radarr":
		if cfg.RadarrURL == "" || cfg.RadarrAPIKey == "" {
			return fmt.Errorf("radarr not configured")
		}
		body := map[string]any{"name": "MissingMoviesSearch"}
		if externalID > 0 {
			body = map[string]any{"name": "MoviesSearch", "movieIds": []int{externalID}}
		}
		return a.arrRequest(ctx, http.MethodPost, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/command", body, nil)
	case "sonarr":
		if cfg.SonarrURL == "" || cfg.SonarrAPIKey == "" {
			return fmt.Errorf("sonarr not configured")
		}
		body := map[string]any{"name": "MissingEpisodeSearch"}
		if externalID > 0 {
			body = map[string]any{"name": "SeriesSearch", "seriesId": externalID}
		}
		return a.arrRequest(ctx, http.MethodPost, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/command", body, nil)
	default:
		return fmt.Errorf("unsupported acquisition service %q", service)
	}
}

func (a *ArrAcquisitionProvider) TriggerRefresh(ctx context.Context, service string, _ string) error {
	cfg := a.resolver.Resolve(ctx)
	if (service == "" || service == "radarr") && cfg.RadarrURL != "" && cfg.RadarrAPIKey != "" {
		_ = a.arrRequest(ctx, http.MethodPost, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/command", map[string]any{"name": "RefreshMovie"}, nil)
	}
	if (service == "" || service == "sonarr") && cfg.SonarrURL != "" && cfg.SonarrAPIKey != "" {
		_ = a.arrRequest(ctx, http.MethodPost, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/command", map[string]any{"name": "RefreshSeries"}, nil)
	}
	return nil
}

// BlocklistAndReplace deletes a bad/CAM/corrupt release file in Radarr or Sonarr,
// marks its latest grab history item failed/blocklisted, and immediately triggers a replacement search.
func (a *ArrAcquisitionProvider) BlocklistAndReplace(ctx context.Context, service string, externalID int, fileID int) (string, error) {
	cfg := a.resolver.Resolve(ctx)
	switch service {
	case "radarr":
		if cfg.RadarrURL == "" || cfg.RadarrAPIKey == "" {
			return "", fmt.Errorf("radarr not configured")
		}
		if fileID > 0 {
			_ = a.arrRequest(ctx, http.MethodDelete, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/moviefile/"+strconv.Itoa(fileID), nil, nil)
		}
		if externalID > 0 {
			var hist []struct {
				ID        int    `json:"id"`
				EventType string `json:"eventType"`
			}
			if err := a.arrRequest(ctx, http.MethodGet, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/history/movie?movieId="+strconv.Itoa(externalID), nil, &hist); err == nil {
				for _, h := range hist {
					if strings.EqualFold(h.EventType, "grabbed") {
						_ = a.arrRequest(ctx, http.MethodPost, cfg.RadarrURL, cfg.RadarrAPIKey, "/api/v3/history/failed/"+strconv.Itoa(h.ID), nil, nil)
						break
					}
				}
			}
			if err := a.TriggerSearch(ctx, "radarr", externalID); err != nil {
				return "", err
			}
		}
		return "Deleted bad file, blocklisted release in Radarr, and triggered replacement search.", nil

	case "sonarr":
		if cfg.SonarrURL == "" || cfg.SonarrAPIKey == "" {
			return "", fmt.Errorf("sonarr not configured")
		}
		if fileID > 0 {
			_ = a.arrRequest(ctx, http.MethodDelete, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/episodefile/"+strconv.Itoa(fileID), nil, nil)
		}
		if externalID > 0 {
			var hist []struct {
				ID        int    `json:"id"`
				EventType string `json:"eventType"`
			}
			if err := a.arrRequest(ctx, http.MethodGet, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/history/series?seriesId="+strconv.Itoa(externalID), nil, &hist); err == nil {
				for _, h := range hist {
					if strings.EqualFold(h.EventType, "grabbed") {
						_ = a.arrRequest(ctx, http.MethodPost, cfg.SonarrURL, cfg.SonarrAPIKey, "/api/v3/history/failed/"+strconv.Itoa(h.ID), nil, nil)
						break
					}
				}
			}
			if err := a.TriggerSearch(ctx, "sonarr", externalID); err != nil {
				return "", err
			}
		}
		return "Deleted bad file, blocklisted release in Sonarr, and triggered replacement search.", nil

	default:
		return "", fmt.Errorf("unsupported service %q for blocklist & replace", service)
	}
}

func (a *ArrAcquisitionProvider) NZBGetAction(ctx context.Context, action string, nzbID int) error {
	cfg := a.resolver.Resolve(ctx)
	switch action {
	case FixActionNZBGetResume:
		if nzbID > 0 {
			return a.nzbgetRPC(ctx, cfg, "editqueue", []any{"GroupResume", "", []int{nzbID}}, nil)
		}
		return a.nzbgetRPC(ctx, cfg, "resumedownload", nil, nil)
	case FixActionNZBGetRetry:
		if nzbID <= 0 {
			return fmt.Errorf("nzb_id required for retry")
		}
		return a.nzbgetRPC(ctx, cfg, "editqueue", []any{"HistoryReturn", "", []int{nzbID}}, nil)
	default:
		return fmt.Errorf("unsupported nzbget action %q", action)
	}
}
