package sys

import "testing"

func TestParseLoad(t *testing.T) {
	cases := map[string]float64{
		"45@800000000Hz": 45, // Rockchip devfreq "load"
		"45":             45,
		"12 %":           12,
		"7%":             7,
		"150":            100, // clamped
	}
	for in, want := range cases {
		got, ok := parseLoad(in)
		if !ok || got != want {
			t.Errorf("parseLoad(%q) = %v,%v want %v", in, got, ok, want)
		}
	}
	if _, ok := parseLoad("n/a"); ok {
		t.Error("parseLoad accepted garbage")
	}
}

func TestClassify(t *testing.T) {
	cases := map[string]string{
		"1800000.gpu":               "GPU",
		"fb000000.gpu mali-bifrost": "GPU",
		"gpu img,img-bxm-4-64":      "GPU",
		"fdab0000.npu rknpu":        "NPU",
		"dmc rockchip,rk3588-dmc":   "DDR",
		"sunxi-ddrfreq":             "DDR",
		"1c0e000.video-codec cedar": "VPU",
		"something-unknown":         "OTHER",
	}
	for in, want := range cases {
		if got := classify(in); got != want {
			t.Errorf("classify(%q) = %s want %s", in, got, want)
		}
	}
}

func TestUsage(t *testing.T) {
	prev := cpuTimes{100, 0, 100, 800, 0, 0, 0, 0}
	cur := cpuTimes{150, 0, 150, 900, 0, 0, 0, 0} // 100 busy of 200
	busy, parts := usage(cur, prev)
	if busy != 50 || parts[0] != 25 || parts[3] != 50 {
		t.Errorf("usage = %v %v", busy, parts)
	}
}

func TestMisc(t *testing.T) {
	if milliC(48250) != 48.25 || milliC(48) != 48 {
		t.Error("milliC")
	}
	if !natLess("thermal_zone2", "thermal_zone10") {
		t.Error("natLess")
	}
	if unescapeMount(`/media/my\040disk`) != "/media/my disk" {
		t.Error("unescapeMount")
	}
	if rate(10, 20, 1) != 0 || rate(30, 10, 2) != 10 {
		t.Error("rate")
	}
}
