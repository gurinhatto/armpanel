package sys

import (
	"bufio"
	"net"
	"os"
	"sort"
	"strings"
)

// NetIf is a network interface with throughput.
type NetIf struct {
	Name    string
	Kind    string // ethernet, wifi, loopback, virtual
	Up      bool
	Speed   int64 // Mb/s, 0 unknown
	RxBps   float64
	TxBps   float64
	RxTotal uint64
	TxTotal uint64
	RxErr   uint64
	TxErr   uint64
	Addrs   []string
}

type netRaw struct{ rx, tx uint64 }

func (c *Collector) readNet(secs float64) []NetIf {
	cur := map[string]netRaw{}
	var out []NetIf
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, rest, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		fs := strings.Fields(rest)
		if len(fs) < 11 {
			continue
		}
		n := NetIf{Name: name, RxTotal: atou(fs[0]), RxErr: atou(fs[2]), TxTotal: atou(fs[8]), TxErr: atou(fs[10])}
		cur[name] = netRaw{n.RxTotal, n.TxTotal}
		if p, ok := c.prevNet[name]; ok {
			n.RxBps = rate(n.RxTotal, p.rx, secs)
			n.TxBps = rate(n.TxTotal, p.tx, secs)
		}
		base := "/sys/class/net/" + name
		st := readString(base + "/operstate")
		n.Up = st == "up" || st == "unknown" && name == "lo"
		switch {
		case name == "lo":
			n.Kind = "loopback"
		case exists(base + "/wireless"), exists(base + "/phy80211"):
			n.Kind = "wifi"
		case !exists(base + "/device"):
			n.Kind = "virtual"
		default:
			n.Kind = "ethernet"
		}
		if sp, ok := readInt(base + "/speed"); ok && sp > 0 {
			n.Speed = sp
		}
		if ifc, err := net.InterfaceByName(name); err == nil {
			addrs, _ := ifc.Addrs()
			for _, a := range addrs {
				n.Addrs = append(n.Addrs, a.String())
			}
		}
		out = append(out, n)
	}
	c.prevNet = cur
	rank := func(n NetIf) int {
		switch {
		case n.Kind == "loopback":
			return 3
		case n.Kind == "virtual":
			return 2
		case !n.Up:
			return 1
		}
		return 0
	}
	sort.SliceStable(out, func(i, j int) bool {
		if rank(out[i]) != rank(out[j]) {
			return rank(out[i]) < rank(out[j])
		}
		return out[i].Name < out[j].Name
	})
	return out
}
