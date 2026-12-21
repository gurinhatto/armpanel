package sys

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// Container is a container; running ones carry resource usage read from their cgroup.
type Container struct {
	ID       string
	State    string // running, paused, exited, created, restarting, dead
	Name     string
	Image    string
	Status   string // e.g. "Up 3 hours (healthy)"
	Runtime  string // docker, podman, containerd, crio
	PID      int    // init process on the host
	Started  time.Time
	Cmd      string
	Restart  string
	Ports    []string
	IPs      []string
	Mounts   []string
	HostNet  bool
	CgroupV2 bool
	Cgroup   string

	CPU      float64 // percent of ONE core, like the process view
	CPULimit float64 // cores, 0 = unlimited
	MemUsage uint64  // bytes, excluding inactive page cache (like `docker stats`)
	MemLimit uint64  // bytes, 0 = unlimited
	MemPct   float64 // of the limit, or of host RAM when unlimited
	PIDs     int64

	NetRxBps   float64
	NetTxBps   float64
	NetRxTotal uint64
	NetTxTotal uint64
	BlkRBps    float64
	BlkWBps    float64
	BlkRead    uint64
	BlkWrite   uint64
}

// Containers is the container section of a snapshot.
type Containers struct {
	List   []Container
	Source string // "docker API (/var/run/docker.sock)", "cgroup scan", ...
	Note   string // why names/actions may be unavailable
	API    bool   // actions (stop/restart) available through the engine API
}

// Live reports whether the container has processes (running or paused).
func (c Container) Live() bool { return c.State == "running" || c.State == "paused" }

// Running returns the containers that have processes.
func (c Containers) Running() []Container {
	var out []Container
	for _, ct := range c.List {
		if ct.Live() {
			out = append(out, ct)
		}
	}
	return out
}

type cgPaths struct {
	v2                    string // unified hierarchy dir
	cpu, mem, blkio, pids string // v1 controller dirs
}

type ctrRaw struct {
	cpuUsec, rx, tx, rd, wr uint64
}

// ---- engine API client (Docker and Podman share it) ----------------------

type engine struct {
	sock    string
	runtime string
	http    *http.Client
}

func newEngine(sock string) *engine {
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}
	rt := "docker"
	if strings.Contains(sock, "podman") {
		rt = "podman"
	}
	// No client-wide timeout: each request carries its own deadline, and stop
	// or restart legitimately take up to ~10s.
	return &engine{sock: sock, runtime: rt, http: &http.Client{Transport: tr}}
}

func (e *engine) do(method, path string, v any, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://engine"+path, nil)
	if err != nil {
		return err
	}
	resp, err := e.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified {
		var m struct{ Message string }
		_ = json.NewDecoder(resp.Body).Decode(&m)
		if m.Message == "" {
			m.Message = resp.Status
		}
		return errors.New(m.Message)
	}
	if v != nil {
		return json.NewDecoder(resp.Body).Decode(v)
	}
	return nil
}

// strList decodes a JSON string array that may also be a plain string or null.
type strList []string

func (s *strList) UnmarshalJSON(b []byte) error {
	var l []string
	if err := json.Unmarshal(b, &l); err == nil {
		*s = l
		return nil
	}
	var one string
	if err := json.Unmarshal(b, &one); err == nil && one != "" {
		*s = []string{one}
	}
	return nil
}

type apiContainer struct {
	ID     string `json:"Id"`
	Names  []string
	Image  string
	State  string
	Status string
	Ports  []struct {
		IP          string
		PrivatePort int
		PublicPort  int
		Type        string
	}
}

type apiInspect struct {
	State struct {
		Pid       int
		StartedAt string
	}
	Config struct {
		Cmd        strList
		Entrypoint strList
	}
	HostConfig struct {
		NetworkMode   string
		RestartPolicy struct{ Name string }
	}
	Mounts []struct {
		Source      string
		Destination string
		RW          bool
	}
	NetworkSettings struct {
		Networks map[string]struct{ IPAddress string }
	}
}

type inspected struct {
	pid     int
	started time.Time
	cmd     string
	restart string
	hostNet bool
	ips     []string
	mounts  []string
}

// findSocket returns the first usable engine socket.
func findSocket(override string) string {
	var cands []string
	if override != "" {
		cands = append(cands, strings.TrimPrefix(override, "unix://"))
	}
	if h := os.Getenv("DOCKER_HOST"); strings.HasPrefix(h, "unix://") {
		cands = append(cands, strings.TrimPrefix(h, "unix://"))
	}
	cands = append(cands, "/var/run/docker.sock", "/run/docker.sock", "/run/podman/podman.sock")
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" {
		cands = append(cands, xdg+"/docker.sock", xdg+"/podman/podman.sock")
	}
	cands = append(cands, fmt.Sprintf("/run/user/%d/docker.sock", os.Getuid()), fmt.Sprintf("/run/user/%d/podman/podman.sock", os.Getuid()))
	for _, c := range cands {
		if fi, err := os.Stat(c); err == nil && fi.Mode()&os.ModeSocket != 0 {
			return c
		}
	}
	return ""
}

// ---- collection -------------------------------------------------------------

func (c *Collector) readContainers(secs float64, memTotal uint64) Containers {
	var out Containers
	if c.eng.Load() == nil && (c.engineRetry == 0 || time.Since(c.engineRetryAt) > 30*time.Second) {
		c.engineRetryAt = time.Now()
		c.engineRetry++
		if s := findSocket(c.opts.DockerSocket); s != "" {
			c.eng.Store(newEngine(s))
		}
	}

	var list []Container
	if e := c.eng.Load(); e != nil {
		var api []apiContainer
		err := e.do(http.MethodGet, "/containers/json?all=1", &api, 2*time.Second)
		if err == nil {
			out.Source = e.runtime + " API (" + e.sock + ")"
			out.API = true
			list = c.fromAPI(e, api)
		} else {
			out.Note = fmt.Sprintf("%s: %v", e.sock, shortErr(err))
			if errors.Is(err, syscall.EACCES) || strings.Contains(err.Error(), "permission denied") {
				out.Note = "no permission on " + e.sock + " — run with sudo or add your user to the docker group for names and actions"
			}
		}
	}
	if !out.API {
		list = scanCgroups()
		if out.Source == "" {
			out.Source = "cgroup scan"
		} else {
			out.Source += ", cgroup scan"
		}
		if out.Note == "" && len(list) > 0 {
			out.Note = "no container engine socket found — showing cgroup IDs; actions send signals to the container's init process"
		}
	}

	cur := map[string]ctrRaw{}
	selfNet, _ := os.Readlink("/proc/self/ns/net")
	for i := range list {
		ct := &list[i]
		if !ct.Live() {
			continue // stopped: nothing to measure
		}
		cg := cgroupOf(ct.PID)
		ct.CgroupV2 = cg.v2 != ""
		ct.Cgroup = firstNonEmpty(cg.v2, cg.mem, cg.cpu)
		raw := readCgroup(cg, ct, memTotal)
		if !ct.HostNet && ct.PID > 0 {
			if ns, err := os.Readlink(fmt.Sprintf("/proc/%d/ns/net", ct.PID)); err == nil && ns == selfNet {
				ct.HostNet = true
			}
		}
		if !ct.HostNet && ct.PID > 0 {
			raw.rx, raw.tx = netDevTotals(fmt.Sprintf("/proc/%d/net/dev", ct.PID))
			ct.NetRxTotal, ct.NetTxTotal = raw.rx, raw.tx
		}
		ct.BlkRead, ct.BlkWrite = raw.rd, raw.wr
		if p, ok := c.prevCtr[ct.ID]; ok && secs > 0 {
			if raw.cpuUsec >= p.cpuUsec {
				ct.CPU = float64(raw.cpuUsec-p.cpuUsec) / (secs * 1e6) * 100
			}
			ct.NetRxBps = rate(raw.rx, p.rx, secs)
			ct.NetTxBps = rate(raw.tx, p.tx, secs)
			ct.BlkRBps = rate(raw.rd, p.rd, secs)
			ct.BlkWBps = rate(raw.wr, p.wr, secs)
		}
		cur[ct.ID] = raw
	}
	c.prevCtr = cur

	c.ctrNames = map[string]string{}
	for _, ct := range list {
		c.ctrNames[ct.ID] = ct.Name
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	out.List = list
	return out
}

func shortErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && len(s) > 80 {
		return s[i+2:]
	}
	return s
}

func (c *Collector) fromAPI(e *engine, api []apiContainer) []Container {
	seen := map[string]bool{}
	var list []Container
	for _, a := range api {
		ct := Container{ID: a.ID, State: a.State, Image: a.Image, Status: a.Status, Runtime: e.runtime}
		if ct.State == "" {
			ct.State = "running"
		}
		if len(a.Names) > 0 {
			ct.Name = strings.TrimPrefix(a.Names[0], "/")
		} else {
			ct.Name = shortID(a.ID)
		}
		for _, p := range a.Ports {
			switch {
			case p.PublicPort > 0:
				ct.Ports = append(ct.Ports, fmt.Sprintf("%d→%d/%s", p.PublicPort, p.PrivatePort, p.Type))
			case p.PrivatePort > 0:
				ct.Ports = append(ct.Ports, fmt.Sprintf("%d/%s", p.PrivatePort, p.Type))
			}
		}
		ct.Ports = dedupe(ct.Ports)

		if !ct.Live() {
			list = append(list, ct)
			continue
		}
		seen[a.ID] = true
		in, ok := c.inspect[a.ID]
		if !ok || in.pid == 0 || !exists(fmt.Sprintf("/proc/%d", in.pid)) {
			var r apiInspect
			if err := e.do(http.MethodGet, "/containers/"+a.ID+"/json", &r, 2*time.Second); err == nil {
				in = inspected{pid: r.State.Pid, restart: r.HostConfig.RestartPolicy.Name, hostNet: r.HostConfig.NetworkMode == "host"}
				in.started, _ = time.Parse(time.RFC3339Nano, r.State.StartedAt)
				in.cmd = strings.Join(append(append([]string{}, r.Config.Entrypoint...), r.Config.Cmd...), " ")
				for name, n := range r.NetworkSettings.Networks {
					if n.IPAddress != "" {
						in.ips = append(in.ips, n.IPAddress+" ("+name+")")
					}
				}
				for _, m := range r.Mounts {
					mode := "ro"
					if m.RW {
						mode = "rw"
					}
					in.mounts = append(in.mounts, fmt.Sprintf("%s → %s (%s)", m.Source, m.Destination, mode))
				}
				c.inspect[a.ID] = in
			}
		}
		ct.PID, ct.Started, ct.Cmd, ct.Restart = in.pid, in.started, in.cmd, in.restart
		ct.HostNet, ct.IPs, ct.Mounts = in.hostNet, in.ips, in.mounts
		list = append(list, ct)
	}
	for id := range c.inspect {
		if !seen[id] {
			delete(c.inspect, id)
		}
	}
	return list
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	out := s[:0]
	for _, x := range s {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// findHexID returns the first run of exactly 64 hex characters in s.
func findHexID(s string) string {
	run := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f' {
			run++
			continue
		}
		if run == 64 {
			return s[i-64 : i]
		}
		run = 0
	}
	if run == 64 {
		return s[len(s)-64:]
	}
	return ""
}

func runtimeOf(path string) string {
	switch {
	case strings.Contains(path, "libpod"):
		return "podman"
	case strings.Contains(path, "crio"):
		return "crio"
	case strings.Contains(path, "containerd"), strings.Contains(path, "kubepods"):
		return "containerd"
	case strings.Contains(path, "docker"):
		return "docker"
	}
	return "container"
}

// scanCgroups finds containers by walking the cgroup tree, for when no engine
// API is reachable (non-root user, containerd/k3s, ...).
func scanCgroups() []Container {
	root := "/sys/fs/cgroup"
	if !exists(root + "/cgroup.controllers") { // v1: walk the memory hierarchy
		root = "/sys/fs/cgroup/memory"
	}
	found := map[string]Container{}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if strings.Count(strings.TrimPrefix(p, root), "/") > 6 {
			return fs.SkipDir
		}
		id := findHexID(d.Name())
		if id == "" || !strings.Contains(p, "docker") && !strings.Contains(p, "libpod") &&
			!strings.Contains(p, "containerd") && !strings.Contains(p, "crio") && !strings.Contains(p, "kubepods") {
			return nil
		}
		if _, dup := found[id]; dup {
			return fs.SkipDir
		}
		pid := firstPid(p)
		if pid == 0 {
			return nil
		}
		comm := readString(fmt.Sprintf("/proc/%d/comm", pid))
		cmd := strings.TrimSpace(strings.ReplaceAll(readString(fmt.Sprintf("/proc/%d/cmdline", pid)), "\x00", " "))
		found[id] = Container{ID: id, State: "running", Name: shortID(id), Image: comm, Status: "running", Runtime: runtimeOf(p), PID: pid, Cmd: cmd}
		return fs.SkipDir
	})
	list := make([]Container, 0, len(found))
	for _, ct := range found {
		list = append(list, ct)
	}
	return list
}

func firstPid(dir string) int {
	f, err := os.Open(dir + "/cgroup.procs")
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if pid := atoi(strings.TrimSpace(sc.Text())); pid > 0 {
			return pid
		}
	}
	return 0
}

// cgroupOf resolves a process's cgroup directories (v2 unified or v1).
func cgroupOf(pid int) cgPaths {
	var cg cgPaths
	if pid <= 0 {
		return cg
	}
	f, err := os.Open(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return cg
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.SplitN(sc.Text(), ":", 3)
		if len(parts) != 3 {
			continue
		}
		ctrls, path := parts[1], parts[2]
		if parts[0] == "0" && ctrls == "" {
			if p := "/sys/fs/cgroup" + path; exists(p + "/cgroup.procs") {
				cg.v2 = p
			}
			continue
		}
		for _, ctl := range strings.Split(ctrls, ",") {
			dir := "/sys/fs/cgroup/" + ctrls + path
			switch ctl {
			case "cpuacct":
				cg.cpu = dir
			case "memory":
				cg.mem = dir
			case "blkio":
				cg.blkio = dir
			case "pids":
				cg.pids = dir
			}
		}
	}
	return cg
}

const unlimited = uint64(1) << 60

func statKey(path, key string) uint64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), " ")
		if ok && k == key {
			return atou(strings.TrimSpace(v))
		}
	}
	return 0
}

// readCgroup fills the container's usage fields and returns raw counters.
func readCgroup(cg cgPaths, ct *Container, memTotal uint64) ctrRaw {
	var raw ctrRaw
	if cg.v2 != "" {
		d := cg.v2
		raw.cpuUsec = statKey(d+"/cpu.stat", "usage_usec")
		if f := strings.Fields(readString(d + "/cpu.max")); len(f) == 2 && f[0] != "max" {
			if q, p := atof(f[0]), atof(f[1]); p > 0 {
				ct.CPULimit = q / p
			}
		}
		cur, _ := readInt(d + "/memory.current")
		inactive := statKey(d+"/memory.stat", "inactive_file")
		ct.MemUsage = subFloor(uint64(cur), inactive)
		if s := readString(d + "/memory.max"); s != "" && s != "max" {
			ct.MemLimit = atou(s)
		}
		raw.rd, raw.wr = ioStatV2(d + "/io.stat")
		ct.PIDs, _ = readInt(d + "/pids.current")
	} else {
		if cg.cpu != "" {
			ns, _ := readInt(cg.cpu + "/cpuacct.usage")
			raw.cpuUsec = uint64(ns) / 1000
			q, _ := readInt(strings.Replace(cg.cpu, "cpuacct", "cpu", 1) + "/cpu.cfs_quota_us")
			if q <= 0 {
				q, _ = readInt(cg.cpu + "/cpu.cfs_quota_us")
			}
			p, _ := readInt(cg.cpu + "/cpu.cfs_period_us")
			if q > 0 && p > 0 {
				ct.CPULimit = float64(q) / float64(p)
			}
		}
		if cg.mem != "" {
			u, _ := readInt(cg.mem + "/memory.usage_in_bytes")
			ct.MemUsage = subFloor(uint64(u), statKey(cg.mem+"/memory.stat", "total_inactive_file"))
			if l, ok := readInt(cg.mem + "/memory.limit_in_bytes"); ok && uint64(l) < unlimited {
				ct.MemLimit = uint64(l)
			}
		}
		if cg.blkio != "" {
			raw.rd, raw.wr = blkioV1(cg.blkio)
		}
		if cg.pids != "" {
			ct.PIDs, _ = readInt(cg.pids + "/pids.current")
		}
	}
	if ct.MemLimit >= memTotal && memTotal > 0 {
		ct.MemLimit = 0 // a limit above physical RAM is no limit
	}
	base := memTotal
	if ct.MemLimit > 0 {
		base = ct.MemLimit
	}
	if base > 0 {
		ct.MemPct = float64(ct.MemUsage) / float64(base) * 100
	}
	return raw
}

func subFloor(a, b uint64) uint64 {
	if b > a {
		return a
	}
	return a - b
}

func ioStatV2(path string) (rd, wr uint64) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		for _, kv := range fields[1:] {
			k, v, _ := strings.Cut(kv, "=")
			switch k {
			case "rbytes":
				rd += atou(v)
			case "wbytes":
				wr += atou(v)
			}
		}
	}
	return
}

func blkioV1(dir string) (rd, wr uint64) {
	path := dir + "/blkio.throttle.io_service_bytes_recursive"
	if !exists(path) {
		path = dir + "/blkio.throttle.io_service_bytes"
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) != 3 {
			continue
		}
		switch fs[1] {
		case "Read":
			rd += atou(fs[2])
		case "Write":
			wr += atou(fs[2])
		}
	}
	return
}

func netDevTotals(path string) (rx, tx uint64) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		fs := strings.Fields(rest)
		if len(fs) >= 9 {
			rx += atou(fs[0])
			tx += atou(fs[8])
		}
	}
	return
}

// containerOfPid returns the container name a process belongs to, or "".
func (c *Collector) containerOfPid(pid string) string {
	b, err := os.ReadFile("/proc/" + pid + "/cgroup")
	if err != nil {
		return ""
	}
	if id := findHexID(string(b)); id != "" {
		if n, ok := c.ctrNames[id]; ok {
			return n
		}
	}
	return ""
}
