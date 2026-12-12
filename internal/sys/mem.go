package sys

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// MemStats is derived from /proc/meminfo. All sizes are bytes.
type MemStats struct {
	Total     uint64
	Free      uint64
	Available uint64
	Used      uint64
	Buffers   uint64
	Cached    uint64
	Shmem     uint64
	SwapTotal uint64
	SwapUsed  uint64
	UsedPct   float64
	SwapPct   float64
	// Raw keeps every meminfo field in file order for the detail view.
	Raw  []KV
	Zram []Zram
}

// KV is an ordered key/value pair.
type KV struct {
	Key   string
	Value uint64
}

// Zram describes a compressed RAM block device (common on Armbian).
type Zram struct {
	Name      string
	DiskSize  uint64
	Orig      uint64 // uncompressed data stored
	Compr     uint64 // compressed size
	MemUsed   uint64 // RAM actually consumed
	Algorithm string
}

func readMem() MemStats {
	var m MemStats
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return m
	}
	defer f.Close()
	vals := map[string]uint64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fs := strings.Fields(v)
		if len(fs) == 0 {
			continue
		}
		n := atou(fs[0])
		if len(fs) > 1 && fs[1] == "kB" {
			n *= 1024
		}
		vals[k] = n
		m.Raw = append(m.Raw, KV{k, n})
	}
	m.Total = vals["MemTotal"]
	m.Free = vals["MemFree"]
	m.Available = vals["MemAvailable"]
	if m.Available == 0 {
		m.Available = m.Free + vals["Buffers"] + vals["Cached"]
	}
	m.Buffers = vals["Buffers"]
	m.Cached = vals["Cached"] + vals["SReclaimable"]
	m.Shmem = vals["Shmem"]
	if m.Total > m.Available {
		m.Used = m.Total - m.Available
	}
	m.SwapTotal = vals["SwapTotal"]
	if m.SwapTotal > vals["SwapFree"] {
		m.SwapUsed = m.SwapTotal - vals["SwapFree"]
	}
	if m.Total > 0 {
		m.UsedPct = float64(m.Used) / float64(m.Total) * 100
	}
	if m.SwapTotal > 0 {
		m.SwapPct = float64(m.SwapUsed) / float64(m.SwapTotal) * 100
	}
	m.Zram = readZram()
	return m
}

func readZram() []Zram {
	var out []Zram
	devs, _ := filepath.Glob("/sys/block/zram*")
	for _, d := range devs {
		z := Zram{Name: filepath.Base(d)}
		ds, _ := readInt(d + "/disksize")
		z.DiskSize = uint64(ds)
		if z.DiskSize == 0 {
			continue
		}
		if f := strings.Fields(readString(d + "/mm_stat")); len(f) >= 3 {
			z.Orig, z.Compr, z.MemUsed = atou(f[0]), atou(f[1]), atou(f[2])
		}
		for _, a := range strings.Fields(readString(d + "/comp_algorithm")) {
			if strings.HasPrefix(a, "[") {
				z.Algorithm = strings.Trim(a, "[]")
			}
		}
		out = append(out, z)
	}
	return out
}
