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
		Description:   "Inspect Plex, Sonarr, Radarr, NZBGet, and local ffprobe library status, or search whether a title exists locally.",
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
			plexHealth := s.library.Health(ctx)
			acqSnap, _ := s.acquisition.StatusSnapshot(ctx)
			stats, _ := s.store.GetTranscodeStats(ctx)
			resp := map[string]any{
				"plex":            plexHealth,
				"acquisition":     acqSnap,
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
		Description:   "Request a movie (Radarr) or TV series (Sonarr) by TMDB ID and record the request.",
		RequiredScope: mcp.ScopeWrite,
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"tmdb_id", "media_type"},
			"properties": map[string]any{
				"tmdb_id":            map[string]any{"type": "integer"},
				"media_type":         map[string]any{"type": "string", "enum": []string{"movie", "tv"}},
				"title":              map[string]any{"type": "string"},
				"year":               map[string]any{"type": "integer"},
				"quality_profile_id": map[string]any{"type": "integer"},
				"root_folder_path":   map[string]any{"type": "string"},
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
			res, err := s.acquisition.RequestTitle(ctx, in)
			if err != nil {
				return nil, err
			}
			uid := "mcp"
			if p != nil && p.UserID != "" {
				uid = p.UserID
			}
			mr := &MediaRequest{
				UserID:           uid,
				TMDBID:           in.TMDBID,
				MediaType:        in.MediaType,
				Title:            in.Title,
				Year:             in.Year,
				TargetService:    res.Service,
				ExternalID:       res.ExternalID,
				QualityProfileID: in.QualityProfileID,
				RootFolderPath:   in.RootFolderPath,
				Status:           res.Status,
			}
			_ = s.store.CreateRequest(ctx, mr)
			return map[string]any{"request": mr, "result": res}, nil
		},
	})

	// 4. media_transcode_queue
	srv.RegisterTool(mcp.ToolDefinition{
		Name:          "media_transcode_queue",
		Description:   "Inspect the transcode queue, worker state, and hardware capabilities, or enqueue/control transcode jobs (status, enqueue, dry_run, pause, resume, scan).",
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
		Description:   "Return the latest AI Media Audit executive summary, recommendations, and open findings across Plex, Sonarr, Radarr, NZBGet, and local files.",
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
		Description:   "Run an immediate health audit across local media files, Plex, Sonarr, Radarr, and NZBGet with Gemini AI triage and 1-click fix recommendations.",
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
