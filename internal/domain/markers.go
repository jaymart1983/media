package domain

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jaymart1983/homelab-ops/platform/pkg/ai"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
)

type ffprobeChapter struct {
	StartTime string            `json:"start_time"`
	EndTime   string            `json:"end_time"`
	Tags      map[string]string `json:"tags"`
}

var (
	rxIntroChapter = regexp.MustCompile(`(?i)\b(intro|opening|opening\s+credits|opening\s+theme|theme\s+song|title\s+sequence|main\s+titles?)\b`)
	rxCreditsChap  = regexp.MustCompile(`(?i)\b(end\s+credits?|closing\s+credits?|credits|outro|closing\s+theme)\b`)
	rxMidCredit    = regexp.MustCompile(`(?i)\b(mid[- ]?credits?|mid[- ]?credit\s+scene)\b`)
	rxPostCredit   = regexp.MustCompile(`(?i)\b(post[- ]?credits?|after[- ]?credits?|stinger|bonus\s+scene|extra\s+scene|end\s+tag)\b`)
)

// ParseChapterMarkers extracts Intro, Credits, and Mid/Post-Credit Scene timestamps from ffprobe chapters.
func ParseChapterMarkers(chapters []ffprobeChapter, durationSec float64) *MediaMarkers {
	if len(chapters) == 0 {
		return nil
	}
	mk := &MediaMarkers{
		PostCreditScenes: []PostCreditScene{},
		DetectionSource:  "chapters",
	}
	foundAny := false
	for _, ch := range chapters {
		title := ""
		for k, v := range ch.Tags {
			if strings.EqualFold(k, "title") {
				title = strings.TrimSpace(v)
				break
			}
		}
		if title == "" {
			continue
		}
		start, err1 := strconv.ParseFloat(strings.TrimSpace(ch.StartTime), 64)
		end, err2 := strconv.ParseFloat(strings.TrimSpace(ch.EndTime), 64)
		if err1 != nil || start < 0 {
			continue
		}
		if err2 != nil || end <= start {
			if durationSec > start {
				end = durationSec
			} else {
				end = start + 30
			}
		}

		switch {
		case rxMidCredit.MatchString(title):
			mk.HasPostCredits = true
			mk.PostCreditScenes = append(mk.PostCreditScenes, PostCreditScene{
				StartSec: math.Round(start),
				EndSec:   math.Round(end),
				Label:    "Mid-Credit Scene",
			})
			foundAny = true
		case rxPostCredit.MatchString(title):
			mk.HasPostCredits = true
			mk.PostCreditScenes = append(mk.PostCreditScenes, PostCreditScene{
				StartSec: math.Round(start),
				EndSec:   math.Round(end),
				Label:    "Post-Credit Scene",
			})
			foundAny = true
		case rxIntroChapter.MatchString(title) && start < 600 && (end-start) >= 10 && (end-start) <= 180:
			if mk.IntroEndSec == 0 {
				mk.IntroStartSec = math.Round(start)
				mk.IntroEndSec = math.Round(end)
				foundAny = true
			}
		case rxCreditsChap.MatchString(title):
			// Credits must appear in the final third of the video
			if durationSec <= 0 || start >= durationSec*0.65 {
				if mk.CreditsStartSec == 0 || start < mk.CreditsStartSec {
					mk.CreditsStartSec = math.Round(start)
					foundAny = true
				}
			}
		}
	}
	if !foundAny {
		return nil
	}
	sort.Slice(mk.PostCreditScenes, func(i, j int) bool {
		return mk.PostCreditScenes[i].StartSec < mk.PostCreditScenes[j].StartSec
	})
	return mk
}

// DetectCreditsAndPostCreditsFromLuminance analyzes 1fps average frame luminance samples
// over the tail window starting at tailStartSec to locate dark credits start and any bright
// non-black mid-credit / post-credit scenes appearing after credits begin.
func DetectCreditsAndPostCreditsFromLuminance(tailStartSec float64, lumaPerSec []float64, durationSec float64) (creditsStart float64, scenes []PostCreditScene) {
	if len(lumaPerSec) < 20 {
		return 0, nil
	}
	const (
		darkThreshold   = 26.0 // typical rolling white-on-black credits avg luma (0..255)
		brightThreshold = 42.0 // active post-credit scene avg luma
		minDarkRun      = 10   // seconds of dark rolling credits to confirm credits started
		minSceneRun     = 6    // seconds of bright active video after credits to confirm post-credit scene
	)

	// Find first sustained dark credits block
	darkStartIdx := -1
	consecDark := 0
	for i, lum := range lumaPerSec {
		if lum <= darkThreshold {
			consecDark++
			if consecDark >= minDarkRun {
				darkStartIdx = i - minDarkRun + 1
				break
			}
		} else {
			consecDark = 0
		}
	}
	if darkStartIdx < 0 {
		return 0, nil
	}
	creditsStart = math.Round(tailStartSec + float64(darkStartIdx))

	// Scan after darkStartIdx + 12s for bright active scenes (mid-credit / post-credit scenes)
	scanFrom := darkStartIdx + 12
	type rawSeg struct {
		startIdx int
		endIdx   int
	}
	var segs []rawSeg
	inBright := false
	segStart := 0
	for i := scanFrom; i < len(lumaPerSec); i++ {
		if lumaPerSec[i] >= brightThreshold {
			if !inBright {
				inBright = true
				segStart = i
			}
		} else if inBright {
			if i-segStart >= minSceneRun {
				segs = append(segs, rawSeg{startIdx: segStart, endIdx: i})
			}
			inBright = false
		}
	}
	if inBright && len(lumaPerSec)-segStart >= minSceneRun {
		segs = append(segs, rawSeg{startIdx: segStart, endIdx: len(lumaPerSec)})
	}

	if len(segs) == 0 {
		return creditsStart, nil
	}

	scenes = make([]PostCreditScene, 0, len(segs))
	for idx, seg := range segs {
		startSec := math.Round(tailStartSec + float64(seg.startIdx))
		endSec := math.Round(tailStartSec + float64(seg.endIdx))
		if durationSec > 0 && endSec > durationSec {
			endSec = math.Round(durationSec)
		}
		// Check if long scrolling credits resume after this scene (Mid-Credit Scene vs final Post-Credit Scene)
		remainingAfter := len(lumaPerSec) - seg.endIdx
		darkAfter := 0
		for j := seg.endIdx; j < len(lumaPerSec) && j < seg.endIdx+45; j++ {
			if lumaPerSec[j] <= darkThreshold {
				darkAfter++
			}
		}
		label := "Post-Credit Scene"
		if idx < len(segs)-1 || (remainingAfter >= 45 && darkAfter >= 30) {
			label = "Mid-Credit Scene"
		}
		scenes = append(scenes, PostCreditScene{
			StartSec: startSec,
			EndSec:   endSec,
			Label:    label,
		})
	}
	return creditsStart, scenes
}

// CrossCorrelateIntroWindows finds the shared intro segment [startSec, endSec] in episode A
// by cross-correlating 1-second normalized audio energy envelopes between two episodes of the same season.
func CrossCorrelateIntroWindows(envA, envB []float64) (startSec, endSec float64, ok bool) {
	const (
		winLen      = 24   // 24s matching window
		minMatchLen = 20   // minimum intro length
		maxMatchLen = 120  // maximum intro length
		minCorr     = 0.80 // Pearson correlation threshold
	)
	if len(envA) < winLen+5 || len(envB) < winLen+5 {
		return 0, 0, false
	}

	bestCorr := 0.0
	bestLag := 0
	bestPosA := -1

	// Search lag offsets up to +-120 seconds (cold opens vary between episodes)
	maxLag := 120
	for lag := -maxLag; lag <= maxLag; lag++ {
		for a := 0; a+winLen <= len(envA); a += 2 {
			b := a + lag
			if b < 0 || b+winLen > len(envB) {
				continue
			}
			corr := pearsonCorr(envA[a:a+winLen], envB[b:b+winLen])
			if corr > bestCorr {
				bestCorr = corr
				bestLag = lag
				bestPosA = a
			}
		}
	}
	if bestCorr < minCorr || bestPosA < 0 {
		return 0, 0, false
	}

	// Expand matched intro span forwards & backwards while boundary 6s windows stay tightly correlated
	sA := bestPosA
	eA := bestPosA + winLen
	const stepWin = 6
	for sA >= 2 && sA+bestLag >= 2 {
		na := sA - 2
		nb := na + bestLag
		if nb < 0 || na+stepWin > len(envA) || nb+stepWin > len(envB) {
			break
		}
		if pearsonCorr(envA[na:na+stepWin], envB[nb:nb+stepWin]) >= 0.88 {
			sA = na
		} else {
			break
		}
	}
	for eA+2 <= len(envA) && eA+bestLag+2 <= len(envB) && (eA-sA) < maxMatchLen {
		na := eA - stepWin + 2
		nb := na + bestLag
		if na < 0 || nb < 0 || na+stepWin > len(envA) || nb+stepWin > len(envB) {
			break
		}
		if pearsonCorr(envA[na:na+stepWin], envB[nb:nb+stepWin]) >= 0.88 {
			eA += 2
		} else {
			break
		}
	}

	if eA-sA < minMatchLen {
		return 0, 0, false
	}
	return float64(sA), float64(eA), true
}

func pearsonCorr(x, y []float64) float64 {
	n := len(x)
	if n == 0 || len(y) != n {
		return 0
	}
	var sumX, sumY float64
	for i := 0; i < n; i++ {
		sumX += x[i]
		sumY += y[i]
	}
	meanX := sumX / float64(n)
	meanY := sumY / float64(n)
	var num, denX, denY float64
	for i := 0; i < n; i++ {
		dx := x[i] - meanX
		dy := y[i] - meanY
		num += dx * dy
		denX += dx * dx
		denY += dy * dy
	}
	if denX <= 1e-9 || denY <= 1e-9 {
		return 0
	}
	return num / math.Sqrt(denX*denY)
}

// ComputeUpNextTriggerSec returns the exact playback timestamp (in seconds) when the
// "Play in 15s" Up-Next countdown overlay should appear:
// - If has_post_credits == true and post_credit_scenes exist: AFTER the last post-credit scene ends.
// - If has_post_credits == true with unknown end timestamp: at video end (durationSec).
// - If has_post_credits == false and credits_start_sec > 0: at credits_start_sec.
// - Otherwise: 20 seconds before end of runtime.
func ComputeUpNextTriggerSec(markers *MediaMarkers, durationSec float64) float64 {
	if markers != nil {
		if markers.HasPostCredits {
			if len(markers.PostCreditScenes) > 0 {
				lastEnd := 0.0
				for _, sc := range markers.PostCreditScenes {
					if sc.EndSec > lastEnd {
						lastEnd = sc.EndSec
					}
				}
				if lastEnd > 0 {
					if durationSec > 0 && lastEnd > durationSec {
						return durationSec
					}
					return lastEnd
				}
			}
			if durationSec > 0 {
				return durationSec
			}
			return 0
		}
		if markers.CreditsStartSec > 0 {
			return markers.CreditsStartSec
		}
	}
	if durationSec > 30 {
		return math.Round(durationSec - 20)
	}
	return 0
}

// MarkerScanner runs low-priority background intro/credits/post-credit analysis locally on Unraid.
type MarkerScanner struct {
	store    Store
	resolver *SettingsResolver
	broker   *sse.Broker
	logger   *slog.Logger

	mu     sync.Mutex
	status MarkerScanStatus
	cancel context.CancelFunc
}

func NewMarkerScanner(store Store, resolver *SettingsResolver, broker *sse.Broker, logger *slog.Logger) *MarkerScanner {
	if logger == nil {
		logger = slog.Default()
	}
	return &MarkerScanner{
		store:    store,
		resolver: resolver,
		broker:   broker,
		logger:   logger,
		status:   MarkerScanStatus{Phase: "idle"},
	}
}

func (ms *MarkerScanner) Status() MarkerScanStatus {
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return ms.status
}

func (ms *MarkerScanner) Stop() {
	ms.mu.Lock()
	cancel := ms.cancel
	ms.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (ms *MarkerScanner) Start(force bool) (bool, MarkerScanStatus) {
	ms.mu.Lock()
	if ms.status.Running {
		st := ms.status
		ms.mu.Unlock()
		return false, st
	}
	ctx, cancel := context.WithCancel(context.Background())
	now := time.Now().UTC()
	ms.cancel = cancel
	ms.status = MarkerScanStatus{
		Running:   true,
		Phase:     "scanning",
		StartedAt: &now,
	}
	st := ms.status
	ms.mu.Unlock()

	go ms.run(ctx, force)
	return true, st
}

func (ms *MarkerScanner) emitStatus() {
	st := ms.Status()
	if ms.broker != nil {
		ms.broker.Broadcast(sse.Event{Type: "marker_scan_progress", Data: st})
	}
}

func (ms *MarkerScanner) run(ctx context.Context, force bool) {
	defer func() {
		ms.mu.Lock()
		now := time.Now().UTC()
		ms.status.Running = false
		if ms.status.Phase != "failed" {
			ms.status.Phase = "done"
		}
		ms.status.CurrentItem = ""
		ms.status.FinishedAt = &now
		ms.cancel = nil
		ms.mu.Unlock()
		ms.emitStatus()
	}()

	items, err := ms.store.ListLibraryItems(ctx, "all", "", 50000)
	if err != nil {
		ms.mu.Lock()
		ms.status.Phase = "failed"
		ms.status.LastError = err.Error()
		ms.mu.Unlock()
		return
	}
	existingMarkers, _ := ms.store.ListMediaMarkers(ctx)
	existingMap := make(map[string]MediaMarkers, len(existingMarkers))
	for _, m := range existingMarkers {
		existingMap[m.LibraryItemID] = m
	}

	ms.mu.Lock()
	ms.status.Total = len(items)
	ms.mu.Unlock()
	ms.emitStatus()

	// Group TV episodes by (tmdb_id/title, season) for cross-episode intro audio fingerprinting
	type seasonKey struct {
		showKey string
		season  int
	}
	seasonGroups := make(map[seasonKey][]CinemaLibraryItem)
	for _, it := range items {
		if it.MediaType == "tv" && it.FilePath != "" {
			sk := seasonKey{showKey: strings.ToLower(strings.TrimSpace(it.Title)), season: it.SeasonNumber}
			if it.TMDBID > 0 {
				sk.showKey = fmt.Sprintf("tmdb:%d", it.TMDBID)
			}
			seasonGroups[sk] = append(seasonGroups[sk], it)
		}
	}

	for _, it := range items {
		if ctx.Err() != nil {
			return
		}
		if it.FilePath == "" {
			ms.mu.Lock()
			ms.status.Scanned++
			ms.status.Skipped++
			ms.mu.Unlock()
			continue
		}
		if !force {
			if _, ok := existingMap[it.ID]; ok {
				ms.mu.Lock()
				ms.status.Scanned++
				ms.status.Skipped++
				ms.mu.Unlock()
				continue
			}
		}

		ms.mu.Lock()
		ms.status.CurrentItem = it.Title
		ms.mu.Unlock()
		ms.emitStatus()

		// Find sibling episode in same TV season for intro audio fingerprinting if needed
		var siblingPath string
		if it.MediaType == "tv" {
			sk := seasonKey{showKey: strings.ToLower(strings.TrimSpace(it.Title)), season: it.SeasonNumber}
			if it.TMDBID > 0 {
				sk.showKey = fmt.Sprintf("tmdb:%d", it.TMDBID)
			}
			for _, sib := range seasonGroups[sk] {
				if sib.ID != it.ID && sib.FilePath != "" {
					siblingPath = sib.FilePath
					break
				}
			}
		}

		mk, detectErr := ms.DetectItem(ctx, it, siblingPath)
		ms.mu.Lock()
		ms.status.Scanned++
		if detectErr != nil {
			ms.status.Failed++
		} else if mk != nil {
			ms.status.Detected++
		}
		ms.mu.Unlock()
		ms.emitStatus()
	}
}

// DetectItem runs multi-signal marker detection (Chapters -> TV Intro Audio Fingerprint -> Tail Credits & Post-Credit Luminance Scan)
// and persists the result in core.media_markers.
func (ms *MarkerScanner) DetectItem(ctx context.Context, item CinemaLibraryItem, siblingEpisodePath string) (*MediaMarkers, error) {
	if strings.TrimSpace(item.FilePath) == "" {
		return nil, fmt.Errorf("item has no local file path")
	}
	if _, err := os.Stat(item.FilePath); err != nil {
		return nil, err
	}

	result := &MediaMarkers{
		LibraryItemID:    item.ID,
		PostCreditScenes: []PostCreditScene{},
		DetectionSource:  "none",
	}
	var sources []string

	// Signal 1: Embedded MKV/MP4 Chapters via ffprobe (instant, zero decode)
	if chaps, err := probeChapters(ctx, item.FilePath); err == nil && len(chaps) > 0 {
		if chMk := ParseChapterMarkers(chaps, item.DurationSec); chMk != nil {
			result.IntroStartSec = chMk.IntroStartSec
			result.IntroEndSec = chMk.IntroEndSec
			result.CreditsStartSec = chMk.CreditsStartSec
			result.HasPostCredits = chMk.HasPostCredits
			result.PostCreditScenes = chMk.PostCreditScenes
			sources = append(sources, "chapters")
		}
	}

	// Signal 2: TV Season Intro Audio Fingerprinting (when TV episode lacks intro chapters & has a sibling)
	if item.MediaType == "tv" && result.IntroEndSec == 0 && siblingEpisodePath != "" {
		envA, errA := extractIntroAudioEnvelope(ctx, item.FilePath, 480)
		envB, errB := extractIntroAudioEnvelope(ctx, siblingEpisodePath, 480)
		if errA == nil && errB == nil {
			if s, e, ok := CrossCorrelateIntroWindows(envA, envB); ok {
				result.IntroStartSec = s
				result.IntroEndSec = e
				sources = append(sources, "audio_fingerprint")
			}
		}
	}

	// Signal 3: Tail Credits & Post-Credit Scene Detection via 1fps luminance profile
	if item.DurationSec >= 180 && (result.CreditsStartSec == 0 || (item.MediaType == "movie" && !result.HasPostCredits)) {
		tailWindow := 300.0 // 5 min for TV episodes
		if item.MediaType == "movie" {
			tailWindow = 900.0 // 15 min for movies
		}
		tailStart := item.DurationSec - tailWindow
		if tailStart < item.DurationSec*0.65 {
			tailStart = item.DurationSec * 0.65
		}
		if luma, err := extractTailLuminance1FPS(ctx, item.FilePath, tailStart); err == nil && len(luma) >= 20 {
			cStart, scenes := DetectCreditsAndPostCreditsFromLuminance(tailStart, luma, item.DurationSec)
			if cStart > 0 && result.CreditsStartSec == 0 {
				result.CreditsStartSec = cStart
				sources = append(sources, "tail_luminance")
			}
			if len(scenes) > 0 && !result.HasPostCredits {
				result.HasPostCredits = true
				result.PostCreditScenes = scenes
				sources = append(sources, "post_credit_vision")
			}
		}
	}

	// Optional Signal 4: Lightweight AI verification for known movie post-credit scenes (non-blocking)
	if item.MediaType == "movie" && !result.HasPostCredits && result.CreditsStartSec > 0 && ms.resolver != nil {
		if hasBonus := ms.verifyMoviePostCreditsWithAI(ctx, item.Title, item.Year); hasBonus {
			result.HasPostCredits = true
			sources = append(sources, "ai_verify")
		}
	}

	if len(sources) > 0 {
		result.DetectionSource = strings.Join(sources, "+")
	}
	result.AnalyzedAt = time.Now().UTC()
	if err := ms.store.UpsertMediaMarkers(ctx, result); err != nil {
		return nil, err
	}
	return result, nil
}

func probeChapters(ctx context.Context, filePath string) ([]ffprobeChapter, error) {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "ffprobe", "-v", "quiet", "-print_format", "json", "-show_chapters", filePath)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Chapters []ffprobeChapter `json:"chapters"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, err
	}
	return parsed.Chapters, nil
}

func extractIntroAudioEnvelope(ctx context.Context, filePath string, maxSec int) ([]float64, error) {
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-t", strconv.Itoa(maxSec),
		"-i", filePath,
		"-vn", "-ac", "1", "-ar", "8000", "-f", "s16le", "pipe:1",
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	raw := out.Bytes()
	const samplesPerSec = 8000
	const bytesPerSec = samplesPerSec * 2
	totalSecs := len(raw) / bytesPerSec
	if totalSecs < 10 {
		return nil, fmt.Errorf("short audio stream")
	}
	env := make([]float64, totalSecs)
	for sec := 0; sec < totalSecs; sec++ {
		off := sec * bytesPerSec
		var sumSq float64
		for i := 0; i < samplesPerSec; i += 4 {
			sample := int16(binary.LittleEndian.Uint16(raw[off+i*2 : off+i*2+2]))
			f := float64(sample) / 32768.0
			sumSq += f * f
		}
		env[sec] = math.Sqrt(sumSq / (samplesPerSec / 4))
	}
	return env, nil
}

func extractTailLuminance1FPS(ctx context.Context, filePath string, startSec float64) ([]float64, error) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.2f", startSec),
		"-i", filePath,
		"-an", "-sn",
		"-vf", "fps=1,scale=32:18,format=gray",
		"-f", "rawvideo", "pipe:1",
	)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	raw := out.Bytes()
	const frameBytes = 32 * 18
	nFrames := len(raw) / frameBytes
	if nFrames < 10 {
		return nil, fmt.Errorf("too few tail frames")
	}
	luma := make([]float64, nFrames)
	for f := 0; f < nFrames; f++ {
		off := f * frameBytes
		var sum int
		for i := 0; i < frameBytes; i++ {
			sum += int(raw[off+i])
		}
		luma[f] = float64(sum) / float64(frameBytes)
	}
	return luma, nil
}

func (ms *MarkerScanner) verifyMoviePostCreditsWithAI(ctx context.Context, title string, year int) bool {
	if strings.TrimSpace(title) == "" || ms.resolver == nil {
		return false
	}
	cfg := ms.resolver.Resolve(ctx)
	if strings.TrimSpace(os.Getenv("AI_PROVIDER")) == "" && strings.TrimSpace(cfg.GeminiAPIKey) == "" {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	prompt := fmt.Sprintf(`Does the movie "%s" (%d) have a mid-credit or post-credit scene? Reply ONLY with JSON: {"has_post_credits": true} or {"has_post_credits": false}.`, title, year)
	reqBody, _ := json.Marshal(map[string]any{
		"contents": []map[string]any{
			{"parts": []map[string]string{{"text": prompt}}},
		},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"temperature":      0,
		},
	})
	model := strings.TrimSpace(cfg.GeminiModel)
	if model == "" {
		model = "gemini-2.5-flash"
	}
	raw, err := ai.DoGeminiGenerateContent(cctx, ai.GeminiCallOptions{
		Config:       ai.Config{GeminiBaseURL: "https://generativelanguage.googleapis.com/v1beta"},
		AppSlug:      "media",
		GeminiAPIKey: strings.TrimSpace(cfg.GeminiAPIKey),
		HTTPClient:   &http.Client{Timeout: 8 * time.Second},
	}, model, reqBody)
	if err != nil || raw == nil || raw.StatusCode < 200 || raw.StatusCode >= 300 {
		return false
	}
	txt, err := ai.ExtractGeminiText(raw.Body)
	if err != nil {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(txt))
	return strings.Contains(low, `"has_post_credits": true`) || strings.Contains(low, `"has_post_credits":true`)
}

func (s *Service) handleGetMarkerScanStatus(w http.ResponseWriter, r *http.Request) {
	allMarkers, _ := s.store.ListMediaMarkers(r.Context())
	allItems, _ := s.store.ListLibraryItems(r.Context(), "all", "", 50000)
	postCreditCount := 0
	introCount := 0
	creditsCount := 0
	for _, m := range allMarkers {
		if m.IntroEndSec > m.IntroStartSec {
			introCount++
		}
		if m.CreditsStartSec > 0 {
			creditsCount++
		}
		if m.HasPostCredits {
			postCreditCount++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":            s.markerScanner.Status(),
		"analyzed_count":    len(allMarkers),
		"total_items":       len(allItems),
		"intros_count":      introCount,
		"credits_count":     creditsCount,
		"post_credit_count": postCreditCount,
	})
}

func (s *Service) handleStartMarkerScan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Force bool `json:"force"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	started, st := s.markerScanner.Start(in.Force)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"started": started,
		"status":  st,
	})
}

func (s *Service) handleStopMarkerScan(w http.ResponseWriter, r *http.Request) {
	s.markerScanner.Stop()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": s.markerScanner.Status(),
	})
}

func (s *Service) handleGetItemMarkers(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "item id required")
		return
	}
	mk, err := s.store.GetMediaMarkers(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"markers": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"markers": mk})
}

func (s *Service) handleDetectItemMarkers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "item id required")
		return
	}
	item, err := s.store.GetLibraryItem(ctx, id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "library item not found")
		return
	}
	siblingPath := ""
	if item.MediaType == "tv" {
		_, tvEps, _ := s.loadCachedLibrarySnapshot(ctx)
		for _, ep := range tvEps {
			if ep.ID != item.ID && ep.SeasonNumber == item.SeasonNumber && ep.FilePath != "" {
				sameShow := (item.TMDBID > 0 && ep.TMDBID == item.TMDBID) ||
					(item.TMDBID == 0 && strings.EqualFold(ep.Title, item.Title))
				if sameShow {
					siblingPath = ep.FilePath
					break
				}
			}
		}
	}
	mk, err := s.markerScanner.DetectItem(ctx, *item, siblingPath)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"markers": mk})
}
