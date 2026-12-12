// Package sys collects utilization data from Linux /proc and /sys.
// It is written for ARM single-board computers (Armbian / Orange Pi OS on
// Orange Pi 4 Pro) but degrades gracefully on any Linux system.
package sys

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func readString(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.Trim(string(b), "\x00\n"))
}

func readInt(p string) (int64, bool) {
	s := readString(p)
	if s == "" {
		return 0, false
	}
	f := strings.Fields(s)
	v, err := strconv.ParseInt(f[0], 10, 64)
	return v, err == nil
}

func atou(s string) uint64 {
	v, _ := strconv.ParseUint(s, 10, 64)
	return v
}

func atoi(s string) int {
	v, _ := strconv.Atoi(s)
	return v
}

func atof(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// rate returns (cur-prev)/secs, guarding against counter resets.
func rate(cur, prev uint64, secs float64) float64 {
	if secs <= 0 || cur < prev {
		return 0
	}
	return float64(cur-prev) / secs
}

// linkBase returns the base name of a symlink target, or "".
func linkBase(p string) string {
	t, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return filepath.Base(t)
}

// parseKV parses KEY=VALUE files such as /etc/os-release.
func parseKV(p string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(p)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return out
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
