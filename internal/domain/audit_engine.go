package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jaymart1983/homelab-ops/platform/pkg/ai"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
	"github.com/jaymart1983/media/internal/usenet"
)

// MediaAuditEngine implements AuditEngine combining 100% native local library & media_files compliance,
// deep integrity checks, MKV subtitle hygiene, Native Go Usenet Engine health, Intel QSV Transcoder stats,
// Gemini AI triage (with deterministic fallback), and native 1-click fixes.
type MediaAuditEngine struct {
	store      Store
	resolver   *SettingsResolver
	transcoder *TranscodeManager
	usenetMgr  *usenet.Manager
	pipeline   *CinemaPipeline
	broker     *sse.Broker
	httpClient *http.Client
	geminiBase string
}

// NewMediaAuditEngine builds a 100% native MediaAuditEngine.
func NewMediaAuditEngine(
	store Store,
	resolver *SettingsResolver,
	transcoder *TranscodeManager,
	usenetMgr *usenet.Manager,
	pipeline *CinemaPipeline,
	broker *sse.Broker,
	httpClient *http.Client,
) *MediaAuditEngine {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 25 * time.Second}
	}
	return &MediaAuditEngine{
		store:      store,
		resolver:   resolver,
		transcoder: transcoder,
		usenetMgr:  usenetMgr,
		pipeline:   pipeline,
		broker:     broker,
		httpClient: httpClient,
		geminiBase: "https://generativelanguage.googleapis.com/v1beta",
	}
}

func (e *MediaAuditEngine) Name() string { return "gemini-media-audit" }

func (e *MediaAuditEngine) RunAudit(ctx context.Context, trigger string, userID string) (*AuditRunDetail, error) {
	if trigger == "" {
		trigger = "manual"
	}
	run := &AuditRun{
		ID:          uuid.NewString(),
		Trigger:     trigger,
		Status:      "running",
		AIProvider:  "deterministic",
		TriggeredBy: userID,
		StartedAt:   time.Now().UTC(),
		Metrics:     map[string]any{},
	}
	if err := e.store.CreateAuditRun(ctx, run); err != nil {
		return nil, err
	}

	findings := make([]AuditFinding, 0)
	addFinding := func(category, severity, title, detail, targetRef, fixAction string, fixPayload map[string]any) {
		findings = append(findings, AuditFinding{
			ID:         uuid.NewString(),
			RunID:      run.ID,
			Category:   category,
			Severity:   severity,
			Title:      title,
			Detail:     detail,
			TargetRef:  targetRef,
			FixAction:  fixAction,
			FixPayload: fixPayload,
			CreatedAt:  time.Now().UTC(),
		})
	}

	// 1. Local Cinema Library inventory (core.library_items)
	allLibItems, _ := e.store.ListLibraryItems(ctx, "all", "", 50000)
	libByPath := make(map[string]CinemaLibraryItem, len(allLibItems))
	moviesCount := 0
	tvEpCount := 0
	tvShowKeys := make(map[string]struct{})
	for _, it := range allLibItems {
		if it.FilePath != "" {
			libByPath[it.FilePath] = it
		}
		if it.MediaType == "tv" {
			tvEpCount++
			k := strings.ToLower(strings.TrimSpace(it.Title))
			if it.TMDBID > 0 {
				k = fmt.Sprintf("tmdb:%d", it.TMDBID)
			}
			tvShowKeys[k] = struct{}{}
		} else {
			moviesCount++
		}
	}
	showsCount := len(tvShowKeys)

	// 2. Local media_files compliance: integrity, zero-block/ffprobe/decode, HEVC, HE-AAC 5.1, default audio, MKV subtitles, CAM/TS
	stats, _ := e.store.GetTranscodeStats(ctx)
	caps := TranscodeCapabilities{}
	if e.transcoder != nil && e.transcoder.engine != nil {
		caps = e.transcoder.engine.Capabilities(ctx)
	}
	allScannedFiles, _, _ := e.store.ListMediaFiles(ctx, "all", "", 150, 0)
	subtitleMismatchCount := 0
	corruptCount := 0
	camTSCount := 0
	integrityChecked := 0

	for _, f := range allScannedFiles {
		hasHEAAC := false
		hasMissingDef := false
		hasNonHEVC := false
		hasSubMismatch := false
		for _, fl := range f.ComplianceFlags {
			switch fl {
			case FlagHEAAC51:
				hasHEAAC = true
			case FlagMissingDefaultAudio:
				hasMissingDef = true
			case FlagNonHEVC:
				hasNonHEVC = true
			case FlagSubtitleMismatch:
				hasSubMismatch = true
			}
		}

		// Subtitle hygiene check (forced-English MKV header policy via mkvpropedit)
		subs := ExtractSubtitleStreamsFromProbe(f.ProbeJSON)
		if subNeeds, _, subSummary := EvaluateSubtitleHygiene(subs); subNeeds || hasSubMismatch {
			subtitleMismatchCount++
			detail := subSummary
			if detail == "" {
				detail = "MKV subtitle default/forced flags diverge from forced-English policy."
			}
			addFinding("subtitles", "warning",
				"MKV subtitle flag mismatch: "+f.FileName,
				detail+" (Zero-remux fix via mkvpropedit.)",
				f.RelPath, FixActionFixSubtitles, map[string]any{"file_id": f.ID},
			)
		}

		// Filename CAM/TS detection + 6-frame contact sheet preview + native blocklist & re-grab
		if isCAM, reason := DetectCAMTSRelease(f.FileName, "", ""); isCAM {
			camTSCount++
			fixAct := FixActionNone
			payload := map[string]any{
				"file_id":           f.ID,
				"release_title":     f.FileName,
				"contact_sheet_url": "/api/audit/contact-sheet?file_id=" + url.QueryEscape(f.ID),
			}
			if li, ok := libByPath[f.FilePath]; ok && li.TMDBID > 0 {
				fixAct = FixActionUsenetBlocklistRegrab
				payload["media_type"] = li.MediaType
				payload["tmdb_id"] = li.TMDBID
				payload["title"] = li.Title
				payload["year"] = li.Year
				payload["season"] = li.SeasonNumber
				payload["episode"] = li.EpisodeNumber
			}
			addFinding("library", "critical",
				"Suspected CAM/TS release on disk: "+f.FileName,
				reason+". Inspect 6-frame contact sheet preview or blocklist & re-grab via Native Usenet.",
				f.RelPath, fixAct, payload,
			)
		}

		// Deep file integrity check (existence, sparse/all-zero, ffprobe errors, multi-point ffmpeg decode)
		if integrityChecked < 20 {
			if _, statErr := os.Stat(f.FilePath); statErr == nil {
				integrityChecked++
				chk := CheckFileIntegrity(ctx, "ffmpeg", "ffprobe", f.FilePath, f.DurationSec, 0)
				if !chk.Healthy {
					corruptCount++
					fixAct := FixActionNone
					payload := map[string]any{"file_id": f.ID, "release_title": f.FileName}
					if li, ok := libByPath[f.FilePath]; ok && li.TMDBID > 0 {
						fixAct = FixActionUsenetBlocklistRegrab
						payload["media_type"] = li.MediaType
						payload["tmdb_id"] = li.TMDBID
						payload["title"] = li.Title
						payload["year"] = li.Year
						payload["season"] = li.SeasonNumber
						payload["episode"] = li.EpisodeNumber
					}
					addFinding("integrity", "critical",
						"File integrity failure: "+f.FileName,
						chk.Summary,
						f.RelPath, fixAct, payload,
					)
				}
			}
		}

		if hasHEAAC {
			addFinding("transcode", "critical",
				"Incompatible HE-AAC 5.1 audio: "+f.FileName,
				fmt.Sprintf("%s uses HE-AAC %dch audio which breaks direct-play surround on many clients. Normalize to EAC3 5.1 @ 384 kbps.", f.RelPath, f.AudioChannels),
				f.RelPath, FixActionQueueTranscode, map[string]any{"file_id": f.ID},
			)
		} else if hasMissingDef {
			addFinding("transcode", "warning",
				"Missing default English audio flag: "+f.FileName,
				fmt.Sprintf("%s has %d audio tracks without disposition:a:0 default on the primary English track.", f.RelPath, len(f.AudioStreams)),
				f.RelPath, FixActionQueueTranscode, map[string]any{"file_id": f.ID},
			)
		} else if hasNonHEVC && f.SizeBytes >= 3<<30 {
			addFinding("transcode", "warning",
				fmt.Sprintf("Large non-HEVC file (%.1f GB): %s", float64(f.SizeBytes)/float64(1<<30), f.FileName),
				fmt.Sprintf("%s is encoded in %s (%dx%d). Transcoding to HEVC via Intel QSV can reclaim significant storage.", f.RelPath, strings.ToUpper(f.VideoCodec), f.Width, f.Height),
				f.RelPath, FixActionQueueTranscode, map[string]any{"file_id": f.ID},
			)
		}
	}

	// 3. Native Go Usenet Engine health (core.usenet_jobs + NNTP pool status)
	usenetServersCount := 0
	usenetActiveJobs := 0
	usenetQueuedJobs := 0
	usenetFailedJobs := 0
	usenetPaused := false
	if e.usenetMgr != nil {
		uStats, uQueue, uHist := e.usenetMgr.StatusSnapshot(ctx)
		usenetServersCount = uStats.ServersCount
		usenetActiveJobs = uStats.ActiveJobs
		usenetQueuedJobs = uStats.QueuedJobs
		usenetPaused = uStats.Paused

		if usenetServersCount == 0 {
			addFinding("usenet", "warning",
				"No Usenet NNTP servers configured",
				"Add a primary NNTP provider under Downloads -> Usenet Servers & Indexers to enable native downloads.",
				"usenet", FixActionNone, nil,
			)
		}
		if usenetPaused && (len(uQueue) > 0 || usenetQueuedJobs > 0) {
			addFinding("usenet", "warning",
				"Native Usenet queue is paused",
				fmt.Sprintf("Built-in Usenet engine is paused with %d queued job(s).", len(uQueue)),
				"usenet", FixActionUsenetResume, map[string]any{},
			)
		}

		// Inspect recent failed Usenet jobs (missing articles, PAR2 failures, unpack failures)
		for _, job := range uHist {
			if job.Status == usenet.StatusFailed {
				usenetFailedJobs++
				if usenetFailedJobs > 15 {
					continue
				}
				reason := job.ErrorMessage
				if reason == "" {
					reason = "Download or PAR2/unpack verification failed"
				}
				if job.FailedArticles > 0 && job.TotalArticles > 0 {
					reason = fmt.Sprintf("%s (%d/%d missing articles)", reason, job.FailedArticles, job.TotalArticles)
				}
				fixAction := FixActionUsenetRetry
				payload := map[string]any{
					"job_id":        job.ID,
					"media_type":    job.MediaType,
					"tmdb_id":       job.TMDBID,
					"title":         job.Title,
					"release_title": job.ReleaseTitle,
					"indexer_name":  job.IndexerName,
					"season":        job.SeasonNumber,
					"episode":       job.EpisodeNumber,
				}
				if job.TMDBID > 0 && (strings.Contains(strings.ToLower(reason), "article") || strings.Contains(strings.ToLower(reason), "par2") || strings.Contains(strings.ToLower(reason), "unpack")) {
					fixAction = FixActionUsenetBlocklistRegrab
				}
				addFinding("usenet", "critical",
					"Native Usenet job failed: "+job.Title,
					reason,
					job.ReleaseTitle, fixAction, payload,
				)
			}
		}
	}

	// 4. Native QSV Transcode jobs health (core.transcode_jobs)
	failedTranscodeJobs, _ := e.store.ListTranscodeJobs(ctx, JobStatusFailed, 15)
	for _, tj := range failedTranscodeJobs {
		detail := tj.ErrorMessage
		if detail == "" {
			detail = "Transcode job failed during execution"
		}
		fixAct := FixActionNone
		payload := map[string]any{"job_id": tj.ID}
		if tj.FileID != "" {
			fixAct = FixActionQueueTranscode
			payload["file_id"] = tj.FileID
		}
		addFinding("transcode", "warning",
			"Failed transcode job: "+tj.FilePath,
			detail,
			tj.FilePath, fixAct, payload,
		)
	}

	// Tally counts
	criticalCount, warningCount := 0, 0
	for _, f := range findings {
		switch f.Severity {
		case "critical":
			criticalCount++
		case "warning":
			warningCount++
		}
	}

	metrics := map[string]any{
		"library_movies_count":     moviesCount,
		"library_shows_count":      showsCount,
		"library_episodes_count":   tvEpCount,
		"library_total_items":      len(allLibItems),
		"total_files":              stats.TotalFiles,
		"needs_transcode_count":    stats.NeedsTranscodeCount,
		"he_aac_51_count":          stats.HEAAC51Count,
		"missing_default_count":    stats.MissingDefaultCount,
		"non_hevc_count":           stats.NonHEVCCount,
		"subtitle_mismatch_count":  subtitleMismatchCount,
		"cam_ts_count":             camTSCount,
		"corrupt_count":            corruptCount,
		"total_bytes_saved":        stats.TotalBytesSaved,
		"transcode_qsv_available":  caps.QSVAvailable,
		"transcode_active_encoder": caps.ActiveEncoder,
		"transcode_running_jobs":   stats.RunningJobs,
		"transcode_queued_jobs":    stats.QueuedJobs,
		"transcode_failed_jobs":    stats.FailedJobs,
		"usenet_servers_count":     usenetServersCount,
		"usenet_active_jobs":       usenetActiveJobs,
		"usenet_queued_jobs":       usenetQueuedJobs,
		"usenet_failed_jobs":       usenetFailedJobs,
		"usenet_paused":            usenetPaused,
	}

	// 5. AI Triage (agy bridge primary with Gemini fallback, graceful deterministic fallback)
	aiProvider := "deterministic"
	summary, recs := buildDeterministicSummary(stats, moviesCount, showsCount, tvEpCount, usenetServersCount, usenetFailedJobs, usenetPaused, subtitleMismatchCount, corruptCount, findings, criticalCount, warningCount)
	cfg := e.resolver.Resolve(ctx)
	if ai.IsConfigured(cfg.GeminiAPIKey) {
		if aiSummary, aiRecs, usedProvider, err := e.generateGeminiTriage(ctx, cfg, userID, metrics, findings); err == nil && strings.TrimSpace(aiSummary) != "" {
			if usedProvider != "" {
				aiProvider = usedProvider
			} else {
				aiProvider = "gemini"
			}
			summary = aiSummary
			if len(aiRecs) > 0 {
				recs = aiRecs
			}
		}
	}

	now := time.Now().UTC()
	run.Status = "completed"
	run.AIProvider = aiProvider
	run.ExecutiveSummary = summary
	run.Recommendations = recs
	run.Metrics = metrics
	run.FindingsCount = len(findings)
	run.CriticalCount = criticalCount
	run.WarningCount = warningCount
	run.CompletedAt = &now

	if err := e.store.InsertAuditFindings(ctx, findings); err != nil {
		return nil, err
	}
	if err := e.store.UpdateAuditRun(ctx, run); err != nil {
		return nil, err
	}

	detail := &AuditRunDetail{Run: *run, Findings: findings}
	if e.broker != nil {
		e.broker.Broadcast(sse.Event{Type: "audit.completed", Data: run})
	}
	return detail, nil
}

func buildDeterministicSummary(
	stats TranscodeStats,
	moviesCount, showsCount, tvEpCount int,
	usenetServers, usenetFailed int,
	usenetPaused bool,
	subtitleMismatchCount, corruptCount int,
	findings []AuditFinding,
	critical, warnings int,
) (string, []string) {
	var parts []string
	if critical == 0 && warnings == 0 {
		parts = append(parts, "Your 100% native media stack (Local Library, Built-in Go Usenet Engine, Intel QSV Transcoder, and ffprobe compliance) looks healthy with zero critical or warning findings.")
	} else {
		parts = append(parts, fmt.Sprintf("Native media audit identified %d critical and %d warning finding(s) across %d total item(s).", critical, warnings, len(findings)))
	}
	parts = append(parts, fmt.Sprintf("Local library holds %d movie(s) and %d TV show(s) (%d episodes).", moviesCount, showsCount, tvEpCount))
	if stats.TotalFiles > 0 {
		parts = append(parts, fmt.Sprintf("Local ffprobe index covers %d file(s): %d non-HEVC, %d HE-AAC 5.1 audio incompatibilities, %d missing default English audio flags, and %d MKV subtitle mismatches.",
			stats.TotalFiles, stats.NonHEVCCount, stats.HEAAC51Count, stats.MissingDefaultCount, subtitleMismatchCount))
	} else {
		parts = append(parts, "No local media files have been scanned by ffprobe yet — run a Library Scan in /transcode to audit codecs, audio tracks, and subtitles.")
	}
	if usenetPaused {
		parts = append(parts, "Built-in Native Usenet queue is currently paused.")
	} else if usenetFailed > 0 {
		parts = append(parts, fmt.Sprintf("Native Usenet engine has %d failed download job(s) ready for retry or blocklist re-grab.", usenetFailed))
	}

	recs := make([]string, 0, 5)
	if corruptCount > 0 {
		recs = append(recs, fmt.Sprintf("Inspect and replace %d file(s) with integrity/decode failures.", corruptCount))
	}
	if stats.HEAAC51Count > 0 {
		recs = append(recs, fmt.Sprintf("Queue Intel QSV transcode normalization to EAC3 5.1 @ 384 kbps for %d HE-AAC 5.1 file(s).", stats.HEAAC51Count))
	}
	if stats.MissingDefaultCount > 0 {
		recs = append(recs, fmt.Sprintf("Fix disposition:a:0 default on %d file(s) missing a default English audio track.", stats.MissingDefaultCount))
	}
	if subtitleMismatchCount > 0 {
		recs = append(recs, fmt.Sprintf("Apply zero-remux mkvpropedit forced-English subtitle header fix on %d MKV file(s).", subtitleMismatchCount))
	}
	if usenetPaused {
		recs = append(recs, "Resume the Built-in Native Usenet queue to unblock pending downloads.")
	}
	if usenetFailed > 0 {
		recs = append(recs, fmt.Sprintf("Use 1-click Blocklist & Re-grab or Retry on %d failed Usenet job(s).", usenetFailed))
	}
	if usenetServers == 0 {
		recs = append(recs, "Configure a primary Usenet NNTP server under Downloads -> Usenet Servers & Indexers.")
	}
	if len(recs) == 0 {
		recs = append(recs, "Continue daily scheduled audits; no immediate remediation required.")
	}
	return strings.Join(parts, " "), recs
}

func (e *MediaAuditEngine) generateGeminiTriage(ctx context.Context, cfg IntegrationConfig, userID string, metrics map[string]any, findings []AuditFinding) (string, []string, string, error) {
	model := cfg.GeminiModel
	if model == "" {
		model = "gemini-2.5-flash"
	}
	trimmedFindings := findings
	if len(trimmedFindings) > 30 {
		trimmedFindings = trimmedFindings[:30]
	}
	snapshotJSON, _ := json.Marshal(map[string]any{
		"metrics":  metrics,
		"findings": trimmedFindings,
	})
	prompt := "You are the Native Media Stack SRE & Transcode Auditor. Analyze this JSON audit snapshot for our 100% native media stack (Local Cinema Library, Built-in Go Usenet NNTP Engine, Intel QSV HEVC/EAC3 Transcoder, mkvpropedit forced-English subtitle hygiene, and file integrity checks). Return strictly valid JSON with keys `executive_summary` (2-4 crisp plain-English sentences) and `recommendations` (array of 3-5 concise prioritized action items). Snapshot:\n" + string(snapshotJSON)

	reqBody, _ := json.Marshal(map[string]any{
		"contents": []map[string]any{
			{"parts": []map[string]string{{"text": prompt}}},
		},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"temperature":      0.2,
		},
	})

	opts := ai.GeminiCallOptions{
		Config: ai.Config{
			GeminiBaseURL: e.geminiBase,
		},
		AppSlug:      "media",
		UserID:       strings.TrimSpace(userID),
		ThreadID:     "",
		GeminiAPIKey: strings.TrimSpace(cfg.GeminiAPIKey),
		HTTPClient:   e.httpClient,
	}
	raw, err := ai.DoGeminiGenerateContent(ctx, opts, model, reqBody)
	if err != nil {
		return "", nil, "", err
	}
	if raw == nil || raw.StatusCode < 200 || raw.StatusCode >= 300 {
		code := 0
		if raw != nil {
			code = raw.StatusCode
		}
		return "", nil, "", fmt.Errorf("ai triage HTTP %d", code)
	}
	rawText, err := ai.ExtractGeminiText(raw.Body)
	if err != nil {
		return "", nil, raw.Provider, err
	}
	rawText = strings.TrimSpace(rawText)
	rawText = strings.TrimPrefix(rawText, "```json")
	rawText = strings.TrimPrefix(rawText, "```")
	rawText = strings.TrimSuffix(rawText, "```")
	rawText = strings.TrimSpace(rawText)
	if rawText == "" {
		return "", nil, raw.Provider, fmt.Errorf("empty ai response")
	}
	var out struct {
		ExecutiveSummary string   `json:"executive_summary"`
		Recommendations  []string `json:"recommendations"`
	}
	if err := json.Unmarshal([]byte(rawText), &out); err != nil {
		return rawText, nil, raw.Provider, nil
	}
	return out.ExecutiveSummary, out.Recommendations, raw.Provider, nil
}

func (e *MediaAuditEngine) ApplyFix(ctx context.Context, finding *AuditFinding, userID string) (*FixResult, error) {
	res := &FixResult{
		FindingID: finding.ID,
		Action:    finding.FixAction,
	}

	payloadInt := func(key string) int {
		if finding.FixPayload == nil {
			return 0
		}
		switch v := finding.FixPayload[key].(type) {
		case float64:
			return int(v)
		case int:
			return v
		default:
			return 0
		}
	}
	payloadStr := func(key string) string {
		if finding.FixPayload == nil {
			return ""
		}
		if s, ok := finding.FixPayload[key].(string); ok {
			return s
		}
		return ""
	}

	switch finding.FixAction {
	case FixActionQueueTranscode:
		fid := payloadStr("file_id")
		if fid == "" {
			return nil, fmt.Errorf("finding missing file_id for transcode fix")
		}
		jobs, err := e.transcoder.EnqueueFiles(ctx, []string{fid}, "", JobModeExecute, userID)
		if err != nil {
			return nil, err
		}
		if len(jobs) == 0 {
			return nil, fmt.Errorf("file no longer found in index")
		}
		res.Success = true
		res.Message = fmt.Sprintf("Queued QSV transcode fix job %s (%s).", jobs[0].ID[:8], jobs[0].PlannedAction)

	case FixActionFixSubtitles:
		fid := payloadStr("file_id")
		if fid == "" {
			return nil, fmt.Errorf("finding missing file_id for subtitle fix")
		}
		f, err := e.store.GetMediaFile(ctx, fid)
		if err != nil {
			return nil, err
		}
		subs := ExtractSubtitleStreamsFromProbe(f.ProbeJSON)
		msg, err := FixMKVSubtitleFlags(ctx, "mkvpropedit", f.FilePath, subs)
		if err != nil {
			return nil, err
		}
		res.Success = true
		res.Message = msg

	case FixActionUsenetResume:
		if e.usenetMgr == nil {
			return nil, fmt.Errorf("native Usenet engine not initialized")
		}
		e.usenetMgr.ResumeAll(ctx)
		res.Success = true
		res.Message = "Resumed Built-in Native Usenet download queue."

	case FixActionUsenetRetry:
		if e.usenetMgr == nil {
			return nil, fmt.Errorf("native Usenet engine not initialized")
		}
		jobID := payloadStr("job_id")
		if jobID == "" {
			return nil, fmt.Errorf("finding missing job_id for Usenet retry")
		}
		job, err := e.usenetMgr.RetryJob(ctx, jobID)
		if err != nil {
			return nil, err
		}
		res.Success = true
		res.Message = fmt.Sprintf("Re-queued Native Usenet job for %s.", job.Title)

	case FixActionUsenetBlocklistRegrab:
		if e.pipeline == nil {
			return nil, fmt.Errorf("native acquisition pipeline not initialized")
		}
		relTitle := payloadStr("release_title")
		title := payloadStr("title")
		mediaType := payloadStr("media_type")
		if mediaType != "tv" {
			mediaType = "movie"
		}
		tmdbID := payloadInt("tmdb_id")
		season := payloadInt("season")
		episode := payloadInt("episode")
		year := payloadInt("year")
		if relTitle != "" {
			_ = e.store.AddReleaseBlocklist(ctx, &ReleaseBlocklistEntry{
				MediaType:    mediaType,
				TMDBID:       tmdbID,
				Season:       season,
				Episode:      episode,
				ReleaseTitle: relTitle,
				IndexerName:  payloadStr("indexer_name"),
				Reason:       "Blocklisted via AI Media Audit 1-click fix",
			})
		}
		if tmdbID <= 0 && title == "" {
			return nil, fmt.Errorf("finding missing title/tmdb_id for re-grab")
		}
		act, err := e.pipeline.StartDownload(ctx, RequestTitleInput{
			TMDBID:        tmdbID,
			MediaType:     mediaType,
			Title:         title,
			Year:          year,
			SeasonNumber:  season,
			EpisodeNumber: episode,
			SearchNow:     true,
		}, userID)
		if err != nil {
			return nil, err
		}
		res.Success = true
		res.Message = fmt.Sprintf("Blocklisted bad release and queued native Usenet re-grab for %s (activity %s).", act.Title, act.ID[:8])

	default:
		return nil, fmt.Errorf("finding has no automated 1-click fix action")
	}

	_ = e.store.ResolveAuditFinding(ctx, finding.ID)
	return res, nil
}
