package sys

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Accel is a frequency-scaled device: GPU, NPU, VPU, DDR controller...
// Discovered through /sys/class/devfreq plus vendor fallbacks.
type Accel struct {
	Name      string // sysfs name, e.g. "1800000.gpu"
	Kind      string // GPU, NPU, VPU, DDR, OTHER
	Model     string // e.g. "Mali-G610" or driver name, when known
	Cur       int64  // Hz
	Min       int64  // Hz
	Max       int64  // Hz
	HWMax     int64  // Hz, top of available_frequencies
	Available []int64
	Governor  string
	Load      float64 // busy percent, -1 when the driver does not expose it
	LoadSrc   string
}

// FreqPct is current frequency relative to the highest available frequency.
func (a Accel) FreqPct() float64 {
	top := a.HWMax
	if top == 0 {
		top = a.Max
	}
	if top <= 0 {
		return 0
	}
	return clamp(float64(a.Cur)/float64(top)*100, 0, 100)
}

var kindOrder = map[string]int{"GPU": 0, "NPU": 1, "VPU": 2, "DDR": 3, "OTHER": 4}

func classify(s string) string {
	s = strings.ToLower(s)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(s, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("gpu", "mali", "pvr", "powervr", "img,", "panfrost", "panthor", "lima", "bxm"):
		return "GPU"
	case has("npu", "rknn", "vip", "nna"):
		return "NPU"
	case has("vpu", "venc", "vdec", "rga", "cedar"):
		return "VPU"
	case has("dmc", "ddr", "dram", "memory", "mbus"):
		return "DDR"
	}
	return "OTHER"
}

// parseLoad accepts "45", "45%", "45@800000000Hz", "45 %".
func parseLoad(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "@% \t"); i > 0 {
		s = s[:i]
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return clamp(v, 0, 100), true
}

var loadCandidates = []string{
	"load",                    // Rockchip / vendor devfreq: "45@800000000Hz"
	"device/utilization",      // Mali kbase vendor kernels
	"device/utilisation",      //
	"device/gpu_utilization",  //
	"device/gpu_busy",         //
	"device/load",             //
	"device/dvfs/utilization", // some Allwinner BSP kernels
	"device/gpufreq/utilization",
}

func findLoad(dir string) (float64, string) {
	for _, c := range loadCandidates {
		p := filepath.Join(dir, c)
		if v, ok := parseLoad(readString(p)); ok {
			return v, p
		}
	}
	return -1, ""
}

func readAccel(loadOverride string) []Accel {
	var out []Accel
	ents, _ := os.ReadDir("/sys/class/devfreq")
	for _, e := range ents {
		dir := filepath.Join("/sys/class/devfreq", e.Name())
		node := readString(dir + "/device/of_node/name")
		compat := strings.ReplaceAll(readString(dir+"/device/of_node/compatible"), "\x00", " ")
		drv := linkBase(dir + "/device/driver")
		a := Accel{Name: e.Name(), Load: -1}
		a.Kind = classify(e.Name() + " " + node + " " + compat + " " + drv)
		a.Model = firstNonEmpty(firstWords(readString(dir+"/device/gpuinfo"), 2), drv)
		a.Cur, _ = readInt(dir + "/cur_freq")
		a.Min, _ = readInt(dir + "/min_freq")
		a.Max, _ = readInt(dir + "/max_freq")
		a.Governor = readString(dir + "/governor")
		for _, f := range strings.Fields(readString(dir + "/available_frequencies")) {
			v, err := strconv.ParseInt(f, 10, 64)
			if err == nil {
				a.Available = append(a.Available, v)
				if v > a.HWMax {
					a.HWMax = v
				}
			}
		}
		a.Load, a.LoadSrc = findLoad(dir)
		out = append(out, a)
	}

	hasGPU := false
	for _, a := range out {
		if a.Kind == "GPU" {
			hasGPU = true
		}
	}
	// Android-style vendor interface used by several BSP kernels.
	if !hasGPU && exists("/sys/kernel/gpu") {
		a := Accel{Name: "kernel/gpu", Kind: "GPU", Load: -1}
		a.Model = readString("/sys/kernel/gpu/gpu_model")
		if mhz, ok := readInt("/sys/kernel/gpu/gpu_clock"); ok {
			a.Cur = mhz * 1_000_000
		}
		if mhz, ok := readInt("/sys/kernel/gpu/gpu_max_clock"); ok {
			a.Max = mhz * 1_000_000
		}
		a.Governor = readString("/sys/kernel/gpu/gpu_governor")
		if v, ok := parseLoad(readString("/sys/kernel/gpu/gpu_busy")); ok {
			a.Load, a.LoadSrc = v, "/sys/kernel/gpu/gpu_busy"
		}
		out = append(out, a)
		hasGPU = true
	}

	if loadOverride != "" {
		v, ok := parseLoad(readString(loadOverride))
		if !ok {
			v = -1
		}
		idx := -1
		for i := range out {
			if out[i].Kind == "GPU" {
				idx = i
				break
			}
		}
		if idx < 0 {
			out = append(out, Accel{Name: "gpu", Kind: "GPU"})
			idx = len(out) - 1
		}
		out[idx].Load, out[idx].LoadSrc = v, loadOverride
	}

	sort.SliceStable(out, func(i, j int) bool {
		if kindOrder[out[i].Kind] != kindOrder[out[j].Kind] {
			return kindOrder[out[i].Kind] < kindOrder[out[j].Kind]
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func firstWords(s string, n int) string {
	f := strings.Fields(s)
	if len(f) > n {
		f = f[:n]
	}
	return strings.Join(f, " ")
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}
