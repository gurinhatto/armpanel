package sys

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ErrNoEngine is returned when a command needs the engine API but no
// docker/podman socket is reachable.
var ErrNoEngine = errors.New("needs the docker/podman API socket (run with sudo or join the docker group)")

// ContainerActions lists the lifecycle actions ContainerAction accepts.
var ContainerActions = []string{"start", "stop", "restart", "kill", "pause", "unpause", "remove"}

// EngineInfo reports the container engine in use, if any.
func (c *Collector) EngineInfo() (runtime, sock string, ok bool) {
	if e := c.eng.Load(); e != nil {
		return e.runtime, e.sock, true
	}
	return "", "", false
}

// ContainerAction runs a lifecycle action. With the engine API every action
// is available; without it, stop and kill fall back to signalling the
// container's init process.
func (c *Collector) ContainerAction(ct Container, action string) error {
	id := url.PathEscape(ct.ID)
	if e := c.eng.Load(); e != nil {
		method, path := http.MethodPost, ""
		switch action {
		case "start":
			path = "/containers/" + id + "/start"
		case "stop":
			path = "/containers/" + id + "/stop?t=10"
		case "restart":
			path = "/containers/" + id + "/restart?t=10"
		case "kill":
			path = "/containers/" + id + "/kill?signal=SIGKILL"
		case "pause":
			path = "/containers/" + id + "/pause"
		case "unpause":
			path = "/containers/" + id + "/unpause"
		case "remove":
			method, path = http.MethodDelete, "/containers/"+id+"?force=1"
		default:
			return fmt.Errorf("unknown action %q", action)
		}
		err := e.do(method, path, nil, 40*time.Second)
		if err == nil || !strings.Contains(err.Error(), "permission denied") {
			return err
		}
	}
	switch action {
	case "stop", "kill":
		if ct.PID <= 1 {
			return errors.New("container init PID unknown")
		}
		sig := syscall.SIGTERM
		if action == "kill" {
			sig = syscall.SIGKILL
		}
		return syscall.Kill(ct.PID, sig)
	}
	return fmt.Errorf("%s %w", action, ErrNoEngine)
}

// InspectRaw returns the engine's inspect JSON, indented.
func (c *Collector) InspectRaw(id string) (string, error) {
	e := c.eng.Load()
	if e == nil {
		return "", ErrNoEngine
	}
	var raw json.RawMessage
	if err := e.do(http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", &raw, 5*time.Second); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return string(raw), nil
	}
	return buf.String(), nil
}

// LogOptions controls ContainerLogs.
type LogOptions struct {
	Tail       int  // lines of history, 0 = all
	Follow     bool // keep streaming new lines
	Timestamps bool
}

// ContainerLogs streams a container's logs, calling emit once per line until
// the stream ends or ctx is cancelled. stderr lines have isErr set.
func (c *Collector) ContainerLogs(ctx context.Context, id string, o LogOptions, emit func(isErr bool, line string)) error {
	e := c.eng.Load()
	if e == nil {
		return ErrNoEngine
	}
	// A TTY container sends a raw stream; otherwise stdout/stderr are framed.
	var in struct{ Config struct{ Tty bool } }
	if err := e.do(http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", &in, 5*time.Second); err != nil {
		return err
	}
	tail := "all"
	if o.Tail > 0 {
		tail = strconv.Itoa(o.Tail)
	}
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {tail},
		"follow": {b01(o.Follow)}, "timestamps": {b01(o.Timestamps)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://engine/containers/"+url.PathEscape(id)+"/logs?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := e.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var m struct{ Message string }
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return errors.New(firstNonEmpty(m.Message, resp.Status))
	}
	if in.Config.Tty {
		return scanLines(resp.Body, func(l string) { emit(false, l) })
	}
	return demux(resp.Body, emit)
}

func b01(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func scanLines(r io.Reader, emit func(string)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		emit(strings.TrimRight(sc.Text(), "\r"))
	}
	if err := sc.Err(); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// demux splits Docker's multiplexed log stream: each frame is an 8-byte
// header [stream, 0, 0, 0, size(uint32 BE)] followed by size bytes.
func demux(r io.Reader, emit func(isErr bool, line string)) error {
	var hdr [8]byte
	pending := [3][]byte{}
	flush := func(s int, all bool) {
		for {
			i := bytes.IndexByte(pending[s], '\n')
			if i < 0 {
				break
			}
			emit(s == 2, strings.TrimRight(string(pending[s][:i]), "\r"))
			pending[s] = pending[s][i+1:]
		}
		if all && len(pending[s]) > 0 {
			emit(s == 2, string(pending[s]))
			pending[s] = nil
		}
	}
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			flush(1, true)
			flush(2, true)
			if err == io.EOF || err == io.ErrUnexpectedEOF || errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		s := int(hdr[0])
		if s > 2 {
			s = 1
		}
		size := binary.BigEndian.Uint32(hdr[4:])
		buf := make([]byte, size)
		if _, err := io.ReadFull(r, buf); err != nil {
			pending[s] = append(pending[s], buf...)
			flush(s, true)
			return nil
		}
		pending[s] = append(pending[s], buf...)
		flush(s, false)
	}
}

// shellScript picks bash when the image has it, sh otherwise.
const shellScript = "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"

// ExecCommand builds the command that opens a shell (command == "") or runs
// command inside the container, attached to the current terminal. It uses
// the docker/podman CLI, or nsenter for containers found without an engine.
func (c *Collector) ExecCommand(ct Container, command string) (*exec.Cmd, error) {
	script := shellScript
	if command != "" {
		script = command
	}
	rt := ct.Runtime
	if e := c.eng.Load(); e != nil {
		rt = e.runtime
	}
	if rt == "docker" || rt == "podman" {
		if bin, err := exec.LookPath(rt); err == nil {
			cmd := exec.Command(bin, "exec", "-it", ct.ID, "sh", "-c", script)
			cmd.Env = os.Environ()
			if e := c.eng.Load(); e != nil && rt == "docker" {
				cmd.Env = append(cmd.Env, "DOCKER_HOST=unix://"+e.sock)
			}
			return cmd, nil
		}
	}
	if ct.PID > 1 {
		if bin, err := exec.LookPath("nsenter"); err == nil {
			return exec.Command(bin, "-t", strconv.Itoa(ct.PID), "-a", "--", "sh", "-c", script), nil
		}
	}
	return nil, fmt.Errorf("exec needs the %s CLI on this host (or nsenter, as root)", firstNonEmpty(rt, "docker"))
}
