// Package sysinfo reads hardware and operating system facts. It never invents
// values: whatever a platform cannot deliver stays nil and is explained in
// Missing. There is no background sampling; work happens only on request and
// results are shared between all open browser windows.
package sysinfo

import (
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"net"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Temp struct {
	Name    string  `json:"name"`
	Celsius float64 `json:"celsius"`
}

type Memory struct {
	Total    uint64            `json:"total"`
	Used     uint64            `json:"used"`
	Free     uint64            `json:"free"` // immediately or cheaply reusable
	Detail   map[string]uint64 `json:"detail,omitempty"`
	SwapSize uint64            `json:"swap_total"`
	SwapUsed uint64            `json:"swap_used"`
}

type FS struct {
	Mount  string `json:"mount"`
	Device string `json:"device"`
	Type   string `json:"type"`
	Total  uint64 `json:"total"`
	Used   uint64 `json:"used"`
	Avail  uint64 `json:"avail"`
	RO     bool   `json:"read_only"`
}

type Partition struct {
	Name  string `json:"name"`
	Type  string `json:"type,omitempty"`
	Label string `json:"label,omitempty"`
	Size  uint64 `json:"size"`
}

type Disk struct {
	Name       string      `json:"name"`
	Model      string      `json:"model,omitempty"`
	Size       uint64      `json:"size"`
	Partitions []Partition `json:"partitions"`
}

type Net struct {
	Name    string   `json:"name"`
	Up      bool     `json:"up"`
	Addrs   []string `json:"addrs"`
	MAC     string   `json:"mac,omitempty"`
	MTU     int      `json:"mtu"`
	LinkBPS uint64   `json:"link_bps,omitempty"`
	RxBytes uint64   `json:"rx_bytes"`
	TxBytes uint64   `json:"tx_bytes"`
	RxErrs  uint64   `json:"rx_errors"`
	TxErrs  uint64   `json:"tx_errors"`
	RxRate  *float64 `json:"rx_rate"` // bytes/s, nil until two samples exist
	TxRate  *float64 `json:"tx_rate"`
}

type Live struct {
	Time       time.Time         `json:"time"`
	CPUPercent *float64          `json:"cpu_percent"`
	Cores      []float64         `json:"cores,omitempty"`
	Load       []float64         `json:"load,omitempty"`
	Memory     *Memory           `json:"memory"`
	Temps      []Temp            `json:"temps,omitempty"`
	FS         []FS              `json:"filesystems,omitempty"`
	Net        []Net             `json:"net,omitempty"`
	Uptime     *int64            `json:"uptime_s"`
	Missing    map[string]string `json:"missing,omitempty"`
}

type Static struct {
	OS          string            `json:"os"`
	OSVersion   string            `json:"os_version"`
	Userland    string            `json:"userland,omitempty"`
	KernelOnDsk string            `json:"kernel_installed,omitempty"`
	Kernel      string            `json:"kernel"`
	Arch        string            `json:"arch"`
	Hostname    string            `json:"hostname"`
	CPUModel    string            `json:"cpu_model"`
	CPUs        int               `json:"cpus"`
	Boot        *time.Time        `json:"boot"`
	Packages    *int              `json:"packages"`
	Disks       []Disk            `json:"disks,omitempty"`
	RebootHint  bool              `json:"reboot_pending"`
	Reference   bool              `json:"reference_platform"` // not FreeBSD: development only
	Missing     map[string]string `json:"missing,omitempty"`
}

type Proc struct {
	PID     int     `json:"pid"`
	User    string  `json:"user"`
	CPU     float64 `json:"cpu"`
	RSS     uint64  `json:"rss"`
	Elapsed int64   `json:"elapsed_s"`
	State   string  `json:"state"`
	Name    string  `json:"name"`
}

// raw counters needed to derive rates
type counters struct {
	at    time.Time
	total []uint64 // per core, index 0 is the sum
	idle  []uint64
	net   map[string][2]uint64
}

type Collector struct {
	mu       sync.Mutex
	prev     counters
	live     *Live
	staticAt time.Time
	static   *Static
	procs    []Proc
	procsAt  time.Time
}

func New() *Collector { return &Collector{} }

const (
	liveTTL   = 2 * time.Second
	staticTTL = 10 * time.Minute
	stale     = 2 * time.Minute
)

func (c *Collector) Live() *Live {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.live != nil && time.Since(c.live.Time) < liveTTL {
		return c.live
	}
	if c.prev.at.IsZero() || time.Since(c.prev.at) > stale {
		// No usable baseline: take a short one instead of showing an average
		// over hours as if it were current.
		c.prev = readCounters()
		time.Sleep(250 * time.Millisecond)
	}
	now := readCounters()
	l := &Live{Time: time.Now(), Missing: map[string]string{}}
	platformLive(l)
	cpu, cores := usage(c.prev, now)
	if l.CPUPercent, l.Cores = cpu, cores; cpu == nil {
		l.Missing["cpu"] = "Der Kernel liefert keine CPU-Zeitwerte."
	}
	l.Net = interfaces(c.prev, now, l.Net)
	c.prev, c.live = now, l
	return l
}

func (c *Collector) Static() *Static {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.static == nil || time.Since(c.staticAt) > staticTTL {
		s := &Static{Missing: map[string]string{}}
		platformStatic(s)
		c.static, c.staticAt = s, time.Now()
	}
	return c.static
}

func (c *Collector) Procs(ctx context.Context) ([]Proc, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.procsAt) < liveTTL {
		return c.procs, nil
	}
	// FreeBSD's ps takes everything after "=" as header text, so every column
	// needs its own -o. Arguments are left out on purpose: they may hold secrets.
	out, err := run(ctx, "/bin/ps", "-ax", "-o", "pid=", "-o", "user=", "-o", "pcpu=", "-o", "rss=",
		"-o", "etimes=", "-o", "state=", "-o", "comm=")
	if err != nil {
		return nil, err
	}
	c.procs, c.procsAt = parsePS(out), time.Now()
	return c.procs, nil
}

func parsePS(out string) []Proc {
	ps := []Proc{}
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 7 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		cpu, _ := strconv.ParseFloat(strings.Replace(f[2], ",", ".", 1), 64)
		rss, _ := strconv.ParseUint(f[3], 10, 64)
		el, _ := strconv.ParseInt(f[4], 10, 64)
		ps = append(ps, Proc{PID: pid, User: f[1], CPU: cpu, RSS: rss * 1024, Elapsed: el,
			State: f[5], Name: strings.Join(f[6:], " ")})
	}
	return ps
}

func usage(a, b counters) (*float64, []float64) {
	if len(b.total) == 0 || len(a.total) != len(b.total) {
		return nil, nil
	}
	p := make([]float64, len(b.total))
	for i := range b.total {
		dt := float64(b.total[i]) - float64(a.total[i])
		di := float64(b.idle[i]) - float64(a.idle[i])
		if dt > 0 {
			p[i] = min(100, max(0, 100*(dt-di)/dt))
		}
	}
	return &p[0], p[1:]
}

func interfaces(a, b counters, stats []Net) []Net {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := []Net{}
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		n := Net{Name: i.Name}
		if k := slices.IndexFunc(stats, func(s Net) bool { return s.Name == i.Name }); k >= 0 {
			n = stats[k]
		}
		n.Up, n.MTU, n.MAC, n.Addrs = i.Flags&net.FlagUp != 0 && i.Flags&net.FlagRunning != 0, i.MTU, i.HardwareAddr.String(), []string{}
		if as, err := i.Addrs(); err == nil {
			for _, x := range as {
				n.Addrs = append(n.Addrs, x.String())
			}
		}
		x, okx := a.net[i.Name]
		y, oky := b.net[i.Name]
		n.RxBytes, n.TxBytes = y[0], y[1]
		if dt := b.at.Sub(a.at).Seconds(); okx && oky && dt > 0 && y[0] >= x[0] && y[1] >= x[1] {
			rx, tx := float64(y[0]-x[0])/dt, float64(y[1]-x[1])/dt
			n.RxRate, n.TxRate = &rx, &tx
		}
		out = append(out, n)
	}
	return out
}

var le = binary.LittleEndian

// parseIfList reads struct if_msghdr (sys/net/if.h, FreeBSD 11 and later). The
// syscall package of Go still uses the layout of FreeBSD 8 and misreads it.
func parseIfList(b []byte, names map[int]string) []Net {
	const rtmVersion, rtmIfinfo, data = 5, 0x0e, 16
	var out []Net
	for len(b) >= 4 {
		n := int(le.Uint16(b))
		if n < 4 || n > len(b) {
			break
		}
		m := b[:n]
		b = b[n:]
		if m[2] != rtmVersion || m[3] != rtmIfinfo || n < data+152 || le.Uint16(m[data+6:]) != 152 {
			continue
		}
		if name := names[int(le.Uint16(m[12:]))]; name != "" {
			d := m[data:]
			out = append(out, Net{Name: name, LinkBPS: le.Uint64(d[16:]), RxErrs: le.Uint64(d[32:]), TxErrs: le.Uint64(d[48:]),
				RxBytes: le.Uint64(d[64:]), TxBytes: le.Uint64(d[72:])})
		}
	}
	return out
}

var errOutput = errors.New("command output too large")

type capped struct {
	b   strings.Builder
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if c.b.Len()+len(p) > c.max {
		return 0, errOutput
	}
	return c.b.Write(p)
}

// run executes a fixed program without a shell, with a clean environment,
// a deadline and bounded output.
func run(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=/sbin:/bin:/usr/sbin:/usr/bin", "LC_ALL=C", "HOME=/"}
	cmd.WaitDelay = time.Second
	w := &capped{max: 4 << 20}
	cmd.Stdout = w
	err := cmd.Run()
	return w.b.String(), err
}

// geomMesh mirrors the parts of kern.geom.confxml that are used here.
type geomMesh struct {
	Class []struct {
		Name string `xml:"name"`
		Geom []struct {
			Name     string `xml:"name"`
			Provider []struct {
				Name      string `xml:"name"`
				MediaSize uint64 `xml:"mediasize"`
				Config    struct {
					Descr string `xml:"descr"`
					Type  string `xml:"type"`
					Label string `xml:"label"`
				} `xml:"config"`
			} `xml:"provider"`
		} `xml:"geom"`
	} `xml:"class"`
}

func parseGeom(b []byte) ([]Disk, error) {
	var m geomMesh
	if err := xml.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	disks := []Disk{}
	parts := map[string][]Partition{}
	for _, c := range m.Class {
		for _, g := range c.Geom {
			for _, p := range g.Provider {
				switch c.Name {
				case "DISK":
					if p.MediaSize == 0 { // empty drive
						continue
					}
					disks = append(disks, Disk{Name: p.Name, Model: p.Config.Descr, Size: p.MediaSize})
				case "PART":
					l := p.Config.Label
					if l == "(null)" {
						l = ""
					}
					parts[g.Name] = append(parts[g.Name], Partition{Name: p.Name, Type: p.Config.Type, Label: l, Size: p.MediaSize})
				}
			}
		}
	}
	for i := range disks {
		var collect func(string)
		collect = func(n string) { // MBR slices can hold nested BSD labels
			for _, p := range parts[n] {
				disks[i].Partitions = append(disks[i].Partitions, p)
				collect(p.Name)
			}
		}
		disks[i].Partitions = []Partition{}
		collect(disks[i].Name)
	}
	return disks, nil
}

type Upgrade struct {
	Package string `json:"package"`
	Note    string `json:"note,omitempty"`
}

type Outdated struct {
	Available bool       `json:"available"`
	Reason    string     `json:"reason,omitempty"`
	Catalog   *time.Time `json:"catalog_time,omitempty"`
	Packages  []Upgrade  `json:"packages"`
}

// parsePkgVersion reads lines like "curl-8.1  <  needs updating (remote has 8.2)".
func parsePkgVersion(out string) []Upgrade {
	u := []Upgrade{}
	for line := range strings.Lines(out) {
		name, rest, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || name == "" {
			continue
		}
		note := ""
		if _, r, ok := strings.Cut(rest, "remote has "); ok {
			note = strings.TrimSuffix(strings.TrimSpace(r), ")")
		}
		u = append(u, Upgrade{name, note})
	}
	return u
}
