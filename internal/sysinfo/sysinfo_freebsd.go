//lint:file-ignore SA1019 golang.org/x/net/route does not expose the traffic counters

package sysinfo

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var le = binary.LittleEndian

const cpuStates, idleState = 5, 4 // sys/resource.h: user, nice, sys, intr, idle

func readCounters() counters {
	c := counters{at: time.Now(), net: map[string][2]uint64{}}
	add := func(b []byte) {
		for len(b) >= cpuStates*8 {
			var t uint64
			for i := range cpuStates {
				t += le.Uint64(b[i*8:])
			}
			c.total = append(c.total, t)
			c.idle = append(c.idle, le.Uint64(b[idleState*8:]))
			b = b[cpuStates*8:]
		}
	}
	if b, err := unix.SysctlRaw("kern.cp_time"); err == nil {
		add(b)
		if b, err := unix.SysctlRaw("kern.cp_times"); err == nil {
			n := cpuCount() * cpuStates * 8
			add(b[:min(len(b), n)])
		}
	}
	for _, n := range ifStats() {
		c.net[n.Name] = [2]uint64{n.RxBytes, n.TxBytes}
	}
	return c
}

func cpuCount() int {
	n, err := unix.SysctlUint32("hw.ncpu")
	if err != nil {
		return runtime.NumCPU()
	}
	return int(n)
}

// ifStats reads link counters from the routing sysctl, as netstat -i does.
func ifStats() []Net {
	rib, err := syscall.RouteRIB(syscall.NET_RT_IFLIST, 0)
	if err != nil {
		return nil
	}
	msgs, err := syscall.ParseRoutingMessage(rib)
	if err != nil {
		return nil
	}
	var out []Net
	for _, m := range msgs {
		im, ok := m.(*syscall.InterfaceMessage)
		if !ok {
			continue
		}
		sas, err := syscall.ParseRoutingSockaddr(im)
		if err != nil {
			continue
		}
		for _, sa := range sas {
			dl, ok := sa.(*syscall.SockaddrDatalink)
			if !ok || int(dl.Nlen) > len(dl.Data) {
				continue
			}
			b := make([]byte, dl.Nlen)
			for i := range b {
				b[i] = byte(dl.Data[i])
			}
			d := im.Header.Data
			out = append(out, Net{Name: string(b), LinkBPS: uint64(d.Baudrate),
				RxBytes: uint64(d.Ibytes), TxBytes: uint64(d.Obytes), RxErrs: uint64(d.Ierrors), TxErrs: uint64(d.Oerrors)})
			break
		}
	}
	return out
}

func platformLive(l *Live) {
	if b, err := unix.SysctlRaw("vm.loadavg"); err == nil && len(b) >= 24 {
		// struct loadavg { fixpt_t ldavg[3]; long fscale; }
		if scale := float64(le.Uint64(b[16:])); scale > 0 {
			for i := range 3 {
				l.Load = append(l.Load, float64(le.Uint32(b[i*4:]))/scale)
			}
		}
	} else {
		l.Missing["load"] = "vm.loadavg ist nicht lesbar."
	}
	l.Memory = memory()
	if l.Memory == nil {
		l.Missing["memory"] = "Die Speicherzähler des Kernels sind nicht lesbar."
	}
	for i := range cpuCount() {
		if t, err := unix.SysctlUint32(fmt.Sprintf("dev.cpu.%d.temperature", i)); err == nil {
			l.Temps = append(l.Temps, Temp{fmt.Sprintf("CPU %d", i), float64(int32(t))/10 - 273.15})
		}
	}
	for i := range 4 {
		if t, err := unix.SysctlUint32(fmt.Sprintf("hw.acpi.thermal.tz%d.temperature", i)); err == nil {
			l.Temps = append(l.Temps, Temp{fmt.Sprintf("ACPI-Zone %d", i), float64(int32(t))/10 - 273.15})
		}
	}
	if len(l.Temps) == 0 {
		l.Missing["temps"] = "Kein Sensor verfügbar. Bei Intel-CPUs liefert ihn das Kernelmodul coretemp (kldload coretemp)."
	}
	if n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT); err == nil {
		buf := make([]unix.Statfs_t, n+4)
		if n, err = unix.Getfsstat(buf, unix.MNT_NOWAIT); err == nil {
			for _, s := range buf[:n] {
				t := unix.ByteSliceToString(s.Fstypename[:])
				switch t {
				case "devfs", "fdescfs", "procfs", "linprocfs", "linsysfs", "nullfs", "autofs":
					continue
				}
				l.FS = append(l.FS, FS{Mount: unix.ByteSliceToString(s.Mntonname[:]), Device: unix.ByteSliceToString(s.Mntfromname[:]),
					Type: t, Total: s.Blocks * s.Bsize, Used: (s.Blocks - s.Bfree) * s.Bsize,
					Avail: uint64(max(s.Bavail, 0)) * s.Bsize, RO: s.Flags&unix.MNT_RDONLY != 0})
			}
		}
	}
	if len(l.FS) == 0 {
		l.Missing["filesystems"] = "Die Liste der Dateisysteme ist nicht lesbar."
	}
	l.Net = ifStats()
	if b := bootTime(); b != nil {
		u := int64(time.Since(*b).Seconds())
		l.Uptime = &u
	}
}

func memory() *Memory {
	total, err := unix.SysctlUint64("hw.physmem")
	if err != nil {
		return nil
	}
	page := uint64(unix.Getpagesize())
	d := map[string]uint64{}
	for _, k := range []string{"free", "active", "inactive", "laundry", "wire"} {
		v, err := unix.SysctlUint32("vm.stats.vm.v_" + k + "_count")
		if err != nil {
			return nil
		}
		d[k] = uint64(v) * page
	}
	m := &Memory{Total: total, Detail: d, Free: d["free"] + d["inactive"]}
	m.Used = total - min(total, m.Free)
	for i := 0; ; i++ {
		// struct xswdev: version(4) pad(4) dev(8) flags(4) nblks(4) used(4)
		b, err := unix.SysctlRaw("vm.swap_info", i)
		if err != nil || len(b) < 28 {
			break
		}
		m.SwapSize += uint64(le.Uint32(b[20:])) * page
		m.SwapUsed += uint64(le.Uint32(b[24:])) * page
	}
	return m
}

func bootTime() *time.Time {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return nil
	}
	t := time.Unix(tv.Unix()).UTC()
	return &t
}

const pkgBin = "/usr/local/sbin/pkg" // never /usr/sbin/pkg: that one bootstraps

func platformStatic(s *Static) {
	str := func(k string) string { v, _ := unix.Sysctl(k); return strings.TrimSpace(v) }
	s.OS, s.OSVersion, s.Arch = str("kern.ostype"), str("kern.osrelease"), str("hw.machine_arch")
	s.Kernel, _, _ = strings.Cut(str("kern.version"), "\n")
	s.Hostname, s.CPUModel, s.CPUs, s.Boot = str("kern.hostname"), str("hw.model"), cpuCount(), bootTime()
	ctx := context.Background()
	if o, err := run(ctx, "/bin/freebsd-version", "-k", "-u"); err == nil {
		if f := strings.Fields(o); len(f) == 2 {
			s.KernelOnDsk, s.Userland = f[0], f[1]
			s.RebootHint = f[0] != s.OSVersion
		}
	} else {
		s.Missing["userland"] = "freebsd-version konnte nicht ausgeführt werden."
	}
	if _, err := os.Stat(pkgBin); err != nil {
		s.Missing["packages"] = "Die Paketverwaltung pkg ist nicht installiert."
	} else if o, err := run(ctx, pkgBin, "query", "%n"); err == nil {
		n := strings.Count(o, "\n")
		s.Packages = &n
	} else {
		s.Missing["packages"] = "Die Paketdatenbank ist nicht lesbar."
	}
	if b, err := unix.SysctlRaw("kern.geom.confxml"); err == nil {
		s.Disks, err = parseGeom([]byte(strings.TrimRight(string(b), "\x00")))
		if err != nil {
			s.Missing["disks"] = "Die GEOM-Daten sind nicht auswertbar."
		}
	} else {
		s.Missing["disks"] = "kern.geom.confxml ist nicht lesbar."
	}
}

// OutdatedPackages compares installed packages with the local catalogue. It
// does not contact the network; CatalogAge tells how fresh the answer is.
func OutdatedPackages(ctx context.Context) (Outdated, error) {
	if _, err := os.Stat(pkgBin); err != nil {
		return Outdated{Reason: "Die Paketverwaltung pkg ist nicht installiert."}, nil
	}
	var newest time.Time
	for _, g := range []string{"/var/db/pkg/repos/*/db", "/var/db/pkg/repo-*.sqlite"} {
		ms, _ := filepath.Glob(g)
		for _, m := range ms {
			if st, err := os.Stat(m); err == nil && st.ModTime().After(newest) {
				newest = st.ModTime()
			}
		}
	}
	if newest.IsZero() {
		return Outdated{Reason: "Es gibt noch keinen Paketkatalog. Als root einmal „pkg update“ ausführen."}, nil
	}
	out, err := run(ctx, pkgBin, "version", "-v", "-U", "-R", "-l", "<")
	if err != nil {
		return Outdated{Reason: "pkg version ist fehlgeschlagen."}, nil
	}
	return Outdated{Available: true, Catalog: &newest, Packages: parsePkgVersion(out)}, nil
}
