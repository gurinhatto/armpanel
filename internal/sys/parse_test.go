package sys

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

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

func TestFindHexID(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := map[string]string{
		"0::/system.slice/docker-" + id + ".scope": id,
		"12:memory:/docker/" + id:                  id,
		"0::/kubepods/besteffort/pod1/" + id:       id,
		"0::/user.slice/user-1000.slice":           "",
		"0::/docker/" + id + "f":                   "", // 65 chars is not an ID
	}
	for in, want := range cases {
		if got := findHexID(in); got != want {
			t.Errorf("findHexID(%q) = %q want %q", in, got, want)
		}
	}
}

func TestStrList(t *testing.T) {
	var in apiInspect
	for _, js := range []string{
		`{"Config":{"Cmd":["nginx","-g","daemon off;"],"Entrypoint":null}}`,
		`{"Config":{"Cmd":"nginx -g","Entrypoint":["/docker-entrypoint.sh"]}}`,
	} {
		if err := json.Unmarshal([]byte(js), &in); err != nil {
			t.Fatalf("decode %s: %v", js, err)
		}
		if len(in.Config.Cmd) == 0 {
			t.Errorf("Cmd empty for %s", js)
		}
	}
}

func TestDemux(t *testing.T) {
	frame := func(stream byte, s string) []byte {
		h := []byte{stream, 0, 0, 0, 0, 0, 0, byte(len(s))}
		return append(h, s...)
	}
	var in []byte
	in = append(in, frame(1, "hello\nwor")...)
	in = append(in, frame(2, "oops\n")...)
	in = append(in, frame(1, "ld\nlast")...)
	var got []string
	err := demux(bytes.NewReader(in), func(isErr bool, line string) {
		if isErr {
			line = "E:" + line
		}
		got = append(got, line)
	})
	want := []string{"hello", "E:oops", "world", "last"}
	if err != nil || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("demux = %q, %v; want %q", got, err, want)
	}
}
