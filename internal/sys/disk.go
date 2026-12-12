package sys

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// Mount is a mounted filesystem.
type Mount struct {
	Device     string
	Mountpoint string
	FSType     string
	Total      uint64
	Used       uint64
	Avail      uint64
	UsedPct    float64
}

// BlockDev is a whole block device with IO rates.
type BlockDev struct {
	Name      string
	Kind      string // eMMC, SD, NVMe, USB/SATA, zram...
	Model     string
	Size      uint64
	ReadBps   float64
	WriteBps  float64
	ReadIOPS  float64
	WriteIOPS float64
	Util      float64 // percent of time the device was busy
}

type diskRaw struct {
	rIO, wIO, rSec, wSec, ioMs uint64
}

var realFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true,
	"f2fs": true, "vfat": true, "exfat": true, "ntfs": true, "ntfs3": true,
	"fuseblk": true, "overlay": true, "zfs": true,
}

func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func readMounts() []Mount {
	var out []Mount
	f, err := os.Open("/proc/self/mounts")
	if err != nil {
		return out
	}
	defer f.Close()
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 3 {
			continue
		}
		dev, mp, typ := fs[0], unescapeMount(fs[1]), fs[2]
		if !realFS[typ] || strings.HasPrefix(dev, "/dev/loop") || seen[dev] {
			continue
		}
		var st syscall.Statfs_t
		if syscall.Statfs(mp, &st) != nil || st.Blocks == 0 {
			continue
		}
		seen[dev] = true
		bs := uint64(st.Bsize)
		m := Mount{Device: dev, Mountpoint: mp, FSType: typ,
			Total: st.Blocks * bs, Avail: st.Bavail * bs, Used: (st.Blocks - st.Bfree) * bs}
		if m.Used+m.Avail > 0 {
			m.UsedPct = float64(m.Used) / float64(m.Used+m.Avail) * 100
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mountpoint < out[j].Mountpoint })
	return out
}

func readDiskstats() map[string]diskRaw {
	out := map[string]diskRaw{}
	f, err := os.Open("/proc/diskstats")
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 13 {
			continue
		}
		name := fs[2]
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") {
			continue
		}
		if !exists("/sys/block/" + name) { // partitions are not under /sys/block
			continue
		}
		out[name] = diskRaw{rIO: atou(fs[3]), rSec: atou(fs[5]), wIO: atou(fs[7]), wSec: atou(fs[9]), ioMs: atou(fs[12])}
	}
	return out
}

func blockKind(name string) string {
	base := "/sys/block/" + name
	switch {
	case strings.HasPrefix(name, "mmcblk"):
		switch readString(base + "/device/type") {
		case "SD":
			return "SD card"
		case "MMC":
			return "eMMC"
		}
		return "MMC"
	case strings.HasPrefix(name, "nvme"):
		return "NVMe"
	case strings.HasPrefix(name, "zram"):
		return "zram"
	case strings.HasPrefix(name, "mtd"):
		return "SPI flash"
	case strings.HasPrefix(name, "sd"):
		if t := linkBase(base); strings.Contains(t, "usb") {
			return "USB"
		}
		if r, _ := readInt(base + "/queue/rotational"); r == 1 {
			return "HDD"
		}
		return "SSD"
	}
	return "block"
}

func (c *Collector) readBlocks(secs float64) []BlockDev {
	cur := readDiskstats()
	var out []BlockDev
	for name, d := range cur {
		b := BlockDev{Name: name, Kind: blockKind(name)}
		path, _ := filepath.EvalSymlinks("/sys/block/" + name)
		if strings.Contains(path, "/usb") && b.Kind != "zram" {
			b.Kind = "USB"
		}
		b.Model = strings.TrimSpace(readString("/sys/block/" + name + "/device/model"))
		if b.Model == "" {
			b.Model = readString("/sys/block/" + name + "/device/name")
		}
		sz, _ := readInt("/sys/block/" + name + "/size")
		b.Size = uint64(sz) * 512
		if b.Size == 0 {
			continue
		}
		if p, ok := c.prevDisk[name]; ok {
			b.ReadBps = rate(d.rSec, p.rSec, secs) * 512
			b.WriteBps = rate(d.wSec, p.wSec, secs) * 512
			b.ReadIOPS = rate(d.rIO, p.rIO, secs)
			b.WriteIOPS = rate(d.wIO, p.wIO, secs)
			b.Util = clamp(rate(d.ioMs, p.ioMs, secs)/10, 0, 100) // ms per s -> %
		}
		out = append(out, b)
	}
	c.prevDisk = cur
	sort.Slice(out, func(i, j int) bool { return natLess(out[i].Name, out[j].Name) })
	return out
}
