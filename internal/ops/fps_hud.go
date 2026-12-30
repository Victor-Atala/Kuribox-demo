package ops

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	hulkPerfFPSRe       = regexp.MustCompile(`perf:\s*([0-9]+(?:\.[0-9]+)?)\s*fps`)
	hulkWorldUpdateRe   = regexp.MustCompile(`world update:\s*([0-9]+(?:\.[0-9]+)?)\s*s\b.*\bpresents=(\d+)`)
	gears3D3D12StatsRe  = regexp.MustCompile(`D3D12STATS\s+seconds=([0-9]+(?:\.[0-9]+)?)\s+frames=(\d+)`)
	gears3CogboxFPSRe   = regexp.MustCompile(`gow3_max_fps:.*\bengine frames\s+([0-9]+(?:\.[0-9]+)?)/s`)
	gears3FrameLogFPSRe = regexp.MustCompile(`gow2_frame_log:.*\(([0-9]+(?:\.[0-9]+)?)\s*fps\)`)
)

// ParseGears3LogFPS extracts the most recent FPS measurement from COGBox (gow2_frame_log / gow3_max_fps) or gow3-recomp (D3D12STATS).
func ParseGears3LogFPS(tail string) (float64, bool) {
	lines := strings.Split(tail, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if m := gears3FrameLogFPSRe.FindStringSubmatch(lines[i]); len(m) == 2 {
			if fps, err := strconv.ParseFloat(m[1], 64); err == nil && fps > 0 {
				return fps, true
			}
		}
		if m := gears3CogboxFPSRe.FindStringSubmatch(lines[i]); len(m) == 2 {
			if fps, err := strconv.ParseFloat(m[1], 64); err == nil && fps > 0 {
				return fps, true
			}
		}
		if m := gears3D3D12StatsRe.FindStringSubmatch(lines[i]); len(m) == 3 {
			secs, err1 := strconv.ParseFloat(m[1], 64)
			frames, err2 := strconv.ParseFloat(m[2], 64)
			if err1 == nil && err2 == nil && secs > 0.05 && frames > 0 {
				return frames / secs, true
			}
		}
	}
	return 0, false
}

// ReadLatestGears3FPS tails the newest .log directly in logDir or one session subfolder deep (COGBox).
func ReadLatestGears3FPS(logDir string, minModTime time.Time) (float64, bool) {
	return readLatestLogFPS(logDir, minModTime, ParseGears3LogFPS)
}

func readLatestLogFPS(logDir string, minModTime time.Time, parse func(string) (float64, bool)) (float64, bool) {
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return 0, false
	}
	cutoff := minModTime.Add(-2 * time.Second)
	var newestPath string
	var newestTime time.Time
	checkFile := func(fullPath string, info os.FileInfo) {
		if info == nil || info.IsDir() || !strings.HasSuffix(strings.ToLower(info.Name()), ".log") {
			return
		}
		if info.ModTime().Before(cutoff) {
			return
		}
		if newestPath == "" || info.ModTime().After(newestTime) {
			newestPath = fullPath
			newestTime = info.ModTime()
		}
	}
	for _, e := range entries {
		full := filepath.Join(logDir, e.Name())
		if e.IsDir() {
			if subEntries, subErr := os.ReadDir(full); subErr == nil {
				for _, se := range subEntries {
					if !se.IsDir() && strings.HasSuffix(strings.ToLower(se.Name()), ".log") {
						if si, err := se.Info(); err == nil {
							checkFile(filepath.Join(full, se.Name()), si)
						}
					}
				}
			}
			continue
		}
		if info, err := e.Info(); err == nil {
			checkFile(full, info)
		}
	}
	if newestPath == "" {
		return 0, false
	}
	f, err := os.Open(newestPath)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	const tailBytes int64 = 128 * 1024
	if st, err := f.Stat(); err == nil && st.Size() > tailBytes {
		_, _ = f.Seek(st.Size()-tailBytes, io.SeekStart)
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return 0, false
	}
	return parse(string(raw))
}

// ParseHulkLogFPS extracts the most recent FPS measurement from HulkRecompiled log lines.
func ParseHulkLogFPS(tail string) (float64, bool) {
	lines := strings.Split(tail, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if m := hulkPerfFPSRe.FindStringSubmatch(line); len(m) == 2 {
			if fps, err := strconv.ParseFloat(m[1], 64); err == nil && fps > 0 {
				return fps, true
			}
		}
		if m := hulkWorldUpdateRe.FindStringSubmatch(line); len(m) == 3 {
			secs, err1 := strconv.ParseFloat(m[1], 64)
			presents, err2 := strconv.ParseFloat(m[2], 64)
			if err1 == nil && err2 == nil && secs > 0.05 && presents > 0 {
				return presents / secs, true
			}
		}
	}
	return 0, false
}

// ReadLatestHulkFPS tails the newest Hulk log file modified at or after minModTime.
func ReadLatestHulkFPS(logDir string, minModTime time.Time) (float64, bool) {
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return 0, false
	}
	cutoff := minModTime.Add(-2 * time.Second)
	var newestPath string
	var newestTime time.Time
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".log") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().Before(cutoff) {
			continue
		}
		if newestPath == "" || info.ModTime().After(newestTime) {
			newestPath = filepath.Join(logDir, e.Name())
			newestTime = info.ModTime()
		}
	}
	if newestPath == "" {
		return 0, false
	}

	f, err := os.Open(newestPath)
	if err != nil {
		return 0, false
	}
	defer f.Close()

	const tailBytes int64 = 32 * 1024
	if st, err := f.Stat(); err == nil && st.Size() > tailBytes {
		_, _ = f.Seek(st.Size()-tailBytes, io.SeekStart)
	}
	buf, err := io.ReadAll(f)
	if err != nil {
		return 0, false
	}
	return ParseHulkLogFPS(string(buf))
}

// FormatFPSBadgeText formats a floating-point FPS value cleanly for corner HUD rendering.
func FormatFPSBadgeText(fps float64, ok bool) string {
	if !ok || fps <= 0 {
		return "FPS: --"
	}
	return fmt.Sprintf("FPS: %d", int(math.Round(fps)))
}
