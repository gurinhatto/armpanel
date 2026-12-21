package sys

import (
	"sort"
	"sync/atomic"
	"time"
)

// Options tune the collector.
type Options struct {
	// GPULoadPath points at a sysfs file exposing GPU busy percent, for
	// vendor kernels whose path is not auto-detected.
	GPULoadPath string
	// DockerSocket overrides the container engine socket path.
	DockerSocket string
}

// Snapshot is one complete sample of the system.
type Snapshot struct {
	Time       time.Time
	Host       HostInfo
	CPU        CPUStats
	Mem        MemStats
	Accel      []Accel
	Thermal    Thermal
	Mounts     []Mount
	Blocks     []BlockDev
	Net        []NetIf
	Containers Containers
	Procs      []Proc
}

// Collector samples the system and keeps the previous counters needed for
// computing rates.
type Collector struct {
	opts     Options
	host     HostInfo
	parts    map[int]string
	prevTime time.Time
	prevStat procStat
	prevDisk map[string]diskRaw
	prevNet  map[string]netRaw
	prevProc map[int]procPrev
	users    map[uint32]string

	eng           atomic.Pointer[engine]
	engineRetry   int
	engineRetryAt time.Time
	inspect       map[string]inspected
	prevCtr       map[string]ctrRaw
	ctrNames      map[string]string
}

// NewCollector builds a collector.
func NewCollector(o Options) *Collector {
	return &Collector{opts: o, host: staticHost(), parts: cpuParts(), inspect: map[string]inspected{}}
}

// Collect takes a sample. The first sample has zero rates.
func (c *Collector) Collect() *Snapshot {
	now := time.Now()
	secs := 0.0
	if !c.prevTime.IsZero() {
		secs = now.Sub(c.prevTime).Seconds()
	}
	s := &Snapshot{Time: now, Host: c.host}
	s.Host.readDynamic()

	ps := readProcStat()
	s.Host.Running, s.Host.Blocked = ps.running, ps.blocked
	s.Host.BootTime = time.Unix(ps.btime, 0)
	s.CPU = c.cpu(ps, secs)
	c.prevStat = ps

	s.Mem = readMem()
	s.Accel = readAccel(c.opts.GPULoadPath)
	s.Thermal = readThermal()
	s.Mounts = readMounts()
	s.Blocks = c.readBlocks(secs)
	s.Net = c.readNet(secs)
	s.Containers = c.readContainers(secs, s.Mem.Total)
	s.Procs = c.readProcs(secs, s.Mem.Total, s.Host.BootTime)
	c.prevTime = now
	return s
}

func (c *Collector) cpu(ps procStat, secs float64) CPUStats {
	var st CPUStats
	busy, parts := usage(ps.total, c.prevStat.total)
	st.Total = busy
	st.User, st.Nice, st.System, st.Idle = parts[0], parts[1], parts[2], parts[3]
	st.IOWait, st.IRQ, st.SoftIRQ, st.Steal = parts[4], parts[5], parts[6], parts[7]
	st.CtxtPerSec = rate(ps.ctxt, c.prevStat.ctxt, secs)
	st.IntrPerSec = rate(ps.intr, c.prevStat.intr, secs)

	ids := make([]int, 0, len(ps.cores))
	for id := range ps.cores {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		core := CoreStat{ID: id, Part: c.parts[id]}
		if prev, ok := c.prevStat.cores[id]; ok {
			core.Usage, _ = usage(ps.cores[id], prev)
		}
		readCoreFreq(&core)
		st.Cores = append(st.Cores, core)
	}
	return st
}
