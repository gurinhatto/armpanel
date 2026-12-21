// armpanel is a K9s-style terminal dashboard for ARM single-board computers
// (Orange Pi 4 Pro on Armbian / Orange Pi OS, Debian based).
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"

	"armpanel/internal/sys"
	"armpanel/internal/ui"
)

var version = "0.1.0"

func main() {
	var cfg ui.Config
	var opts sys.Options
	flag.DurationVar(&cfg.Interval, "interval", 2*time.Second, "refresh interval (min 250ms)")
	flag.Float64Var(&cfg.CPUThreshold, "cpu-threshold", 80, "flag processes using more than this CPU % (of one core)")
	flag.Float64Var(&cfg.MemThreshold, "mem-threshold", 20, "flag processes using more than this % of RAM")
	flag.Float64Var(&cfg.TempWarn, "temp-warn", 70, "temperature warning level in °C")
	flag.Float64Var(&cfg.TempCrit, "temp-crit", 85, "temperature critical level in °C")
	flag.BoolVar(&cfg.ShowKernel, "kthreads", false, "show kernel threads in the process view")
	flag.StringVar(&opts.GPULoadPath, "gpu-load", "", "sysfs file with GPU busy % (if not auto-detected)")
	flag.StringVar(&opts.DockerSocket, "docker-socket", "", "container engine socket (default: $DOCKER_HOST, /var/run/docker.sock, podman sockets)")
	initial := flag.String("view", "pulse", "start view: pulse, processes, cpu, gpu, memory, disks, network, thermal, containers")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "armpanel %s — K9s-style resource dashboard for ARM boards\n\nUsage: armpanel [flags]\n\n", version)
		flag.PrintDefaults()
		fmt.Fprintln(os.Stderr, "\nRun with sudo to see IO of all processes and to kill/renice other users' processes.")
	}
	flag.Parse()

	if *showVersion {
		fmt.Println("armpanel", version)
		return
	}
	if runtime.GOOS != "linux" {
		fmt.Fprintln(os.Stderr, "armpanel reads /proc and /sys and only runs on Linux")
		os.Exit(1)
	}
	if cfg.Interval < 250*time.Millisecond {
		cfg.Interval = 250 * time.Millisecond
	}
	if cfg.CPUThreshold <= 0 {
		cfg.CPUThreshold = 80
	}
	if cfg.MemThreshold <= 0 {
		cfg.MemThreshold = 20
	}
	cfg.Version = version

	if err := ui.New(sys.NewCollector(opts), cfg).Run(*initial); err != nil {
		fmt.Fprintln(os.Stderr, "armpanel:", err)
		os.Exit(1)
	}
}
