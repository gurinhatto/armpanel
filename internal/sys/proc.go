package sys

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// clkTck is USER_HZ; it is 100 on every arm64/armhf Linux kernel.
const clkTck = 100

// Proc is one process.
type Proc struct {
	PID       int
	PPID      int
	Name      string
	Cmd       string
	User      string
	UID       uint32
	State     string
	Nice      int
	Threads   int
	CPU       float64 // percent of ONE core (like top); can exceed 100
	RSS       uint64
	VSZ       uint64
	MemPct    float64
	Start     time.Time
	ReadBps   float64 // -1 = not readable (needs root)
	WriteBps  float64
	LastCPU   int
	Kernel    bool   // kernel thread
	Container string // container name, "" on the host
}

type procPrev struct {
	start  uint64
	ticks  uint64
	rd, wr uint64
	ioOK   bool
}

func (c *Collector) readProcs(secs float64, memTotal uint64, boot time.Time) []Proc {
	d, err := os.Open("/proc")
	if err != nil {
		return nil
	}
	names, _ := d.Readdirnames(-1)
	d.Close()

	page := uint64(os.Getpagesize())
	cur := make(map[int]procPrev, len(names))
	out := make([]Proc, 0, len(names))
	for _, n := range names {
		pid, err := strconv.Atoi(n)
		if err != nil {
			continue
		}
		base := "/proc/" + n
		raw, err := os.ReadFile(base + "/stat")
		if err != nil {
			continue
		}
		s := string(raw)
		lp, rp := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if lp < 0 || rp < lp || rp+2 > len(s) {
			continue
		}
		f := strings.Fields(s[rp+2:])
		if len(f) < 22 {
			continue
		}
		// f[i] is stat field i+3 (1-based numbering in proc(5)).
		p := Proc{PID: pid, Name: s[lp+1 : rp], State: f[0], PPID: atoi(f[1]), ReadBps: -1, WriteBps: -1}
		ticks := atou(f[11]) + atou(f[12])
		p.Nice = atoi(f[16])
		p.Threads = atoi(f[17])
		start := atou(f[19])
		p.VSZ = atou(f[20])
		p.RSS = atou(f[21]) * page
		if len(f) > 36 {
			p.LastCPU = atoi(f[36])
		}
		p.Start = boot.Add(time.Duration(start) * time.Second / clkTck)
		p.Kernel = pid == 2 || p.PPID == 2
		if memTotal > 0 {
			p.MemPct = float64(p.RSS) / float64(memTotal) * 100
		}

		if fi, err := os.Stat(base); err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				p.UID = st.Uid
				p.User = c.userName(st.Uid)
			}
		}
		if len(c.ctrNames) > 0 && !p.Kernel {
			p.Container = c.containerOfPid(n)
		}
		if cl, err := os.ReadFile(base + "/cmdline"); err == nil && len(cl) > 0 {
			p.Cmd = strings.TrimSpace(strings.ReplaceAll(string(cl), "\x00", " "))
		}
		if p.Cmd == "" {
			p.Cmd = "[" + p.Name + "]"
		}

		pv := procPrev{start: start, ticks: ticks}
		if io, err := os.ReadFile(base + "/io"); err == nil {
			pv.ioOK = true
			for _, line := range strings.Split(string(io), "\n") {
				k, v, _ := strings.Cut(line, ":")
				switch k {
				case "read_bytes":
					pv.rd = atou(strings.TrimSpace(v))
				case "write_bytes":
					pv.wr = atou(strings.TrimSpace(v))
				}
			}
		}
		if prev, ok := c.prevProc[pid]; ok && prev.start == start && secs > 0 {
			if ticks >= prev.ticks {
				p.CPU = float64(ticks-prev.ticks) / clkTck / secs * 100
			}
			if pv.ioOK && prev.ioOK {
				p.ReadBps = rate(pv.rd, prev.rd, secs)
				p.WriteBps = rate(pv.wr, prev.wr, secs)
			}
		} else if pv.ioOK {
			p.ReadBps, p.WriteBps = 0, 0
		}
		cur[pid] = pv
		out = append(out, p)
	}
	c.prevProc = cur
	return out
}

func (c *Collector) userName(uid uint32) string {
	if c.users == nil {
		c.users = map[uint32]string{}
		if f, err := os.Open("/etc/passwd"); err == nil {
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				parts := strings.Split(sc.Text(), ":")
				if len(parts) > 2 {
					if id, err := strconv.ParseUint(parts[2], 10, 32); err == nil {
						c.users[uint32(id)] = parts[0]
					}
				}
			}
			f.Close()
		}
	}
	if n, ok := c.users[uid]; ok {
		return n
	}
	return strconv.FormatUint(uint64(uid), 10)
}

// Signal sends sig to pid.
func Signal(pid int, sig syscall.Signal) error {
	return syscall.Kill(pid, sig)
}

// Renice sets the nice value of pid.
func Renice(pid, nice int) error {
	return syscall.Setpriority(syscall.PRIO_PROCESS, pid, nice)
}

// ProcDetail returns human-readable details about a process for the
// describe view.
func ProcDetail(pid int) []KVString {
	base := fmt.Sprintf("/proc/%d", pid)
	var out []KVString
	add := func(k, v string) {
		if v != "" {
			out = append(out, KVString{k, v})
		}
	}
	if cl, err := os.ReadFile(base + "/cmdline"); err == nil {
		add("Command", strings.TrimSpace(strings.ReplaceAll(string(cl), "\x00", " ")))
	}
	if exe, err := os.Readlink(base + "/exe"); err == nil {
		add("Executable", exe)
	}
	if cwd, err := os.Readlink(base + "/cwd"); err == nil {
		add("Working dir", cwd)
	}
	want := map[string]bool{
		"Name": true, "State": true, "PPid": true, "Uid": true, "Gid": true, "Threads": true,
		"VmPeak": true, "VmSize": true, "VmRSS": true, "VmHWM": true, "VmSwap": true,
		"Cpus_allowed_list": true, "voluntary_ctxt_switches": true, "nonvoluntary_ctxt_switches": true,
	}
	if f, err := os.Open(base + "/status"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			k, v, ok := strings.Cut(sc.Text(), ":")
			if ok && want[k] {
				add(k, strings.Join(strings.Fields(v), " "))
			}
		}
		f.Close()
	}
	if fds, err := os.ReadDir(base + "/fd"); err == nil {
		add("Open FDs", strconv.Itoa(len(fds)))
	} else {
		add("Open FDs", "permission denied (run as root)")
	}
	add("OOM score", readString(base+"/oom_score"))
	add("OOM adj", readString(base+"/oom_score_adj"))
	if cg := readString(base + "/cgroup"); cg != "" {
		add("Cgroup", strings.ReplaceAll(cg, "\n", "  "))
	}
	if io := readString(base + "/io"); io != "" {
		add("IO", strings.Join(strings.Fields(strings.ReplaceAll(io, "\n", " ")), " "))
	}
	return out
}

// KVString is an ordered string pair.
type KVString struct{ Key, Value string }
