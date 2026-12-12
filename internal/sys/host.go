package sys

import (
	"bufio"
	"os"
	"runtime"
	"strings"
	"time"
)

// HostInfo describes the board and its OS.
type HostInfo struct {
	Hostname string
	Kernel   string
	Model    string // board model from the device tree, e.g. "OrangePi 4 Pro"
	SoC      string // SoC compatible string, e.g. "allwinner,sun60i-a733"
	OS       string
	Arch     string
	Uptime   time.Duration
	BootTime time.Time
	Load1    float64
	Load5    float64
	Load15   float64
	Running  int
	Blocked  int
	Tasks    int
}

func staticHost() HostInfo {
	h := HostInfo{Arch: runtime.GOARCH}
	h.Hostname, _ = os.Hostname()
	h.Kernel = readString("/proc/sys/kernel/osrelease")
	for _, p := range []string{
		"/proc/device-tree/model",
		"/sys/firmware/devicetree/base/model",
		"/sys/class/dmi/id/product_name",
	} {
		if s := readString(p); s != "" {
			h.Model = s
			break
		}
	}
	if h.Model == "" {
		h.Model = "unknown board"
	}
	if b, err := os.ReadFile("/proc/device-tree/compatible"); err == nil {
		parts := strings.Split(strings.Trim(string(b), "\x00"), "\x00")
		if len(parts) > 0 {
			h.SoC = parts[len(parts)-1]
		}
	}
	if h.SoC == "" {
		h.SoC = cpuinfoValue("Hardware")
	}
	if h.SoC == "" {
		h.SoC = cpuinfoValue("model name")
	}
	h.OS = osName()
	return h
}

func osName() string {
	osr := parseKV("/etc/os-release")
	name := osr["PRETTY_NAME"]
	if name == "" {
		name = "Linux"
	}
	codename := osr["VERSION_CODENAME"]
	for _, rel := range []struct{ file, label string }{
		{"/etc/armbian-release", "Armbian"},
		{"/etc/orangepi-release", "Orange Pi OS"},
	} {
		kv := parseKV(rel.file)
		if v := kv["VERSION"]; v != "" {
			name = rel.label + " " + v
			if codename != "" {
				name += " (" + codename + ")"
			}
			break
		}
	}
	return name
}

func cpuinfoValue(key string) string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (h *HostInfo) readDynamic() {
	if f := strings.Fields(readString("/proc/uptime")); len(f) > 0 {
		h.Uptime = time.Duration(atof(f[0]) * float64(time.Second))
	}
	if f := strings.Fields(readString("/proc/loadavg")); len(f) >= 4 {
		h.Load1, h.Load5, h.Load15 = atof(f[0]), atof(f[1]), atof(f[2])
		if _, tot, ok := strings.Cut(f[3], "/"); ok {
			h.Tasks = atoi(tot)
		}
	}
}
