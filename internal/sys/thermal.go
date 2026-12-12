package sys

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// ThermalZone is a temperature sensor. Temperatures are in °C, 0 = unknown.
type ThermalZone struct {
	Name    string
	Type    string
	Temp    float64
	Passive float64
	Hot     float64
	Crit    float64
}

// Cooling is a thermal cooling device (fan, cpufreq throttling...).
type Cooling struct {
	Name string
	Type string
	Cur  int64
	Max  int64
}

// Fan is an hwmon fan tachometer.
type Fan struct {
	Name string
	RPM  int64
}

// Thermal groups every temperature-related reading.
type Thermal struct {
	Zones   []ThermalZone
	Cooling []Cooling
	Fans    []Fan
	Max     float64
	MaxName string
}

func milliC(v int64) float64 {
	if v > 1000 || v < -1000 {
		return float64(v) / 1000
	}
	return float64(v)
}

func readThermal() Thermal {
	var t Thermal
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
	for _, z := range zones {
		raw, ok := readInt(z + "/temp")
		if !ok {
			continue
		}
		tz := ThermalZone{Name: filepath.Base(z), Type: readString(z + "/type"), Temp: milliC(raw)}
		trips, _ := filepath.Glob(z + "/trip_point_*_type")
		for _, tp := range trips {
			v, ok := readInt(strings.TrimSuffix(tp, "_type") + "_temp")
			if !ok {
				continue
			}
			c := milliC(v)
			switch readString(tp) {
			case "critical":
				if tz.Crit == 0 || c < tz.Crit {
					tz.Crit = c
				}
			case "hot":
				if tz.Hot == 0 || c < tz.Hot {
					tz.Hot = c
				}
			case "passive":
				if tz.Passive == 0 || c < tz.Passive {
					tz.Passive = c
				}
			}
		}
		t.Zones = append(t.Zones, tz)
	}

	// hwmon: fans everywhere, temperatures only when no thermal zones exist.
	hw, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, h := range hw {
		name := readString(h + "/name")
		fans, _ := filepath.Glob(h + "/fan*_input")
		for _, f := range fans {
			if rpm, ok := readInt(f); ok {
				label := readString(strings.TrimSuffix(f, "_input") + "_label")
				if label == "" {
					label = strings.TrimSuffix(filepath.Base(f), "_input")
				}
				t.Fans = append(t.Fans, Fan{Name: name + "/" + label, RPM: rpm})
			}
		}
		if len(zones) > 0 {
			continue
		}
		temps, _ := filepath.Glob(h + "/temp*_input")
		for _, f := range temps {
			raw, ok := readInt(f)
			if !ok {
				continue
			}
			pfx := strings.TrimSuffix(f, "_input")
			label := readString(pfx + "_label")
			if label == "" {
				label = filepath.Base(pfx)
			}
			tz := ThermalZone{Name: filepath.Base(h), Type: name + "/" + label, Temp: milliC(raw)}
			if c, ok := readInt(pfx + "_crit"); ok {
				tz.Crit = milliC(c)
			}
			t.Zones = append(t.Zones, tz)
		}
	}

	cds, _ := filepath.Glob("/sys/class/thermal/cooling_device*")
	sort.Slice(cds, func(i, j int) bool { return natLess(cds[i], cds[j]) })
	for _, cd := range cds {
		c := Cooling{Name: filepath.Base(cd), Type: readString(cd + "/type")}
		c.Cur, _ = readInt(cd + "/cur_state")
		c.Max, _ = readInt(cd + "/max_state")
		t.Cooling = append(t.Cooling, c)
	}

	sort.SliceStable(t.Zones, func(i, j int) bool { return natLess(t.Zones[i].Name, t.Zones[j].Name) })
	for _, z := range t.Zones {
		if z.Temp > t.Max {
			t.Max, t.MaxName = z.Temp, z.Type
		}
	}
	return t
}

// natLess orders "zone2" before "zone10".
func natLess(a, b string) bool {
	ta, na := splitNum(a)
	tb, nb := splitNum(b)
	if ta != tb {
		return ta < tb
	}
	return na < nb
}

func splitNum(s string) (string, int) {
	i := len(s)
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	n := 0
	fmt.Sscanf(s[i:], "%d", &n)
	return s[:i], n
}
