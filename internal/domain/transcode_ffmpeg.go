package domain

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// FFmpegTranscodeEngine implements TranscodeEngine using ffmpeg + ffprobe
// with Intel QSV hardware acceleration (hevc_qsv) and graceful CPU (libx265) fallback.
type FFmpegTranscodeEngine struct {
	resolver    *SettingsResolver
	ffmpegBin   string
	ffprobeBin  string
	driOverride *bool // optional test hook
}

// NewFFmpegTranscodeEngine constructs an ffmpeg/ffprobe-backed transcode engine.
func NewFFmpegTranscodeEngine(resolver *SettingsResolver) *FFmpegTranscodeEngine {
	return &FFmpegTranscodeEngine{
		resolver:   resolver,
		ffmpegBin:  "ffmpeg",
		ffprobeBin: "ffprobe",
	}
}

func (e *FFmpegTranscodeEngine) Name() string { return "ffmpeg-qsv" }

func (e *FFmpegTranscodeEngine) Capabilities(ctx context.Context) TranscodeCapabilities {
	caps := TranscodeCapabilities{
		ActiveEncoder: "unavailable",
	}
	if _, err := exec.LookPath(e.ffmpegBin); err == nil {
		caps.FFmpegAvailable = true
		if out, err := exec.CommandContext(ctx, e.ffmpegBin, "-version").Output(); err == nil {
			lines := strings.Split(string(out), "\n")
			if len(lines) > 0 {
				caps.FFmpegVersion = strings.TrimSpace(lines[0])
			}
		}
	}
	if _, err := exec.LookPath(e.ffprobeBin); err == nil {
		caps.FFprobeAvailable = true
	}
	if _, err := exec.LookPath("mkvpropedit"); err == nil {
		caps.MkvpropeditAvailable = true
	}

	if e.driOverride != nil {
		caps.DRIAvailable = *e.driOverride
		if caps.DRIAvailable {
			caps.DRIDevice = "/dev/dri/renderD128"
		}
	} else {
		for _, dev := range []string{"/dev/dri/renderD128", "/dev/dri/renderD129"} {
			if _, err := os.Stat(dev); err == nil {
				caps.DRIAvailable = true
				caps.DRIDevice = dev
				break
			}
		}
	}

	if caps.FFmpegAvailable && caps.DRIAvailable {
		if out, err := exec.CommandContext(ctx, e.ffmpegBin, "-hide_banner", "-encoders").Output(); err == nil {
			if strings.Contains(string(out), "hevc_qsv") {
				caps.QSVAvailable = true
			}
		}
	}

	switch {
	case caps.QSVAvailable:
		caps.ActiveEncoder = "hevc_qsv"
	case caps.FFmpegAvailable:
		caps.ActiveEncoder = "libx265"
	}
	return caps
}

func (e *FFmpegTranscodeEngine) ProbeFile(ctx context.Context, path string) (*ProbeResult, error) {
	cmd := exec.CommandContext(ctx, e.ffprobeBin,
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		path,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffprobe failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return ParseFFprobeJSON(stdout.Bytes())
}

// ParseFFprobeJSON parses raw ffprobe JSON into a structured ProbeResult.
func ParseFFprobeJSON(raw []byte) (*ProbeResult, error) {
	var parsed struct {
		Format struct {
			FormatName string `json:"format_name"`
			Duration   string `json:"duration"`
			Size       string `json:"size"`
		} `json:"format"`
		Streams []struct {
			Index          int               `json:"index"`
			CodecType      string            `json:"codec_type"`
			CodecName      string            `json:"codec_name"`
			Profile        string            `json:"profile"`
			Width          int               `json:"width"`
			Height         int               `json:"height"`
			ColorTransfer  string            `json:"color_transfer"`
			ColorPrimaries string            `json:"color_primaries"`
			Channels       int               `json:"channels"`
			ChannelLayout  string            `json:"channel_layout"`
			BitRate        string            `json:"bit_rate"`
			Disposition    map[string]int    `json:"disposition"`
			Tags           map[string]string `json:"tags"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("parse ffprobe json: %w", err)
	}
	var rawMap map[string]any
	_ = json.Unmarshal(raw, &rawMap)

	dur, _ := strconv.ParseFloat(parsed.Format.Duration, 64)
	sz, _ := strconv.ParseInt(parsed.Format.Size, 10, 64)

	res := &ProbeResult{
		Container:       parsed.Format.FormatName,
		SizeBytes:       sz,
		DurationSec:     dur,
		AudioDefaultOK:  true,
		AudioStreams:    make([]AudioStreamInfo, 0),
		SubtitleStreams: make([]SubtitleStreamInfo, 0),
		RawJSON:         rawMap,
	}

	audioIdx := 0
	subIdx := 0
	for _, st := range parsed.Streams {
		switch st.CodecType {
		case "video":
			if res.VideoCodec == "" && st.Disposition["attached_pic"] == 0 {
				res.VideoCodec = strings.ToLower(st.CodecName)
				res.VideoProfile = st.Profile
				res.Width = st.Width
				res.Height = st.Height
				ct := strings.ToLower(st.ColorTransfer)
				cp := strings.ToLower(st.ColorPrimaries)
				if ct == "smpte2084" || ct == "arib-std-b67" || cp == "bt2020" {
					res.HDR = true
				}
			}
		case "audio":
			br, _ := strconv.ParseInt(st.BitRate, 10, 64)
			lang := strings.ToLower(strings.TrimSpace(st.Tags["language"]))
			title := strings.TrimSpace(st.Tags["title"])
			isDef := st.Disposition["default"] == 1
			profLower := strings.ToLower(st.Profile)
			codecLower := strings.ToLower(st.CodecName)
			isHEAAC := codecLower == "aac" && (strings.Contains(profLower, "he-aac") || strings.Contains(profLower, "he_aac") || strings.Contains(profLower, "sbr"))

			info := AudioStreamInfo{
				StreamIndex:   st.Index,
				AudioIndex:    audioIdx,
				Codec:         codecLower,
				Profile:       st.Profile,
				Channels:      st.Channels,
				ChannelLayout: st.ChannelLayout,
				Bitrate:       br,
				Language:      lang,
				Title:         title,
				IsDefault:     isDef,
				IsHEAAC:       isHEAAC,
			}
			res.AudioStreams = append(res.AudioStreams, info)
			audioIdx++
		case "subtitle":
			lang := strings.ToLower(strings.TrimSpace(st.Tags["language"]))
			title := strings.TrimSpace(st.Tags["title"])
			titleLower := strings.ToLower(title)
			sub := SubtitleStreamInfo{
				StreamIndex: st.Index,
				SubIndex:    subIdx,
				Codec:       strings.ToLower(st.CodecName),
				Language:    lang,
				Title:       title,
				IsDefault:   st.Disposition["default"] == 1,
				IsForced:    st.Disposition["forced"] == 1,
				IsSDH:       st.Disposition["hearing_impaired"] == 1 || strings.Contains(titleLower, "sdh"),
			}
			res.SubtitleStreams = append(res.SubtitleStreams, sub)
			subIdx++
		}
	}

	if len(res.AudioStreams) > 0 {
		primary := pickPrimaryEnglishAudio(res.AudioStreams)
		res.AudioCodec = primary.Codec
		res.AudioProfile = primary.Profile
		res.AudioChannels = primary.Channels
		res.AudioDefaultOK = primary.IsDefault
	}
	return res, nil
}

func isEnglishLang(lang string) bool {
	l := strings.ToLower(strings.TrimSpace(lang))
	return l == "eng" || l == "en" || l == "en-us" || l == "en-gb" || l == "english"
}

func pickPrimaryEnglishAudio(streams []AudioStreamInfo) AudioStreamInfo {
	if len(streams) == 0 {
		return AudioStreamInfo{}
	}
	bestIdx := 0
	foundEng := false
	for i, s := range streams {
		if isEnglishLang(s.Language) {
			if !foundEng {
				bestIdx = i
				foundEng = true
			} else if s.Channels > streams[bestIdx].Channels && !strings.Contains(strings.ToLower(s.Title), "commentary") {
				bestIdx = i
			}
		}
	}
	return streams[bestIdx]
}

// ComputeComplianceFlags evaluates a probed file against a profile to tag compliance flags.
func ComputeComplianceFlags(file *MediaFile, profile *TranscodeProfile) ([]string, bool) {
	flags := make([]string, 0, 4)
	if file == nil {
		return flags, false
	}
	vc := strings.ToLower(file.VideoCodec)
	isHEVC := vc == "hevc" || vc == "h265"
	if vc != "" && !isHEVC {
		flags = append(flags, FlagNonHEVC)
	}

	incompatSet := make(map[string]bool)
	if profile != nil {
		for _, c := range profile.IncompatibleAudioCodecs {
			incompatSet[strings.ToLower(strings.TrimSpace(c))] = true
		}
	} else {
		for _, c := range []string{"he-aac", "aac_he", "aac_he_v2", "opus", "dts", "truehd"} {
			incompatSet[c] = true
		}
	}

	hasHEAAC51 := false
	hasIncompatAudio := false
	for _, a := range file.AudioStreams {
		if a.IsHEAAC && a.Channels >= 6 {
			hasHEAAC51 = true
		}
		if a.Channels >= 6 {
			cLower := strings.ToLower(a.Codec)
			pLower := strings.ToLower(a.Profile)
			if incompatSet[cLower] || (a.IsHEAAC && (incompatSet["he-aac"] || incompatSet["aac_he"] || incompatSet["aac_he_v2"])) || (strings.Contains(pLower, "he-aac") && incompatSet["he-aac"]) {
				hasIncompatAudio = true
			}
		}
	}
	if hasHEAAC51 {
		flags = append(flags, FlagHEAAC51)
	} else if hasIncompatAudio {
		flags = append(flags, FlagIncompatibleAudio)
	}

	if len(file.AudioStreams) > 0 && !file.AudioDefaultOK {
		flags = append(flags, FlagMissingDefaultAudio)
	}
	if isCAM, _ := DetectCAMTSRelease(file.FileName, "", ""); isCAM {
		flags = append(flags, FlagSuspectedCAM)
	}
	if subs := ExtractSubtitleStreamsFromProbe(file.ProbeJSON); len(subs) > 0 {
		if subMismatch, _, _ := EvaluateSubtitleHygiene(subs); subMismatch {
			flags = append(flags, FlagSubtitleMismatch)
		}
	}

	needs := false
	for _, fl := range flags {
		switch fl {
		case FlagNonHEVC:
			if profile == nil || !profile.SkipIfHEVC || !isHEVC {
				needs = true
			}
		case FlagHEAAC51, FlagIncompatibleAudio:
			if profile == nil || profile.NormalizeAudio {
				needs = true
			}
		case FlagMissingDefaultAudio:
			if profile == nil || profile.EnforceEnglishDefaultAudio {
				needs = true
			}
		}
	}
	return flags, needs
}

// EvaluateFile constructs a deterministic ffmpeg plan for a file + rule profile + hardware capabilities.
func (e *FFmpegTranscodeEngine) EvaluateFile(file *MediaFile, profile *TranscodeProfile, caps TranscodeCapabilities) TranscodePlan {
	if profile == nil {
		profile = &TranscodeProfile{
			TargetVideoCodec:           "hevc",
			PreferQSV:                  true,
			CPUFallback:                true,
			VideoCRF:                   22,
			QSVGlobalQuality:           23,
			SkipIfHEVC:                 true,
			NormalizeAudio:             true,
			TargetAudioCodec:           "eac3",
			TargetAudioBitrate:         "384k",
			TargetAudioChannels:        6,
			IncompatibleAudioCodecs:    []string{"he-aac", "aac_he", "aac_he_v2", "opus", "dts", "truehd"},
			EnforceEnglishDefaultAudio: true,
			OutputContainer:            "mkv",
		}
	}

	ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(profile.OutputContainer)), ".")
	if ext == "" {
		ext = "mkv"
	}

	vc := strings.ToLower(file.VideoCodec)
	isHEVC := vc == "hevc" || vc == "h265"
	videoNeedsEncode := vc != "" && !isHEVC

	incompatSet := make(map[string]bool, len(profile.IncompatibleAudioCodecs))
	for _, c := range profile.IncompatibleAudioCodecs {
		incompatSet[strings.ToLower(strings.TrimSpace(c))] = true
	}

	primaryAudio := pickPrimaryEnglishAudio(file.AudioStreams)
	audioNeedsNormalize := make(map[int]bool)
	anyAudioNormalize := false
	if profile.NormalizeAudio {
		for _, a := range file.AudioStreams {
			if a.Channels >= 6 {
				cLower := strings.ToLower(a.Codec)
				if a.IsHEAAC || incompatSet[cLower] {
					audioNeedsNormalize[a.AudioIndex] = true
					anyAudioNormalize = true
				}
			}
		}
	}

	needDefaultFix := profile.EnforceEnglishDefaultAudio && len(file.AudioStreams) > 0 && (!primaryAudio.IsDefault || primaryAudio.AudioIndex != 0)

	if !videoNeedsEncode && !anyAudioNormalize && !needDefaultFix {
		return TranscodePlan{
			NeedsWork:   false,
			SkipReason:  "File already complies with HEVC video, compatible surround audio, and primary English default audio.",
			VideoAction: "copy",
			AudioAction: "copy",
			EncoderUsed: "copy",
			OutputExt:   ext,
		}
	}

	args := []string{"-y", "-hide_banner", "-progress", "pipe:1", "-nostats"}

	videoAction := "copy"
	encoderUsed := "copy"
	useQSV := videoNeedsEncode && profile.PreferQSV && caps.QSVAvailable
	if videoNeedsEncode {
		if useQSV {
			videoAction = "hevc_qsv"
			encoderUsed = "hevc_qsv"
			args = append(args, "-init_hw_device", "qsv=hw", "-filter_hw_device", "hw")
		} else {
			videoAction = "libx265"
			encoderUsed = "libx265"
		}
	}

	args = append(args, "-i", file.FilePath)

	// Map video first, then reorder audio so primary English track is a:0, then keep subtitles.
	args = append(args, "-map", "0:v:0")
	orderedAudio := make([]AudioStreamInfo, 0, len(file.AudioStreams))
	if len(file.AudioStreams) > 0 {
		orderedAudio = append(orderedAudio, primaryAudio)
		for _, a := range file.AudioStreams {
			if a.AudioIndex != primaryAudio.AudioIndex {
				orderedAudio = append(orderedAudio, a)
			}
		}
		for _, a := range orderedAudio {
			args = append(args, "-map", fmt.Sprintf("0:a:%d", a.AudioIndex))
		}
	} else {
		args = append(args, "-map", "0:a?")
	}
	args = append(args, "-map", "0:s?", "-c:s", "copy")

	// Video encoder flags
	if videoAction == "hevc_qsv" {
		q := profile.QSVGlobalQuality
		if q <= 0 {
			q = 23
		}
		args = append(args, "-c:v", "hevc_qsv", "-preset", "medium", "-global_quality", strconv.Itoa(q), "-look_ahead", "1")
	} else if videoAction == "libx265" {
		crf := profile.VideoCRF
		if crf <= 0 {
			crf = 22
		}
		args = append(args, "-c:v", "libx265", "-preset", "medium", "-crf", strconv.Itoa(crf))
	} else {
		args = append(args, "-c:v", "copy")
	}

	// Audio encoder & default disposition flags
	audioAction := "copy"
	targetACodec := profile.TargetAudioCodec
	if targetACodec == "" {
		targetACodec = "eac3"
	}
	targetBitrate := profile.TargetAudioBitrate
	if targetBitrate == "" {
		targetBitrate = "384k"
	}
	targetCh := profile.TargetAudioChannels
	if targetCh <= 0 {
		targetCh = 6
	}

	if len(orderedAudio) > 0 {
		for outIdx, a := range orderedAudio {
			if audioNeedsNormalize[a.AudioIndex] {
				audioAction = "normalize_" + targetACodec
				ch := a.Channels
				if ch > targetCh {
					ch = targetCh
				}
				args = append(args,
					fmt.Sprintf("-c:a:%d", outIdx), targetACodec,
					fmt.Sprintf("-b:a:%d", outIdx), targetBitrate,
					fmt.Sprintf("-ac:a:%d", outIdx), strconv.Itoa(ch),
				)
			} else {
				args = append(args, fmt.Sprintf("-c:a:%d", outIdx), "copy")
			}
		}
		if profile.EnforceEnglishDefaultAudio {
			if audioAction == "copy" {
				audioAction = "fix_default_only"
			}
			args = append(args, "-disposition:a", "0", "-disposition:a:0", "default")
		}
	} else {
		args = append(args, "-c:a", "copy")
	}

	summaryParts := make([]string, 0, 3)
	switch videoAction {
	case "hevc_qsv":
		summaryParts = append(summaryParts, "Video -> HEVC (Intel QSV)")
	case "libx265":
		summaryParts = append(summaryParts, "Video -> HEVC (CPU libx265)")
	default:
		summaryParts = append(summaryParts, "Video -> copy (HEVC)")
	}
	if anyAudioNormalize {
		summaryParts = append(summaryParts, fmt.Sprintf("Audio -> %s 5.1 @ %s", strings.ToUpper(targetACodec), targetBitrate))
	} else {
		summaryParts = append(summaryParts, "Audio -> copy")
	}
	if profile.EnforceEnglishDefaultAudio && len(orderedAudio) > 0 {
		summaryParts = append(summaryParts, "disposition:a:0 default")
	}

	return TranscodePlan{
		NeedsWork:       true,
		VideoAction:     videoAction,
		AudioAction:     audioAction,
		PrimaryAudioIdx: primaryAudio.AudioIndex,
		Summary:         strings.Join(summaryParts, " · "),
		EncoderUsed:     encoderUsed,
		OutputExt:       ext,
		Args:            args,
		CommandString:   "ffmpeg " + strings.Join(args, " ") + " <temp_output." + ext + ">",
	}
}

func (e *FFmpegTranscodeEngine) Execute(
	ctx context.Context,
	job *TranscodeJob,
	file *MediaFile,
	profile *TranscodeProfile,
	onProgress func(TranscodeProgress),
) (*TranscodeOutcome, error) {
	caps := e.Capabilities(ctx)
	plan := e.EvaluateFile(file, profile, caps)
	if !plan.NeedsWork {
		return &TranscodeOutcome{
			Skipped:       true,
			SkipReason:    plan.SkipReason,
			EncoderUsed:   plan.EncoderUsed,
			PlannedAction: "Skip (already compliant)",
			CommandString: plan.CommandString,
			OriginalBytes: file.SizeBytes,
			OutputBytes:   file.SizeBytes,
		}, nil
	}

	if job.Mode == JobModeDryRun {
		return &TranscodeOutcome{
			Skipped:       false,
			EncoderUsed:   plan.EncoderUsed,
			PlannedAction: "[DRY RUN] " + plan.Summary,
			CommandString: plan.CommandString,
			OriginalBytes: file.SizeBytes,
			OutputBytes:   file.SizeBytes,
			BytesSaved:    0,
			OutputPath:    file.FilePath,
		}, nil
	}

	if !caps.FFmpegAvailable || !caps.FFprobeAvailable {
		return nil, fmt.Errorf("ffmpeg/ffprobe binaries are not available in this runtime")
	}

	cfg := e.resolver.Resolve(ctx)
	tempDir := cfg.TranscodeTempDir
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		return nil, fmt.Errorf("prepare temp dir %s: %w", tempDir, err)
	}

	tempOutput := filepath.Join(tempDir, fmt.Sprintf("media-transcode-%s.%s", job.ID, plan.OutputExt))
	defer func() { _ = os.Remove(tempOutput) }()

	fullArgs := append(append([]string{}, plan.Args...), tempOutput)
	cmd := exec.CommandContext(ctx, e.ffmpegBin, fullArgs...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ffmpeg: %w", err)
	}

	// Stream ffmpeg -progress pipe:1 key=value lines.
	scanner := bufio.NewScanner(stdout)
	var curFPS float64
	var curOutTimeUs int64
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "fps":
			curFPS, _ = strconv.ParseFloat(strings.TrimSpace(v), 64)
		case "out_time_us":
			curOutTimeUs, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		case "progress":
			if onProgress != nil && file.DurationSec > 0 {
				elapsedSec := float64(curOutTimeUs) / 1_000_000.0
				pct := math.Min(99.5, math.Max(0, (elapsedSec/file.DurationSec)*100.0))
				eta := 0
				if elapsedSec > 0 && pct > 0 && pct < 100 {
					remRatio := (100.0 - pct) / pct
					eta = int(elapsedSec * remRatio)
				}
				onProgress(TranscodeProgress{
					JobID:       job.ID,
					ProgressPct: math.Round(pct*10) / 10,
					FPS:         math.Round(curFPS*10) / 10,
					ETASeconds:  eta,
					Status:      JobStatusRunning,
				})
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		errTail := strings.TrimSpace(stderr.String())
		if len(errTail) > 500 {
			errTail = errTail[len(errTail)-500:]
		}
		return nil, fmt.Errorf("ffmpeg exited with error: %w (%s)", err, errTail)
	}

	// Post-encode ffprobe sanity check before touching the original file.
	outInfo, err := os.Stat(tempOutput)
	if err != nil || outInfo.Size() == 0 {
		return nil, fmt.Errorf("post-encode validation failed: output file missing or empty")
	}
	outProbe, err := e.ProbeFile(ctx, tempOutput)
	if err != nil {
		return nil, fmt.Errorf("post-encode ffprobe failed: %w", err)
	}
	if outProbe.VideoCodec == "" {
		return nil, fmt.Errorf("post-encode validation failed: output contains no valid video stream")
	}
	if len(file.AudioStreams) > 0 && len(outProbe.AudioStreams) == 0 {
		return nil, fmt.Errorf("post-encode validation failed: output lost all audio streams")
	}
	if file.DurationSec > 10 && outProbe.DurationSec > 0 {
		diff := math.Abs(file.DurationSec - outProbe.DurationSec)
		maxAllowed := math.Max(5.0, file.DurationSec*0.03)
		if diff > maxAllowed {
			return nil, fmt.Errorf("post-encode validation failed: duration mismatch (orig=%.1fs, out=%.1fs)", file.DurationSec, outProbe.DurationSec)
		}
	}

	// Atomic swap into destination directory (preserving container extension when changing container).
	destPath := file.FilePath
	origExt := strings.TrimPrefix(strings.ToLower(filepath.Ext(file.FilePath)), ".")
	if origExt != plan.OutputExt {
		destPath = strings.TrimSuffix(file.FilePath, filepath.Ext(file.FilePath)) + "." + plan.OutputExt
	}

	keepBackup := cfg.TranscodeKeepBackup || (profile != nil && profile.KeepBackup)
	if err := atomicReplaceMediaFile(tempOutput, file.FilePath, destPath, keepBackup); err != nil {
		return nil, fmt.Errorf("atomic swap failed: %w", err)
	}

	saved := file.SizeBytes - outInfo.Size()
	return &TranscodeOutcome{
		Skipped:       false,
		EncoderUsed:   plan.EncoderUsed,
		PlannedAction: plan.Summary,
		CommandString: plan.CommandString,
		OriginalBytes: file.SizeBytes,
		OutputBytes:   outInfo.Size(),
		BytesSaved:    saved,
		OutputPath:    destPath,
		UpdatedProbe:  outProbe,
	}, nil
}

// atomicReplaceMediaFile stages the encoded file in the destination directory and atomically swaps it in.
func atomicReplaceMediaFile(tempOutput, origPath, destPath string, keepBackup bool) error {
	destDir := filepath.Dir(destPath)
	stagedPath := filepath.Join(destDir, "."+filepath.Base(destPath)+".media-swap.tmp")
	defer func() { _ = os.Remove(stagedPath) }()

	// Fast rename if same filesystem, otherwise stream-copy to staged sibling file.
	if err := os.Rename(tempOutput, stagedPath); err != nil {
		if err := copyFileSync(tempOutput, stagedPath); err != nil {
			return fmt.Errorf("stage output: %w", err)
		}
	}

	if keepBackup {
		bakPath := origPath + ".bak"
		if err := os.Rename(origPath, bakPath); err != nil {
			return fmt.Errorf("create backup %s: %w", bakPath, err)
		}
		if err := os.Rename(stagedPath, destPath); err != nil {
			_ = os.Rename(bakPath, origPath)
			return fmt.Errorf("swap staged into %s: %w", destPath, err)
		}
		return nil
	}

	if destPath == origPath {
		if err := os.Rename(stagedPath, destPath); err != nil {
			return fmt.Errorf("replace %s: %w", destPath, err)
		}
		return nil
	}

	if err := os.Rename(stagedPath, destPath); err != nil {
		return fmt.Errorf("move staged to %s: %w", destPath, err)
	}
	_ = os.Remove(origPath)
	return nil
}

func copyFileSync(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
