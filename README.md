# armpanel

A K9s-style terminal dashboard for ARM single-board computers, built for the
**Orange Pi 4 Pro** running Armbian or Orange Pi OS (both based on Debian). It shows CPU, GPU/NPU,
temperature, RAM, disks, network and processes in one place. You can also
kill or renice processes that use more than you expect.

It ships as a single static Go binary with no dependencies on the board. It
reads `/proc` and `/sys` directly.

```
 Board:   OrangePi 4 Pro                <0> Pulse        <:> Command        _   ___ __  __   ___               _
 SoC:     allwinner,sun60i-a733 (arm64) <1> Processes    <?> Help          /_\ | _ \  \/  | | _ \__ _ _ _  ___| |
 OS:      Armbian 25.x (bookworm)       <2> CPU          <space> Pause    / _ \|   / |\/| | |  _/ _' | ' \/ -_) |
 ...
 0 Pulse   1 Processes   2 CPU   3 GPU   4 Memory   5 Disks   6 Network   7 Thermal
╔══════════════ CPU 23% ══════════════╗┌──── Thermal 48.2°C ────┐
║ Total  ███████▍━━━━━━━━━━━━━  23.4% ║│ cpu   ████▉━━━━━ 48.2°C │
║ cpu0 A55 ██▌━━━━━━━━  12% 1.42GHz   ║│ gpu   ████▎━━━━━ 44.0°C │
║ cpu6 A76 ████████━━━  71% 2.00GHz   ║│ ...                     │
```

## Views

| Key | View | What it shows |
|-----|------|---------------|
| `0` | **Pulse** | One pane with everything: CPU and per-core gauges, memory, GPU/NPU, thermal, disks, network, and the top processes. Processes over the thresholds are listed first. |
| `1` | **Processes** | A sortable and filterable table with CPU%, MEM%, RSS, per-process disk IO, the core each process last ran on, age and command. You can kill, renice and describe from here. |
| `2` | **CPU** | History chart, a usage breakdown (user, sys, iowait, irq…), and per-core usage with frequency and governor. Cores are grouped into big.LITTLE clusters, such as Cortex-A76 and A55. |
| `3` | **GPU** | Every devfreq device (GPU, NPU, VPU, DDR) with load, frequency against its maximum, governor, frequency steps and history. |
| `4` | **Memory** | Used, cache, buffers, shmem and available memory, swap, zram compression ratio, all of `/proc/meminfo`, and the top memory users. |
| `5` | **Disks** | Filesystem usage, and IO per block device (eMMC, SD card, NVMe, USB) with throughput, IOPS and how busy each device is. |
| `6` | **Network** | Interfaces with rx/tx rates, totals and addresses, plus a throughput chart. |
| `7` | **Thermal** | Every thermal zone with its trip points (passive, hot, critical), cooling devices, fans, and a history chart with lines at your warn and critical levels. |
| `8` | **Containers** | Appears while any container exists. Shows running containers by default; press `a` to include stopped ones. Lists Docker, Podman or containerd containers with CPU% and CPU limit, memory and memory limit, PIDs, network rx/tx, disk read/write and ports. Below the table are CPU, memory, network and disk charts for the selected container. |

## Keys

| Key | Action |
|-----|--------|
| `0`–`8`, `Tab`, `Shift-Tab` | switch view (you can also click a tab) |
| `:` | command prompt, for example `:proc`, `:cpu`, `:gpu`, `:mem`, `:disk`, `:net`, `:temp`, `:q` |
| `space` | pause or resume refreshing |
| `ctrl-r` | refresh now |
| `?` | help |
| `q`, `ctrl-c` | quit |
| **Processes** | |
| `ctrl-k` | kill the selected process (choose SIGTERM or SIGKILL) |
| `enter`, `d` | describe the process: exe, cwd, status, open FDs, cgroup, IO |
| `+` / `-` | renice: lower or raise its priority |
| `/` | filter by name, command, user or PID (`Esc` clears it) |
| `o` | show only the processes over the thresholds |
| `t` | show or hide kernel threads |
| `C M P N U T A I` (Shift + letter) | sort by CPU, MEM, PID, NAME, USER, THREADS, AGE or IO; press again to reverse |
| **Containers** | |
| `l` | logs: live stream with stderr in orange (`f` follow, `w` wrap, `t` timestamps, `0` full history, `c` clear, `esc` close) |
| `s` | shell inside the container (bash if the image has it, else sh); `exit` to return to armpanel |
| `e` | exec a one-off command inside the container and show its output |
| `u` / `x` / `r` | start / stop / restart (stop and restart ask first) |
| `z` | pause or resume |
| `ctrl-k` | kill (SIGKILL, asks first) |
| `ctrl-d` | remove (forced if running, asks first; named volumes are kept) |
| `i` | inspect: the engine's raw JSON |
| `enter`, `d` | describe: command, limits, IPs, ports, mounts, cgroup, and the processes inside it |
| `p` | open the container's processes in the Processes tab, filtered to that container |
| `a` | show stopped containers too |
| `C M N T I` (Shift + letter) | sort by CPU, MEM, NAME, NET traffic or DISK IO |

## "More resources than expected"

A process is flagged in **red** when it is at or over either threshold, and in
**orange** when it reaches 60% of a threshold:

* `--cpu-threshold 80`: CPU % of **one core**, as `top` measures it. A
  process using two full cores shows 200%.
* `--mem-threshold 20`: resident memory as a percentage of total RAM.

Processes that are over a threshold always appear, even when they are kernel
threads that are normally hidden. In Pulse, the title of the top-processes
panel counts them. armpanel never kills anything on its own; you always confirm
first. It refuses to signal PID 1, kernel threads and itself.

## Containers

When containers exist, armpanel adds an `8 Containers` tab. Stopped containers
keep the tab so you can start them again. While any are running, Pulse also
gets a Containers panel and Processes gets a CONTAINER column.

* **Discovery and actions** go through the Docker Engine API on its unix
  socket. Podman's Docker-compatible socket works too. Stop waits up to
  10 s and then kills, just like `docker stop`.
* **Logs** stream from the engine API inside armpanel. **Shell and exec**
  pause the dashboard and hand your terminal to `docker exec -it` (or
  `podman`), so the `docker` or `podman` CLI must be installed on the board.
  For containers found without an engine, armpanel uses `nsenter` as root.
* **Usage numbers** come straight from each container's cgroup (v1 or v2) and
  its network namespace (`/proc/<pid>/net/dev`). This is fast and works the
  same for every runtime. Memory leaves out reclaimable page cache, as
  `docker stats` does. CPU is a percentage of one core. Containers on the host
  network show `host` instead of rates.
* **Without access to the socket** (not root and not in the `docker` group),
  armpanel finds containers by scanning the cgroup tree. That includes
  containerd and k3s. Containers then show by short ID, and stop or kill
  sends SIGTERM or SIGKILL to the container's init process. Logs, start,
  restart, pause, remove and inspect need the API.
* **A container is flagged** when it reaches 90% of its own CPU or memory
  limit, because that is when it gets throttled or OOM-killed. A container
  with no limit is flagged at the same thresholds as a process.

## Install

Copy the binary to the board and run it:

```bash
scp bin/armpanel-linux-arm64 orangepi@<board-ip>:/tmp/armpanel
ssh orangepi@<board-ip>
sudo install -m 0755 /tmp/armpanel /usr/local/bin/armpanel
armpanel            # or: sudo armpanel
```

Run it with `sudo` to see disk IO for every process and to kill or renice
processes owned by other users. Without root, those cells show `n/a` and the
action reports "operation not permitted".

### Build

You need Go 1.24 or newer. The build uses no cgo, so cross-compiling just works:

```bash
make arm64          # bin/armpanel-linux-arm64  (Orange Pi 4 Pro)
make armhf          # 32-bit ARM boards
make build          # native, e.g. directly on the board
go test ./...
```

Without Go installed, build in Docker:

```bash
docker run --rm -v "$PWD:/src" -w /src golang:1.25 make arm64
```

## Flags

```
--interval 2s          refresh interval (min 250ms)
--cpu-threshold 80     flag processes above this CPU % (of one core)
--mem-threshold 20     flag processes above this % of RAM
--temp-warn 70         °C warning level
--temp-crit 85         °C critical level
--gpu-load <path>      sysfs file with GPU busy %, when it isn't auto-detected
--docker-socket <path>  container engine socket (default: $DOCKER_HOST, /var/run/docker.sock, podman sockets)
--kthreads             show kernel threads by default
--view pulse           start view (pulse, processes, cpu, gpu, memory, disks, network, thermal, containers)
--version
```

## GPU utilization on the Orange Pi 4 Pro

The Linux kernel has no standard way to report GPU load. armpanel finds GPUs,
NPUs and video units through `/sys/class/devfreq` and looks for a load file
in the places vendor kernels use:

* `/sys/class/devfreq/<dev>/load` (the Rockchip format, `45@800000000Hz`)
* `<dev>/device/utilization`, `utilisation`, `gpu_utilization`, `gpu_busy`, `dvfs/utilization`
* `/sys/kernel/gpu/gpu_busy` (an Android-style interface found in some BSP kernels)

If the driver exposes only a frequency, the GPU tab says so, and the gauges
and charts show **current frequency as a percentage of the maximum**. On boards
that use devfreq, that tracks load well.

If your board image keeps the busy figure somewhere else, find it and pass it
in:

```bash
grep -rl . /sys/devices/platform/*gpu* 2>/dev/null | grep -i -e util -e load -e busy
armpanel --gpu-load /sys/devices/platform/<gpu-node>/<file>
```

## Layout

```
main.go               flags, entry point
internal/sys/         collectors: host, cpu, mem (+zram), devfreq (GPU/NPU),
                      thermal (+cooling, fans), disk, net, proc; signal/renice
internal/ui/          tview app: header, tabs, prompt, pulse + resource views,
                      process table, dialogs, charts/gauges/sparklines
```
