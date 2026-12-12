package sys

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// cpuTimes holds jiffies: user nice system idle iowait irq softirq steal.
type cpuTimes [8]uint64

func (t cpuTimes) sum() uint64 {
	var s uint64
	for _, v := range t {
		s += v
	}
	return s
}

// CoreStat is the state of one CPU core.
type CoreStat struct {
	ID       int
	Usage    float64 // percent busy
	CurFreq  int64   // kHz
	MinFreq  int64   // kHz (scaling)
	MaxFreq  int64   // kHz (scaling)
	HWMax    int64   // kHz (cpuinfo_max_freq)
	Governor string
	Part     string // e.g. "A76", "A55"
	Policy   string // cpufreq policy (cluster), e.g. "policy0"
}

// CPUStats is the system-wide CPU picture.
type CPUStats struct {
	Total      float64
	User       float64
	Nice       float64
	System     float64
	IOWait     float64
	IRQ        float64
	SoftIRQ    float64
	Steal      float64
	Idle       float64
	Cores      []CoreStat
	CtxtPerSec float64
	IntrPerSec float64
}

// Known ARM core part numbers (MIDR part field) for big.LITTLE labelling.
var armParts = map[string]string{
	"0xd03": "A53", "0xd04": "A35", "0xd05": "A55", "0xd07": "A57",
	"0xd08": "A72", "0xd09": "A73", "0xd0a": "A75", "0xd0b": "A76",
	"0xd0d": "A77", "0xd41": "A78", "0xd44": "X1", "0xd46": "A510",
	"0xd47": "A710", "0xd48": "X2", "0xd4d": "A715", "0xd4e": "X3",
	"0xd80": "A520", "0xd81": "A720", "0xd82": "X4",
}

// cpuParts maps processor index to a short core name.
func cpuParts() map[int]string {
	out := map[int]string{}
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return out
	}
	defer f.Close()
	cur := -1
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "processor":
			cur = atoi(v)
		case "CPU part":
			if name, ok := armParts[strings.ToLower(v)]; ok {
				out[cur] = name
			}
		}
	}
	return out
}

type procStat struct {
	total   cpuTimes
	cores   map[int]cpuTimes
	ctxt    uint64
	intr    uint64
	running int
	blocked int
	btime   int64
}

func readProcStat() procStat {
	ps := procStat{cores: map[int]cpuTimes{}}
	f, err := os.Open("/proc/stat")
	if err != nil {
		return ps
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		switch {
		case strings.HasPrefix(fields[0], "cpu"):
			var t cpuTimes
			for i := 0; i < 8 && i+1 < len(fields); i++ {
				t[i] = atou(fields[i+1])
			}
			if fields[0] == "cpu" {
				ps.total = t
			} else {
				ps.cores[atoi(fields[0][3:])] = t
			}
		case fields[0] == "ctxt":
			ps.ctxt = atou(fields[1])
		case fields[0] == "intr":
			ps.intr = atou(fields[1])
		case fields[0] == "procs_running":
			ps.running = atoi(fields[1])
		case fields[0] == "procs_blocked":
			ps.blocked = atoi(fields[1])
		case fields[0] == "btime":
			ps.btime = int64(atou(fields[1]))
		}
	}
	return ps
}

func usage(cur, prev cpuTimes) (busy float64, parts [8]float64) {
	var d cpuTimes
	for i := range cur {
		if cur[i] >= prev[i] {
			d[i] = cur[i] - prev[i]
		}
	}
	s := d.sum()
	if s == 0 {
		return 0, parts
	}
	for i := range d {
		parts[i] = float64(d[i]) / float64(s) * 100
	}
	idle := float64(d[3]+d[4]) / float64(s) * 100
	return clamp(100-idle, 0, 100), parts
}

func readCoreFreq(c *CoreStat) {
	base := fmt.Sprintf("/sys/devices/system/cpu/cpu%d/cpufreq/", c.ID)
	c.CurFreq, _ = readInt(base + "scaling_cur_freq")
	c.MinFreq, _ = readInt(base + "scaling_min_freq")
	c.MaxFreq, _ = readInt(base + "scaling_max_freq")
	c.HWMax, _ = readInt(base + "cpuinfo_max_freq")
	if c.HWMax == 0 {
		c.HWMax = c.MaxFreq
	}
	c.Governor = readString(base + "scaling_governor")
	c.Policy = linkBase(fmt.Sprintf("/sys/devices/system/cpu/cpu%d/cpufreq", c.ID))
}
