package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

// MediaAuditEngine implements AuditEngine combining local compliance, Plex, Sonarr, Radarr,
// NZBGet checks, Gemini AI triage (with deterministic fallback), and 1-click fixes.
type MediaAuditEngine struct {
	store       Store
	resolver    *SettingsResolver
	library     LibraryProvider
	acquisition AcquisitionProvider
	transcoder  *TranscodeManager
	broker      *sse.Broker
	httpClient  *http.Client
	geminiBase  string
}

// NewMediaAuditEngine builds a MediaAuditEngine.
func NewMediaAuditEngine(
	store Store,
	resolver *SettingsResolver,
	library LibraryProvider,
	acquisition AcquisitionProvider,
	transcoder *TranscodeManager,
	broker *sse.Broker,
	httpClient *http.Client,
) *MediaAuditEngine {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 25 * time.Second}
	}
	return &MediaAuditEngine{
		store:       store,
		resolver:    resolver,
		library:     library,
		acquisition: acquisition,
		transcoder:  transcoder,
		broker:      broker,
		httpClient:  httpClient,
		geminiBase:  "https://generativelanguage.googleapis.com/v1beta",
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

	// 1. Local library codec, audio, subtitle hygiene, CAM/TS, and deep integrity checks
	stats, _ := e.store.GetTranscodeStats(ctx)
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

		// Subtitle hygiene check (forced-English MKV header policy)
		subs := ExtractSubtitleStreamsFromProbe(f.ProbeJSON)
		if subNeeds, _, subSummary := EvaluateSubtitleHygiene(subs); subNeeds || hasSubMismatch {
			subtitleMismatchCount++
			detail := subSummary
			if detail == "" {
				detail = "MKV subtitle default/forced flags diverge from forced-English policy."
			}
			addFinding("transcode", "warning",
				"MKV subtitle flag mismatch: "+f.FileName,
				detail+" (Zero-remux fix via mkvpropedit.)",
				f.RelPath, FixActionFixSubtitles, map[string]any{"file_id": f.ID},
			)
		}

		// Filename CAM/TS detection + contact sheet preview
		if isCAM, reason := DetectCAMTSRelease(f.FileName, "", ""); isCAM {
			camTSCount++
			addFinding("radarr", "critical",
				"Suspected CAM/TS release on disk: "+f.FileName,
				reason+". Inspect 6-frame contact sheet preview or trigger Blocklist & Replace.",
				f.RelPath, FixActionNone, map[string]any{
					"file_id":           f.ID,
					"contact_sheet_url": "/api/audit/contact-sheet?file_id=" + url.QueryEscape(f.ID),
				},
			)
		}

		// Deep file integrity check (existence, sparse/all-zero, ffprobe errors, multi-point ffmpeg decode)
		if integrityChecked < 20 {
			if _, statErr := os.Stat(f.FilePath); statErr == nil {
				integrityChecked++
				chk := CheckFileIntegrity(ctx, "ffmpeg", "ffprobe", f.FilePath, f.DurationSec, 0)
				if !chk.Healthy {
					corruptCount++
					addFinding("transcode", "critical",
						"File integrity failure: "+f.FileName,
						chk.Summary,
						f.RelPath, FixActionNone, map[string]any{"file_id": f.ID},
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

	// 2. Plex library health
	var plexHealth LibraryHealth
	if e.library != nil {
		plexHealth = e.library.Health(ctx)
		if plexHealth.Configured && !plexHealth.Reachable {
			addFinding("plex", "critical",
				"Plex Media Server unreachable",
				"Failed to reach Plex API: "+plexHealth.Error,
				"plex", FixActionNone, nil,
			)
		} else if plexHealth.Configured && plexHealth.Reachable {
			addFinding("plex", "info",
				fmt.Sprintf("Plex healthy (%s — %d items across %d libraries)", plexHealth.ServerName, plexHealth.TotalItems, len(plexHealth.Sections)),
				fmt.Sprintf("Server version %s. Recently added items checked: %d.", plexHealth.Version, len(plexHealth.RecentlyAdded)),
				"plex", FixActionPlexScan, map[string]any{"section_key": ""},
			)
		}
	}

	// 3. Sonarr / Radarr / NZBGet checks
	var acqSnap *AcquisitionSnapshot
	if e.acquisition != nil {
		acqSnap, _ = e.acquisition.StatusSnapshot(ctx)
	}
	if acqSnap != nil {
		if acqSnap.NZBGetConfigured && !acqSnap.NZBGetReachable {
			addFinding("nzbget", "critical", "NZBGet unreachable", acqSnap.NZBGetError, "nzbget", FixActionNone, nil)
		}
		if acqSnap.NZBGetReachable && acqSnap.NZBGetPaused {
			addFinding("nzbget", "warning",
				"NZBGet download queue is paused",
				fmt.Sprintf("NZBGet downloader is globally paused with %d queued item(s).", acqSnap.NZBGetQueueCount),
				"nzbget", FixActionNZBGetResume, map[string]any{"nzb_id": 0},
			)
		}
		if acqSnap.RadarrConfigured && !acqSnap.RadarrReachable {
			addFinding("radarr", "critical", "Radarr unreachable", acqSnap.RadarrError, "radarr", FixActionNone, nil)
		}
		if acqSnap.SonarrConfigured && !acqSnap.SonarrReachable {
			addFinding("sonarr", "critical", "Sonarr unreachable", acqSnap.SonarrError, "sonarr", FixActionNone, nil)
		}

		for _, qp := range acqSnap.QueueProblems {
			sev := "warning"
			if strings.Contains(strings.ToUpper(qp.Status), "FAIL") || strings.Contains(strings.ToLower(qp.Reason), "error") {
				sev = "critical"
			}
			payload := map[string]any{"external_id": qp.ID, "nzb_id": qp.ID}
			addFinding(qp.Service, sev,
				fmt.Sprintf("%s queue issue: %s", strings.ToUpper(qp.Service[:1])+qp.Service[1:], qp.Title),
				qp.Reason,
				qp.Title, qp.FixAction, payload,
			)
		}
		for _, hi := range acqSnap.HealthIssues {
			sev := "warning"
			if strings.EqualFold(hi.Type, "error") {
				sev = "critical"
			}
			addFinding(hi.Service, sev,
				fmt.Sprintf("%s health warning", strings.ToUpper(hi.Service[:1])+hi.Service[1:]),
				hi.Message, hi.Service, FixActionNone, nil,
			)
		}
		if acqSnap.RadarrMissing > 0 {
			addFinding("radarr", "warning",
				fmt.Sprintf("%d monitored movie(s) missing in Radarr", acqSnap.RadarrMissing),
				"Trigger a Radarr missing movies search to retry release acquisition.",
				"radarr", FixActionRadarrSearch, map[string]any{"external_id": 0},
			)
		}
		if acqSnap.SonarrMissing > 0 {
			addFinding("sonarr", "warning",
				fmt.Sprintf("%d monitored episode(s) missing in Sonarr", acqSnap.SonarrMissing),
				"Trigger a Sonarr missing episode search across monitored series.",
				"sonarr", FixActionSonarrSearch, map[string]any{"external_id": 0},
			)
		}

		// Radarr CAM/TS release-tag + pre-digital release-window + runtime truncation + H.265 upgrade candidates
		nowUTC := time.Now().UTC()
		h265Candidates := 0
		for _, m := range acqSnap.MoviesByTMDB {
			if !m.HasFile {
				continue
			}
			baseName := filepath.Base(m.FilePath)
			isCAM, camReason := DetectCAMTSRelease(baseName, m.ReleaseGroup, m.QualityName)
			isPreDig, preReason := IsPreDigitalRelease(m.Status, m.InCinemas, m.DigitalRelease, m.PhysicalRelease, nowUTC)
			if isCAM || isPreDig {
				camTSCount++
				reason := camReason
				if reason == "" {
					reason = preReason
				} else if preReason != "" {
					reason += "; " + preReason
				}
				payload := map[string]any{
					"service":     "radarr",
					"external_id": m.ExternalID,
					"arr_file_id": m.MovieFileID,
				}
				if m.FilePath != "" {
					payload["contact_sheet_url"] = "/api/audit/contact-sheet?path=" + url.QueryEscape(m.FilePath)
				}
				addFinding("radarr", "critical",
					"Suspected CAM/TS or pre-digital movie: "+m.Title,
					reason+". Review 6-frame contact sheet or click Blocklist & Replace to grab a proper release.",
					m.Title, FixActionReplaceRelease, payload,
				)
			}

			// Runtime truncation check (< 0.85 of Radarr expected runtime) against local ffprobe index
			if m.RuntimeMinutes > 15 && m.FilePath != "" {
				if localFile, err := e.store.GetMediaFileByPath(ctx, m.FilePath); err == nil && localFile != nil && localFile.DurationSec > 0 {
					ratio := localFile.DurationSec / float64(m.RuntimeMinutes*60)
					if ratio < 0.85 {
						corruptCount++
						addFinding("radarr", "critical",
							fmt.Sprintf("Truncated movie runtime (%.0f%%): %s", ratio*100, m.Title),
							fmt.Sprintf("Probed duration %.0fm is under 85%% of expected %dm runtime.", localFile.DurationSec/60.0, m.RuntimeMinutes),
							m.Title, FixActionReplaceRelease, map[string]any{
								"service":     "radarr",
								"external_id": m.ExternalID,
								"arr_file_id": m.MovieFileID,
							},
						)
					}
				}
			}

			// H.265 upgrade candidate lookup in Radarr
			if m.VideoCodec != "" && !strings.Contains(m.VideoCodec, "265") && !strings.Contains(m.VideoCodec, "hevc") && h265Candidates < 10 {
				h265Candidates++
				addFinding("radarr", "info",
					fmt.Sprintf("H.265 upgrade candidate (%s): %s", strings.ToUpper(m.VideoCodec), m.Title),
					"Tracked Radarr movie is non-HEVC. Search Radarr for an HEVC release or transcode locally via Intel QSV.",
					m.Title, FixActionRadarrSearch, map[string]any{"external_id": m.ExternalID},
				)
			}
		}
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
		"total_files":             stats.TotalFiles,
		"needs_transcode_count":   stats.NeedsTranscodeCount,
		"he_aac_51_count":         stats.HEAAC51Count,
		"missing_default_count":   stats.MissingDefaultCount,
		"non_hevc_count":          stats.NonHEVCCount,
		"subtitle_mismatch_count": subtitleMismatchCount,
		"cam_ts_count":            camTSCount,
		"corrupt_count":           corruptCount,
		"total_bytes_saved":       stats.TotalBytesSaved,
		"plex_configured":        plexHealth.Configured,
		"plex_reachable":         plexHealth.Reachable,
		"plex_total_items":       plexHealth.TotalItems,
		"plex_sections":          plexHealth.Sections,
		"plex_recently_added":    plexHealth.RecentlyAdded,
		"radarr_configured":      acqSnap != nil && acqSnap.RadarrConfigured,
		"radarr_reachable":       acqSnap != nil && acqSnap.RadarrReachable,
		"radarr_movies":          0,
		"radarr_missing":         0,
		"sonarr_configured":      acqSnap != nil && acqSnap.SonarrConfigured,
		"sonarr_reachable":       acqSnap != nil && acqSnap.SonarrReachable,
		"sonarr_series":          0,
		"sonarr_missing":         0,
		"nzbget_configured":      acqSnap != nil && acqSnap.NZBGetConfigured,
		"nzbget_reachable":       acqSnap != nil && acqSnap.NZBGetReachable,
		"nzbget_paused":          acqSnap != nil && acqSnap.NZBGetPaused,
		"nzbget_queue_count":     0,
	}
	if acqSnap != nil {
		metrics["radarr_movies"] = acqSnap.RadarrMovieCount
		metrics["radarr_missing"] = acqSnap.RadarrMissing
		metrics["sonarr_series"] = acqSnap.SonarrSeriesCount
		metrics["sonarr_missing"] = acqSnap.SonarrMissing
		metrics["nzbget_queue_count"] = acqSnap.NZBGetQueueCount
	}

	// 4. Gemini AI Triage with graceful deterministic fallback
	aiProvider := "deterministic"
	summary, recs := buildDeterministicSummary(stats, plexHealth, acqSnap, findings, criticalCount, warningCount)
	cfg := e.resolver.Resolve(ctx)
	if cfg.GeminiAPIKey != "" {
		if aiSummary, aiRecs, err := e.generateGeminiTriage(ctx, cfg, metrics, findings); err == nil && strings.TrimSpace(aiSummary) != "" {
			aiProvider = "gemini"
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
	plex LibraryHealth,
	acq *AcquisitionSnapshot,
	findings []AuditFinding,
	critical, warnings int,
) (string, []string) {
	var parts []string
	if critical == 0 && warnings == 0 {
		parts = append(parts, "All connected media services and scanned library files look healthy with zero critical or warning findings.")
	} else {
		parts = append(parts, fmt.Sprintf("Audit identified %d critical and %d warning finding(s) across your media stack (%d total items).", critical, warnings, len(findings)))
	}
	if stats.TotalFiles > 0 {
		parts = append(parts, fmt.Sprintf("Local ffprobe index covers %d files: %d non-HEVC, %d HE-AAC 5.1 audio incompatibilities, and %d missing default English audio flags.",
			stats.TotalFiles, stats.NonHEVCCount, stats.HEAAC51Count, stats.MissingDefaultCount))
	} else {
		parts = append(parts, "No local media files have been scanned yet — run a Library Scan in /transcode to audit codecs and audio tracks.")
	}
	if plex.Configured {
		if plex.Reachable {
			parts = append(parts, fmt.Sprintf("Plex (%s) is online with %d indexed items.", plex.ServerName, plex.TotalItems))
		} else {
			parts = append(parts, "Plex is configured but currently unreachable.")
		}
	}
	if acq != nil && acq.NZBGetPaused {
		parts = append(parts, "NZBGet downloads are currently paused.")
	}

	recs := make([]string, 0, 5)
	if stats.HEAAC51Count > 0 {
		recs = append(recs, fmt.Sprintf("Queue transcode normalization to EAC3 5.1 @ 384 kbps for %d HE-AAC 5.1 file(s).", stats.HEAAC51Count))
	}
	if stats.MissingDefaultCount > 0 {
		recs = append(recs, fmt.Sprintf("Fix disposition:a:0 default on %d file(s) missing a default English audio track.", stats.MissingDefaultCount))
	}
	if stats.NonHEVCCount > 0 {
		recs = append(recs, fmt.Sprintf("Encode %d non-HEVC file(s) to HEVC via Intel QSV to reduce disk usage.", stats.NonHEVCCount))
	}
	if acq != nil && acq.NZBGetPaused {
		recs = append(recs, "Resume the NZBGet download queue to unblock pending downloads.")
	}
	if acq != nil && (acq.RadarrMissing > 0 || acq.SonarrMissing > 0) {
		recs = append(recs, fmt.Sprintf("Run missing media searches in Radarr (%d missing) and Sonarr (%d missing).", acq.RadarrMissing, acq.SonarrMissing))
	}
	if len(recs) == 0 {
		recs = append(recs, "Continue daily scheduled audits; no immediate remediation required.")
	}
	return strings.Join(parts, " "), recs
}

func (e *MediaAuditEngine) generateGeminiTriage(ctx context.Context, cfg IntegrationConfig, metrics map[string]any, findings []AuditFinding) (string, []string, error) {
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
	prompt := "You are the Media Stack SRE & Transcode Auditor. Analyze this JSON audit snapshot for Plex, Sonarr, Radarr, NZBGet, and local ffprobe media files. Return strictly valid JSON with keys `executive_summary` (2-4 crisp plain-English sentences) and `recommendations` (array of 3-5 concise prioritized action items). Snapshot:\n" + string(snapshotJSON)

	reqBody, _ := json.Marshal(map[string]any{
		"contents": []map[string]any{
			{"parts": []map[string]string{{"text": prompt}}},
		},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"temperature":      0.2,
		},
	})

	url := fmt.Sprintf("%s/models/%s:generateContent?key=%s", e.geminiBase, model, cfg.GeminiAPIKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(reqBody))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, fmt.Errorf("gemini HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", nil, err
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return "", nil, fmt.Errorf("empty gemini response")
	}
	rawText := strings.TrimSpace(parsed.Candidates[0].Content.Parts[0].Text)
	var out struct {
		ExecutiveSummary string   `json:"executive_summary"`
		Recommendations  []string `json:"recommendations"`
	}
	if err := json.Unmarshal([]byte(rawText), &out); err != nil {
		return rawText, nil, nil
	}
	return out.ExecutiveSummary, out.Recommendations, nil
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
		res.Message = fmt.Sprintf("Queued transcode fix job %s (%s).", jobs[0].ID[:8], jobs[0].PlannedAction)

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

	case FixActionReplaceRelease:
		svcName := payloadStr("service")
		if svcName == "" {
			svcName = "radarr"
		}
		msg, err := e.acquisition.BlocklistAndReplace(ctx, svcName, payloadInt("external_id"), payloadInt("arr_file_id"))
		if err != nil {
			return nil, err
		}
		res.Success = true
		res.Message = msg

	case FixActionSonarrSearch:
		if err := e.acquisition.TriggerSearch(ctx, "sonarr", payloadInt("external_id")); err != nil {
			return nil, err
		}
		res.Success = true
		res.Message = "Triggered Sonarr search command."

	case FixActionRadarrSearch:
		if err := e.acquisition.TriggerSearch(ctx, "radarr", payloadInt("external_id")); err != nil {
			return nil, err
		}
		res.Success = true
		res.Message = "Triggered Radarr search command."

	case FixActionNZBGetResume, FixActionNZBGetRetry:
		if err := e.acquisition.NZBGetAction(ctx, finding.FixAction, payloadInt("nzb_id")); err != nil {
			return nil, err
		}
		res.Success = true
		res.Message = "Sent NZBGet remediation command (" + finding.FixAction + ")."

	case FixActionPlexScan:
		if err := e.library.RefreshLibrary(ctx, payloadStr("section_key")); err != nil {
			return nil, err
		}
		res.Success = true
		res.Message = "Triggered Plex library scan."

	default:
		return nil, fmt.Errorf("finding has no automated 1-click fix action")
	}

	_ = e.store.ResolveAuditFinding(ctx, finding.ID)
	return res, nil
}
