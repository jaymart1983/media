package usenet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	// ErrPar2Failed indicates PAR2 verification and repair failed to restore damaged files.
	ErrPar2Failed = errors.New("par2 verification/repair failed")
	// ErrUnpackFailed indicates archive extraction failed (corrupt or wrong password).
	ErrUnpackFailed = errors.New("archive unpack failed")
	// ErrNoMediaFound indicates no playable video file remained after post-processing.
	ErrNoMediaFound = errors.New("no playable media file found after unpack")
)

// PostProcessResult reports the verified output media files and stage statuses.
type PostProcessResult struct {
	WorkDir      string   `json:"work_dir"`
	PrimaryVideo string   `json:"primary_video"`
	OutputFiles  []string `json:"output_files"`
	Par2Status   string   `json:"par2_status"`   // none | ok | repaired | skipped | failed
	UnpackStatus string   `json:"unpack_status"` // none | ok | failed
	CleanedFiles int      `json:"cleaned_files"`
}

var (
	videoExts = map[string]bool{
		".mkv": true, ".mp4": true, ".m4v": true, ".avi": true,
		".mov": true, ".ts": true, ".m2ts": true, ".webm": true, ".wmv": true,
	}
	junkExts = map[string]bool{
		".par2": true, ".nzb": true, ".nfo": true, ".sfv": true,
		".srr": true, ".srs": true, ".txt": true, ".url": true,
		".exe": true, ".bat": true, ".cmd": true, ".htm": true,
		".html": true, ".jpg": true, ".jpeg": true, ".png": true,
	}
	rxMultiPartRar   = regexp.MustCompile(`(?i)\.part(\d+)\.rar$`)
	rxSplitRarLegacy = regexp.MustCompile(`(?i)\.r\d{2,3}$`)
	rxSplit7z        = regexp.MustCompile(`(?i)\.7z\.(\d{3})$`)
)

// PostProcess runs PAR2 verify/repair, recursive archive unpack (RAR/7z/ZIP),
// obfuscated release handling, and junk cleanup inside workDir.
func PostProcess(ctx context.Context, workDir string, password string, onStage func(stage string)) (*PostProcessResult, error) {
	res := &PostProcessResult{
		WorkDir:      workDir,
		Par2Status:   "none",
		UnpackStatus: "none",
	}

	// 1. PAR2 verify & repair
	par2IndexFiles := findPar2IndexFiles(workDir)
	if len(par2IndexFiles) > 0 {
		if onStage != nil {
			onStage("verifying")
		}
		if par2Bin, err := exec.LookPath("par2"); err == nil && par2Bin != "" {
			repairedAny := false
			for _, pf := range par2IndexFiles {
				if err := runCmd(ctx, workDir, par2Bin, "verify", "-q", pf); err != nil {
					// Attempt PAR2 repair
					if repErr := runCmd(ctx, workDir, par2Bin, "repair", "-q", pf); repErr != nil {
						res.Par2Status = "failed"
						return res, fmt.Errorf("%w (%s): %v", ErrPar2Failed, filepath.Base(pf), repErr)
					}
					repairedAny = true
				}
			}
			if repairedAny {
				res.Par2Status = "repaired"
			} else {
				res.Par2Status = "ok"
			}
		} else {
			res.Par2Status = "skipped"
		}
	}

	// 2. Recursive archive extraction (up to 3 levels for nested rar/7z/zip)
	extractedArchives := make(map[string]bool)
	for pass := 0; pass < 3; pass++ {
		archives := findPrimaryArchives(workDir, extractedArchives)
		if len(archives) == 0 {
			break
		}
		if onStage != nil {
			onStage("unpacking")
		}
		for _, arch := range archives {
			extractedArchives[arch] = true
			if err := extractArchive(ctx, arch, filepath.Dir(arch), password); err != nil {
				res.UnpackStatus = "failed"
				return res, fmt.Errorf("%w (%s): %v", ErrUnpackFailed, filepath.Base(arch), err)
			}
			res.UnpackStatus = "ok"
		}
	}

	// 3. Cleanup junk files, Sample directories, and extracted archive parts
	if onStage != nil {
		onStage("postprocessing")
	}
	res.CleanedFiles = cleanupJunkAndArchives(workDir, len(extractedArchives) > 0)

	// 4. Discover playable video files sorted by size descending
	videos := findVideoFiles(workDir)
	if len(videos) == 0 {
		return res, ErrNoMediaFound
	}
	res.OutputFiles = videos
	res.PrimaryVideo = videos[0]
	return res, nil
}

func findPar2IndexFiles(dir string) []string {
	var indices []string
	var fallback []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		lower := strings.ToLower(d.Name())
		if !strings.HasSuffix(lower, ".par2") {
			return nil
		}
		if rxPar2Vol.MatchString(lower) {
			fallback = append(fallback, path)
		} else {
			indices = append(indices, path)
		}
		return nil
	})
	sort.Strings(indices)
	if len(indices) > 0 {
		return indices
	}
	sort.Strings(fallback)
	if len(fallback) > 0 {
		return fallback[:1]
	}
	return nil
}

func findPrimaryArchives(dir string, seen map[string]bool) []string {
	var out []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if seen[path] {
			return nil
		}
		lower := strings.ToLower(d.Name())
		if m := rxMultiPartRar.FindStringSubmatch(lower); len(m) == 2 {
			// Only invoke extractor on part1 / part01 / part001
			trimmed := strings.TrimLeft(m[1], "0")
			if trimmed == "1" {
				out = append(out, path)
			}
			return nil
		}
		if strings.HasSuffix(lower, ".rar") || strings.HasSuffix(lower, ".7z") || strings.HasSuffix(lower, ".zip") {
			out = append(out, path)
			return nil
		}
		if m := rxSplit7z.FindStringSubmatch(lower); len(m) == 2 && m[1] == "001" {
			out = append(out, path)
			return nil
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func extractArchive(ctx context.Context, archivePath, destDir, password string) error {
	lower := strings.ToLower(archivePath)

	// Prefer unar for RAR/RAR5 and general archives
	if unarBin, err := exec.LookPath("unar"); err == nil && unarBin != "" {
		args := []string{"-f", "-q", "-D", "-o", destDir}
		if password != "" {
			args = append(args, "-p", password)
		}
		args = append(args, archivePath)
		if err := runCmd(ctx, destDir, unarBin, args...); err == nil {
			return nil
		}
	}

	// Fallback to 7z for .7z/.rar/.zip
	if sevenZ, err := exec.LookPath("7z"); err == nil && sevenZ != "" {
		args := []string{"x", "-y", "-o" + destDir}
		if password != "" {
			args = append(args, "-p"+password)
		} else {
			args = append(args, "-p-")
		}
		args = append(args, archivePath)
		if err := runCmd(ctx, destDir, sevenZ, args...); err == nil {
			return nil
		}
	}

	// Fallback to unzip for .zip
	if strings.HasSuffix(lower, ".zip") {
		if unzipBin, err := exec.LookPath("unzip"); err == nil && unzipBin != "" {
			args := []string{"-o", "-q"}
			if password != "" {
				args = append(args, "-P", password)
			}
			args = append(args, archivePath, "-d", destDir)
			return runCmd(ctx, destDir, unzipBin, args...)
		}
	}

	return fmt.Errorf("no working archive extractor (unar/7z/unzip) succeeded for %s", filepath.Base(archivePath))
}

func runCmd(ctx context.Context, workDir, bin string, args ...string) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = workDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 240 {
			msg = msg[len(msg)-240:]
		}
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func cleanupJunkAndArchives(workDir string, removeArchives bool) int {
	removed := 0
	var sampleDirs []string
	_ = filepath.WalkDir(workDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == workDir {
			return nil
		}
		lowerName := strings.ToLower(d.Name())
		if d.IsDir() {
			if lowerName == "sample" || lowerName == "proof" || lowerName == "subs" {
				if lowerName != "subs" {
					sampleDirs = append(sampleDirs, path)
					return filepath.SkipDir
				}
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(lowerName))
		if junkExts[ext] {
			if os.Remove(path) == nil {
				removed++
			}
			return nil
		}
		if removeArchives {
			if ext == ".rar" || ext == ".zip" || ext == ".7z" || rxSplitRarLegacy.MatchString(lowerName) || rxSplit7z.MatchString(lowerName) {
				if os.Remove(path) == nil {
					removed++
				}
				return nil
			}
		}
		return nil
	})
	for _, sd := range sampleDirs {
		if os.RemoveAll(sd) == nil {
			removed++
		}
	}
	return removed
}

func findVideoFiles(workDir string) []string {
	type vid struct {
		path     string
		size     int64
		isSample bool
	}
	var all []vid
	_ = filepath.WalkDir(workDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if !videoExts[ext] {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil || info.Size() == 0 {
			return nil
		}
		lower := strings.ToLower(d.Name())
		isSample := strings.Contains(lower, "sample") && info.Size() < 150*1024*1024
		all = append(all, vid{path: path, size: info.Size(), isSample: isSample})
		return nil
	})

	sort.Slice(all, func(i, j int) bool {
		if all[i].isSample != all[j].isSample {
			return !all[i].isSample
		}
		return all[i].size > all[j].size
	})

	nonSample := make([]string, 0, len(all))
	for _, v := range all {
		if !v.isSample {
			nonSample = append(nonSample, v.path)
		}
	}
	if len(nonSample) > 0 {
		return nonSample
	}
	out := make([]string, 0, len(all))
	for _, v := range all {
		out = append(out, v.path)
	}
	return out
}
