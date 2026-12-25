package sysinfo

// Linux support exists as a development and test reference. It is flagged as
// such in the interface and is not a supported production platform yet.

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func readFile(p string) string { b, _ := os.ReadFile(p); return string(b) }

func num(s string) uint64 { n, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64); return n }

func readCounters() counters {
	c := counters{at: time.Now(), net: map[string][2]uint64{}}
	for line := range strings.Lines(readFile("/proc/stat")) {
		f := strings.Fields(line)
		if len(f) < 6 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		var t uint64
		for _, v := range f[1:min(len(f), 9)] {
			t += num(v)
		}
		c.total, c.idle = append(c.total, t), append(c.idle, num(f[4])+num(f[5]))
	}
	for line := range strings.Lines(readFile("/proc/net/dev")) {
		n, rest, ok := strings.Cut(line, ":")
		if f := strings.Fields(rest); ok && len(f) >= 16 {
			c.net[strings.TrimSpace(n)] = [2]uint64{num(f[0]), num(f[8])}
		}
	}
	return c
}

func platformLive(l *Live) {
	if f := strings.Fields(readFile("/proc/loadavg")); len(f) >= 3 {
		for _, v := range f[:3] {
			x, _ := strconv.ParseFloat(v, 64)
			l.Load = append(l.Load, x)
		}
	}
	mi := map[string]uint64{}
	for line := range strings.Lines(readFile("/proc/meminfo")) {
		if f := strings.Fields(line); len(f) >= 2 {
			mi[strings.TrimSuffix(f[0], ":")] = num(f[1]) * 1024
		}
	}
	if t := mi["MemTotal"]; t > 0 {
		l.Memory = &Memory{Total: t, Free: mi["MemAvailable"], Used: t - mi["MemAvailable"],
			SwapSize: mi["SwapTotal"], SwapUsed: mi["SwapTotal"] - mi["SwapFree"]}
	}
	zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*/temp")
	for _, z := range zones {
		if v := num(readFile(z)); v > 0 {
			l.Temps = append(l.Temps, Temp{strings.TrimSpace(readFile(filepath.Join(filepath.Dir(z), "type"))), float64(v) / 1000})
		}
	}
	if len(l.Temps) == 0 {
		l.Missing["temps"] = "Kein Sensor verfügbar."
	}
	seen := map[string]bool{}
	for line := range strings.Lines(readFile("/proc/mounts")) {
		f := strings.Fields(line)
		var st syscall.Statfs_t
		if len(f) < 4 || !strings.HasPrefix(f[0], "/dev/") || seen[f[0]] || syscall.Statfs(f[1], &st) != nil {
			continue
		}
		seen[f[0]] = true
		bs := uint64(st.Bsize)
		l.FS = append(l.FS, FS{Mount: f[1], Device: f[0], Type: f[2], Total: st.Blocks * bs,
			Used: (st.Blocks - st.Bfree) * bs, Avail: st.Bavail * bs, RO: strings.HasPrefix(f[3], "ro")})
	}
	if f := strings.Fields(readFile("/proc/uptime")); len(f) > 0 {
		v, _ := strconv.ParseFloat(f[0], 64)
		u := int64(v)
		l.Uptime = &u
	}
}

func platformStatic(s *Static) {
	s.OS, s.Reference, s.Arch, s.CPUs = "Linux", true, runtime.GOARCH, runtime.NumCPU()
	s.OSVersion = strings.TrimSpace(readFile("/proc/sys/kernel/osrelease"))
	s.Kernel = strings.TrimSpace(readFile("/proc/version"))
	s.Hostname, _ = os.Hostname()
	for line := range strings.Lines(readFile("/proc/cpuinfo")) {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "model name" {
			s.CPUModel = strings.TrimSpace(v)
			break
		}
	}
	if f := strings.Fields(readFile("/proc/uptime")); len(f) > 0 {
		v, _ := strconv.ParseFloat(f[0], 64)
		b := time.Now().Add(-time.Duration(v * float64(time.Second))).UTC().Truncate(time.Second)
		s.Boot = &b
	}
	devs, _ := filepath.Glob("/sys/block/*")
	for _, d := range devs {
		size := num(readFile(d+"/size")) * 512
		n := filepath.Base(d)
		if size == 0 || strings.HasPrefix(n, "loop") || strings.HasPrefix(n, "ram") {
			continue
		}
		disk := Disk{Name: n, Model: strings.TrimSpace(readFile(d + "/device/model")), Size: size, Partitions: []Partition{}}
		parts, _ := filepath.Glob(d + "/" + n + "*")
		for _, p := range parts {
			disk.Partitions = append(disk.Partitions, Partition{Name: filepath.Base(p), Size: num(readFile(p+"/size")) * 512})
		}
		s.Disks = append(s.Disks, disk)
	}
	s.Missing["packages"] = "Paketdaten werden nur unter FreeBSD gelesen."
}

func OutdatedPackages(context.Context) (Outdated, error) {
	return Outdated{Reason: "Paketaktualisierungen werden nur unter FreeBSD geprüft."}, nil
}
