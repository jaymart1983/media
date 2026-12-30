package domain

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var camTSReleasePattern = regexp.MustCompile(`(?i)(?:^|[\s._\-\[\(])(hd-?cam|cam-?rip|hqcam|cam|hd-?ts|telesync|telecine|ts|tc|workprint|wp|korsub|hc\.?hdrip|1xbet|bet365|line\.?audio)(?:$|[\s._\-\]\)])`)

// DetectCAMTSRelease inspects filename, release group, and quality metadata for CAM/TS/KORSUB/gambling tags.
func DetectCAMTSRelease(filename, releaseGroup, qualityName string) (bool, string) {
	candidates := []struct {
		label string
		val   string
	}{
		{"filename", filename},
		{"release group", releaseGroup},
		{"quality", qualityName},
	}
	for _, c := range candidates {
		if strings.TrimSpace(c.val) == "" {
			continue
		}
		if match := camTSReleasePattern.FindStringSubmatch(c.val); len(match) >= 2 {
			return true, fmt.Sprintf("Matched CAM/TS tag %q in %s", match[1], c.label)
		}
	}
	return false, ""
}

// IsPreDigitalRelease checks Radarr release-window metadata to detect files grabbed before digital/physical release.
func IsPreDigitalRelease(status, inCinemas, digitalRelease, physicalRelease string, now time.Time) (bool, string) {
	parseDate := func(raw string) (time.Time, bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return time.Time{}, false
		}
		for _, layout := range []string{time.RFC3339, "2006-01-02"} {
			if t, err := time.Parse(layout, raw); err == nil {
				return t, true
			}
		}
		return time.Time{}, false
	}

	dig, hasDig := parseDate(digitalRelease)
	phys, hasPhys := parseDate(physicalRelease)

	if hasDig && dig.After(now.Add(24*time.Hour)) {
		if !hasPhys || phys.After(now.Add(24*time.Hour)) {
			return true, fmt.Sprintf("File present before digital release (%s)", dig.Format("2006-01-02"))
		}
	}
	if strings.EqualFold(status, "inCinemas") || strings.EqualFold(status, "announced") {
		if !hasDig && !hasPhys {
			return true, fmt.Sprintf("Radarr status is %q with no digital/physical release date yet", status)
		}
	}
	if cin, hasCin := parseDate(inCinemas); hasCin && !hasDig && !hasPhys {
		if now.Sub(cin) < 30*24*time.Hour && now.After(cin.Add(-7*24*time.Hour)) {
			return true, fmt.Sprintf("In cinemas since %s with no digital release confirmed", cin.Format("2006-01-02"))
		}
	}
	return false, ""
}

func isTrueForcedEnglishSubtitle(s SubtitleStreamInfo) bool {
	if !isEnglishLang(s.Language) {
		return false
	}
	titleLower := strings.ToLower(s.Title)
	if strings.Contains(titleLower, "commentary") || strings.Contains(titleLower, "sdh") || strings.Contains(titleLower, "full") {
		return false
	}
	return s.IsForced || strings.Contains(titleLower, "forced") || strings.Contains(titleLower, "foreign")
}

// EvaluateSubtitleHygiene checks MKV subtitle flags against the forced-English policy:
// true forced-English tracks must have flag-forced=1 & flag-default=1; all other subtitle tracks must have flag-default=0.
func EvaluateSubtitleHygiene(streams []SubtitleStreamInfo) (bool, []string, string) {
	if len(streams) == 0 {
		return false, nil, ""
	}
	args := make([]string, 0)
	changes := make([]string, 0)
	primaryForcedChosen := false

	for _, s := range streams {
		wantForced := false
		wantDefault := false
		if isTrueForcedEnglishSubtitle(s) && !primaryForcedChosen {
			wantForced = true
			wantDefault = true
			primaryForcedChosen = true
		}

		if s.IsDefault != wantDefault || (wantForced && !s.IsForced) {
			trackSel := fmt.Sprintf("track:s%d", s.SubIndex+1)
			defVal := "0"
			if wantDefault {
				defVal = "1"
			}
			forcedVal := "0"
			if wantForced {
				forcedVal = "1"
			} else if s.IsForced && !isEnglishLang(s.Language) {
				forcedVal = "1" // preserve non-English forced flag while clearing default
			}
			args = append(args,
				"--edit", trackSel,
				"--set", "flag-default="+defVal,
				"--set", "flag-forced="+forcedVal,
			)
			changes = append(changes, fmt.Sprintf("s%d(%s): default=%s forced=%s", s.SubIndex+1, s.Language, defVal, forcedVal))
		}
	}
	if len(args) == 0 {
		return false, nil, ""
	}
	return true, args, "Subtitle flag mismatch -> " + strings.Join(changes, ", ")
}

// ExtractSubtitleStreamsFromProbe reconstructs SubtitleStreamInfo slices from stored ffprobe raw JSON.
func ExtractSubtitleStreamsFromProbe(probeJSON map[string]any) []SubtitleStreamInfo {
	if len(probeJSON) == 0 {
		return nil
	}
	rawStreams, ok := probeJSON["streams"].([]any)
	if !ok {
		return nil
	}
	out := make([]SubtitleStreamInfo, 0)
	subIdx := 0
	for _, item := range rawStreams {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if ct, _ := m["codec_type"].(string); ct != "subtitle" {
			continue
		}
		var lang, title string
		if tags, ok := m["tags"].(map[string]any); ok {
			if l, ok := tags["language"].(string); ok {
				lang = strings.ToLower(strings.TrimSpace(l))
			}
			if t, ok := tags["title"].(string); ok {
				title = strings.TrimSpace(t)
			}
		}
		var isDef, isForced, isHI bool
		if disp, ok := m["disposition"].(map[string]any); ok {
			if v, ok := disp["default"].(float64); ok && v == 1 {
				isDef = true
			}
			if v, ok := disp["forced"].(float64); ok && v == 1 {
				isForced = true
			}
			if v, ok := disp["hearing_impaired"].(float64); ok && v == 1 {
				isHI = true
			}
		}
		streamIdx := 0
		if v, ok := m["index"].(float64); ok {
			streamIdx = int(v)
		}
		codec, _ := m["codec_name"].(string)
		out = append(out, SubtitleStreamInfo{
			StreamIndex: streamIdx,
			SubIndex:    subIdx,
			Codec:       strings.ToLower(codec),
			Language:    lang,
			Title:       title,
			IsDefault:   isDef,
			IsForced:    isForced,
			IsSDH:       isHI || strings.Contains(strings.ToLower(title), "sdh"),
		})
		subIdx++
	}
	return out
}

// FixMKVSubtitleFlags performs a zero-remux MKV header update via mkvpropedit.
func FixMKVSubtitleFlags(ctx context.Context, mkvpropeditBin string, filePath string, streams []SubtitleStreamInfo) (string, error) {
	if !strings.EqualFold(filepath.Ext(filePath), ".mkv") {
		return "", fmt.Errorf("mkvpropedit only supports .mkv containers (got %s)", filepath.Ext(filePath))
	}
	needsFix, editArgs, summary := EvaluateSubtitleHygiene(streams)
	if !needsFix {
		return "Subtitle flags already match forced-English policy.", nil
	}
	if mkvpropeditBin == "" {
		mkvpropeditBin = "mkvpropedit"
	}
	if _, err := exec.LookPath(mkvpropeditBin); err != nil {
		return "", fmt.Errorf("mkvpropedit not installed in container")
	}
	fullArgs := append([]string{filePath}, editArgs...)
	cmd := exec.CommandContext(ctx, mkvpropeditBin, fullArgs...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("mkvpropedit failed: %w (%s)", err, strings.TrimSpace(out.String()))
	}
	return "Applied zero-remux MKV header fix: " + summary, nil
}

// IsSparseOrAllZeroFile samples head, middle, and tail 64 KB blocks to detect corrupt/sparse zero-filled media files.
func IsSparseOrAllZeroFile(path string) (bool, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, 0, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return false, 0, err
	}
	size := info.Size()
	if size == 0 {
		return true, 0, nil
	}

	const sampleSize = 64 * 1024
	offsets := []int64{0}
	if size > sampleSize*2 {
		offsets = append(offsets, size/2)
	}
	if size > sampleSize {
		offsets = append(offsets, size-sampleSize)
	}

	buf := make([]byte, sampleSize)
	for _, off := range offsets {
		if off < 0 {
			off = 0
		}
		n, err := f.ReadAt(buf, off)
		if err != nil && err != io.EOF {
			return false, size, err
		}
		for i := 0; i < n; i++ {
			if buf[i] != 0 {
				return false, size, nil
			}
		}
	}
	return true, size, nil
}

// CheckFileIntegrity runs full media_audit.py parity integrity verification:
// file existence, sparse/all-zero sampling, ffprobe EBML error check, multi-point ffmpeg decode spot-check,
// and runtime truncation ratio (< 0.85).
func CheckFileIntegrity(ctx context.Context, ffmpegBin, ffprobeBin, filePath string, probedDuration float64, expectedMinutes int) IntegrityCheckResult {
	res := IntegrityCheckResult{
		FilePath: filePath,
		Healthy:  true,
	}

	allZero, size, err := IsSparseOrAllZeroFile(filePath)
	if err != nil {
		res.Exists = false
		res.Healthy = false
		res.Summary = "File missing or unreadable: " + err.Error()
		return res
	}
	res.Exists = true
	res.SizeBytes = size
	if allZero {
		res.AllZeroSuspected = true
		res.Healthy = false
		res.Summary = "File is empty or contains all-zero sparse blocks (corrupt/incomplete download)"
		return res
	}

	// ffprobe EBML / container error check
	if ffprobeBin == "" {
		ffprobeBin = "ffprobe"
	}
	if _, err := exec.LookPath(ffprobeBin); err == nil {
		cmd := exec.CommandContext(ctx, ffprobeBin, "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", filePath)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			res.FFprobeError = strings.TrimSpace(stderr.String())
			if res.FFprobeError == "" {
				res.FFprobeError = err.Error()
			}
			res.Healthy = false
		} else if probedDuration <= 0 {
			if d, err := strconv.ParseFloat(strings.TrimSpace(stdout.String()), 64); err == nil {
				probedDuration = d
			}
		}
	}

	// Runtime truncation ratio (< 0.85)
	if expectedMinutes > 10 && probedDuration > 0 {
		expectedSec := float64(expectedMinutes * 60)
		ratio := probedDuration / expectedSec
		res.RuntimeRatio = ratio
		if ratio < 0.85 {
			res.Truncated = true
			res.Healthy = false
		}
	}

	// Multi-point ffmpeg decode spot-check at 10%, 50%, 90%
	if ffmpegBin == "" {
		ffmpegBin = "ffmpeg"
	}
	if probedDuration > 20 && res.FFprobeError == "" {
		if _, err := exec.LookPath(ffmpegBin); err == nil {
			for _, frac := range []float64{0.10, 0.50, 0.90} {
				ts := fmt.Sprintf("%.1f", probedDuration*frac)
				cmd := exec.CommandContext(ctx, ffmpegBin, "-v", "error", "-ss", ts, "-i", filePath, "-t", "1", "-f", "null", "-")
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				if err := cmd.Run(); err != nil || strings.TrimSpace(stderr.String()) != "" {
					msg := strings.TrimSpace(stderr.String())
					if msg == "" && err != nil {
						msg = err.Error()
					}
					if len(msg) > 180 {
						msg = msg[:180]
					}
					res.DecodeErrors = append(res.DecodeErrors, fmt.Sprintf("@%ss: %s", ts, msg))
					res.Healthy = false
				}
			}
		}
	}

	switch {
	case res.FFprobeError != "":
		res.Summary = "ffprobe container/EBML error: " + res.FFprobeError
	case res.Truncated:
		res.Summary = fmt.Sprintf("Truncated media file (runtime ratio %.2f < 0.85 of expected %dm)", res.RuntimeRatio, expectedMinutes)
	case len(res.DecodeErrors) > 0:
		res.Summary = fmt.Sprintf("ffmpeg decode errors at %d spot-check point(s): %s", len(res.DecodeErrors), strings.Join(res.DecodeErrors, "; "))
	default:
		res.Summary = "Passed integrity checks"
	}
	return res
}

// GenerateContactSheetJPEG renders a 3x2 (6-frame) JPEG contact sheet for CAM/TS visual inspection.
func GenerateContactSheetJPEG(ctx context.Context, ffmpegBin, filePath string, durationSec float64) ([]byte, error) {
	if ffmpegBin == "" {
		ffmpegBin = "ffmpeg"
	}
	if _, err := exec.LookPath(ffmpegBin); err != nil {
		return nil, fmt.Errorf("ffmpeg unavailable for contact sheet generation")
	}
	if _, err := os.Stat(filePath); err != nil {
		return nil, fmt.Errorf("file not accessible: %w", err)
	}
	fpsExpr := "fps=1/60"
	startOffset := "30"
	if durationSec > 60 {
		step := (durationSec * 0.75) / 6.0
		if step < 1 {
			step = 1
		}
		fpsExpr = fmt.Sprintf("fps=1/%.2f", step)
		startOffset = fmt.Sprintf("%.1f", durationSec*0.10)
	} else {
		startOffset = "0"
		fpsExpr = "fps=1/2"
	}

	cmd := exec.CommandContext(ctx, ffmpegBin,
		"-hide_banner", "-loglevel", "error",
		"-ss", startOffset,
		"-i", filePath,
		"-vf", fpsExpr+",scale=320:-1,tile=3x2",
		"-frames:v", "1",
		"-f", "image2pipe",
		"-vcodec", "mjpeg",
		"pipe:1",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("contact sheet failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	if stdout.Len() == 0 {
		return nil, fmt.Errorf("contact sheet produced empty image")
	}
	return stdout.Bytes(), nil
}
