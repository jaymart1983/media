package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
)

func (s *Service) registerMCPTools(srv *mcp.Server) {
	// 1. media_discover
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "media_discover",
		Description:   "Browse or search movies and TV shows across major streaming platforms (Netflix, Prime Video, Disney+, Hulu, Max, Apple TV+, Peacock, Paramount+) with live local library status.",
		RequiredScope: mcp.ScopeRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"section":     map[string]any{"type": "string", "enum": []string{"trending", "new", "movies", "tv"}, "description": "Catalog section to browse (default: trending)."},
				"query":       map[string]any{"type": "string", "description": "Optional search query string."},
				"media_type":  map[string]any{"type": "string", "enum": []string{"all", "movie", "tv"}},
				"provider_id": map[string]any{"type": "integer", "description": "Optional TMDB watch provider ID (8=Netflix, 9=Prime, 337=Disney+, 15=Hulu, 1899=Max, 350=Apple TV+, 386=Peacock, 531=Paramount+)."},
				"region":      map[string]any{"type": "string", "description": "Watch region ISO code (default: US)."},
				"page":        map[string]any{"type": "integer"},
			},
		},
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var args struct {
				Section    string `json:"section"`
				Query      string `json:"query"`
				MediaType  string `json:"media_type"`
				ProviderID int    `json:"provider_id"`
				Region     string `json:"region"`
				Page       int    `json:"page"`
			}
			_ = json.Unmarshal(raw, &args)
			res, err := s.catalog.Discover(ctx, DiscoverQuery{
				Section:    args.Section,
				Query:      args.Query,
				MediaType:  args.MediaType,
				ProviderID: args.ProviderID,
				Region:     args.Region,
				Page:       args.Page,
			})
			if err != nil {
				return nil, err
			}
			s.enrichDiscoverItems(ctx, res.Items)
			return res, nil
		},
	})

	// 2. media_library_status
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "media_library_status",
		Description:   "Inspect native local library counts, Built-in Go Usenet Engine status, Intel QSV transcode stats, or search whether a title exists locally.",
		RequiredScope: mcp.ScopeRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query": map[string]any{"type": "string", "description": "Optional title or filename substring to check against indexed local files."},
			},
		},
		Handler: func(ctx context.Context, _ *mcp.Principal, raw json.RawMessage) (any, error) {
			var args struct {
				Query string `json:"query"`
			}
			_ = json.Unmarshal(raw, &args)
			movies, tvEps, _ := s.loadCachedLibrarySnapshot(ctx)
			shows := GroupTVShows(tvEps)
			stats, _ := s.store.GetTranscodeStats(ctx)
			uStats, uQueue, _ := s.usenetMgr.StatusSnapshot(ctx)
			resp := map[string]any{
				"library": map[string]any{
					"movies":   len(movies),
					"shows":    len(shows),
					"episodes": len(tvEps),
				},
				"usenet": map[string]any{
					"engine":             "native_usenet",
					"paused":             uStats.Paused,
					"speed_bps":          uStats.SpeedBPS,
					"active_connections": uStats.ActiveConnections,
					"max_connections":    uStats.MaxConnections,
					"active_jobs":        uStats.ActiveJobs,
					"queued_jobs":        uStats.QueuedJobs,
					"servers_count":      uStats.ServersCount,
					"queue":              uQueue,
				},
				"transcode_stats": stats,
			}
			if q := strings.TrimSpace(args.Query); q != "" {
				files, total, _ := s.store.ListMediaFiles(ctx, "all", q, 20, 0)
				resp["matching_files"] = files
				resp["matching_total"] = total
			}
			return resp, nil
		},
	})

	// 3. media_request_title
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "media_request_title",
		Description:   "Download a movie or TV series by TMDB ID using our Built-in Native Go Usenet Engine + Newznab indexers.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"tmdb_id", "media_type"},
			"properties": map[string]any{
				"tmdb_id":        map[string]any{"type": "integer"},
				"media_type":     map[string]any{"type": "string", "enum": []string{"movie", "tv"}},
				"title":          map[string]any{"type": "string"},
				"year":           map[string]any{"type": "integer"},
				"season_number":  map[string]any{"type": "integer"},
				"episode_number": map[string]any{"type": "integer"},
			},
		},
		Handler: func(ctx context.Context, p *mcp.Principal, raw json.RawMessage) (any, error) {
			var in RequestTitleInput
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, fmt.Errorf("invalid arguments: %w", err)
			}
			if in.TMDBID <= 0 || (in.MediaType != "movie" && in.MediaType != "tv") {
				return nil, fmt.Errorf("tmdb_id and media_type (movie|tv) are required")
			}
			in.SearchNow = true
			uid := "mcp"
			if p != nil && p.UserID != "" {
				uid = p.UserID
			}
			act, err := s.pipeline.StartDownload(ctx, in, uid)
			if err != nil {
				return nil, err
			}
			mr := &MediaRequest{
				UserID:        uid,
				TMDBID:        in.TMDBID,
				MediaType:     in.MediaType,
				Title:         in.Title,
				Year:          in.Year,
				TargetService: "native_usenet",
				Status:        act.Stage,
			}
			_ = s.store.CreateRequest(ctx, mr)
			if s.crossRef != nil {
				s.crossRef.InvalidateLocal()
			}
			return map[string]any{"request": mr, "activity": act}, nil
		},
	})

	// 4. media_transcode_queue
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "media_transcode_queue",
		Description:   "Inspect the transcode queue, worker state, and Intel QSV hardware capabilities, or enqueue/control transcode jobs (status, enqueue, dry_run, pause, resume, scan).",
		RequiredScope: mcp.ScopeRead,
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":            map[string]any{"type": "string", "enum": []string{"status", "enqueue", "dry_run", "pause", "resume", "scan"}, "description": "Action to perform (default: status)."},
				"file_ids":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"all_non_compliant": map[string]any{"type": "boolean"},
				"profile_id":        map[string]any{"type": "string"},
			},
		},
		Handler: func(ctx context.Context, p *mcp.Principal, raw json.RawMessage) (any, error) {
			var args struct {
				Action          string   `json:"action"`
				FileIDs         []string `json:"file_ids"`
				AllNonCompliant bool     `json:"all_non_compliant"`
				ProfileID       string   `json:"profile_id"`
			}
			_ = json.Unmarshal(raw, &args)
			action := strings.ToLower(strings.TrimSpace(args.Action))
			if action == "" || action == "status" {
				stats, _ := s.store.GetTranscodeStats(ctx)
				jobsList, _ := s.store.ListTranscodeJobs(ctx, "", 25)
				return map[string]any{
					"worker":       s.transcoder.State(),
					"capabilities": s.engine.Capabilities(ctx),
					"stats":        stats,
					"jobs":         jobsList,
				}, nil
			}
			if p != nil && !p.HasScope(mcp.ScopeWrite) {
				return nil, mcp.ErrForbidden
			}
			uid := "mcp"
			if p != nil && p.UserID != "" {
				uid = p.UserID
			}
			switch action {
			case "pause":
				return map[string]any{"worker": s.transcoder.SetPaused(true)}, nil
			case "resume":
				return map[string]any{"worker": s.transcoder.SetPaused(false)}, nil
			case "scan":
				indexed, err := s.transcoder.ScanLibrary(ctx)
				if err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "indexed": indexed}, nil
			case "enqueue", "dry_run":
				ids := args.FileIDs
				if args.AllNonCompliant && len(ids) == 0 {
					files, _, _ := s.store.ListMediaFiles(ctx, "needs_transcode", "", 200, 0)
					for _, f := range files {
						ids = append(ids, f.ID)
					}
				}
				mode := JobModeExecute
				if action == "dry_run" {
					mode = JobModeDryRun
				}
				created, err := s.transcoder.EnqueueFiles(ctx, ids, args.ProfileID, mode, uid)
				if err != nil {
					return nil, err
				}
				return map[string]any{"jobs": created, "count": len(created)}, nil
			default:
				return nil, fmt.Errorf("unsupported action %q", action)
			}
		},
	})

	// 5. media_audit_summary
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "media_audit_summary",
		Description:   "Return the latest native AI Media Audit executive summary, recommendations, and open findings across Local Library, Native Usenet Engine, Intel QSV Transcoder, subtitles, and file integrity.",
		RequiredScope: mcp.ScopeRead,
		InputSchema:   map[string]any{"type": "object", "properties": map[string]any{}},
		Handler: func(ctx context.Context, _ *mcp.Principal, _ json.RawMessage) (any, error) {
			detail, err := s.store.GetLatestAuditRun(ctx)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					return map[string]any{"message": "No audit runs recorded yet. Call media_run_audit to run one now."}, nil
				}
				return nil, err
			}
			return detail, nil
		},
	})

	// 6. media_run_audit
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "media_run_audit",
		Description:   "Run an immediate 100% native health audit across Local Library, Built-in Usenet Engine, Intel QSV Transcoder, MKV subtitles, and file integrity with Gemini AI triage.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema:   map[string]any{"type": "object", "properties": map[string]any{}},
		Handler: func(ctx context.Context, p *mcp.Principal, _ json.RawMessage) (any, error) {
			uid := "mcp"
			if p != nil && p.UserID != "" {
				uid = p.UserID
			}
			return s.audit.RunAudit(ctx, "mcp", uid)
		},
	})
}
