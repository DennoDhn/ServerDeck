package sysinfo

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestParsePS(t *testing.T) {
	p := parsePS("    0 root     0.0   832   93600 DLs kernel\n  812 www      1.5 20480      12 S    nginx: worker process\nkaputt\n")
	if len(p) != 2 || p[1].PID != 812 || p[1].RSS != 20480*1024 || p[1].Name != "nginx: worker process" || p[1].CPU != 1.5 || p[0].Elapsed != 93600 {
		t.Fatalf("%+v", p)
	}
}

func TestParseGeom(t *testing.T) {
	d, err := parseGeom([]byte(`<mesh><class id="1"><name>PART</name><geom id="2"><name>mmcsd0</name><config><scheme>GPT</scheme></config>
<provider id="3"><name>mmcsd0p2</name><mediasize>1000</mediasize><config><type>freebsd-ufs</type><label>(null)</label></config></provider></geom></class>
<class id="4"><name>DISK</name><geom id="5"><name>mmcsd0</name><provider id="6"><name>mmcsd0</name><mediasize>31268536320</mediasize><config><descr>MMCHC DF4032</descr></config></provider></geom></class></mesh>`))
	if err != nil || len(d) != 1 || d[0].Size != 31268536320 || d[0].Model != "MMCHC DF4032" || len(d[0].Partitions) != 1 || d[0].Partitions[0].Type != "freebsd-ufs" || d[0].Partitions[0].Label != "" {
		t.Fatalf("%v %+v", err, d)
	}
}

func TestParsePkgVersion(t *testing.T) {
	u := parsePkgVersion("curl-8.17.0                        <   needs updating (remote has 8.18.0)\n")
	if len(u) != 1 || u[0].Package != "curl-8.17.0" || u[0].Note != "8.18.0" {
		t.Fatalf("%+v", u)
	}
}

func TestParseIfList(t *testing.T) {
	m := make([]byte, 16+152+24)
	le.PutUint16(m, uint16(len(m)))
	m[2], m[3] = 5, 0x0e
	le.PutUint16(m[12:], 1)
	le.PutUint16(m[22:], 152)
	for i, v := range []uint64{1e9, 10, 1, 20, 2, 0, 3000, 4000} { // baudrate, packets, errors, packets, errors, collisions, bytes
		le.PutUint64(m[32+8*i:], v)
	}
	other := []byte{8, 0, 5, 0x0c, 0, 0, 0, 0}
	n := parseIfList(append(append(append([]byte{}, m...), other...), m[:50]...), map[int]string{1: "re0"})
	if len(n) != 1 || n[0].Name != "re0" || n[0].LinkBPS != 1e9 || n[0].RxErrs != 1 || n[0].TxErrs != 2 || n[0].RxBytes != 3000 || n[0].TxBytes != 4000 {
		t.Fatalf("%+v", n)
	}
}

func TestUsage(t *testing.T) {
	if p, _ := usage(counters{}, counters{}); p != nil {
		t.Fatal("no data must stay nil")
	}
	p, c := usage(counters{total: []uint64{100, 100}, idle: []uint64{50, 50}}, counters{total: []uint64{200, 200}, idle: []uint64{125, 150}})
	if *p != 25 || c[0] != 0 {
		t.Fatal(*p, c)
	}
}

// TestRealSystem checks the values of the machine it runs on. On FreeBSD this
// covers the sysctl layouts, which cannot be verified anywhere else.
func TestRealSystem(t *testing.T) {
	c := New()
	l, s := c.Live(), c.Static()
	t.Logf("live: %+v", *l)
	t.Logf("static: %+v", *s)
	if l.CPUPercent == nil || *l.CPUPercent < 0 || *l.CPUPercent > 100 || len(l.Cores) != s.CPUs {
		t.Error("cpu", l.CPUPercent, l.Cores)
	}
	if len(l.Load) != 3 || l.Load[0] < 0 || l.Load[0] > 1000 {
		t.Error("load", l.Load)
	}
	if m := l.Memory; m == nil || m.Total < 64<<20 || m.Used == 0 || m.Used > m.Total || m.SwapUsed > m.SwapSize {
		t.Errorf("memory %+v", m)
	} else {
		t.Logf("memory: %+v", *m)
	}
	if l.Uptime == nil || *l.Uptime <= 0 || *l.Uptime > 10*365*86400 {
		t.Error("uptime", l.Uptime)
	}
	if s.OS == "" || s.OSVersion == "" || s.Kernel == "" || s.Hostname == "" || s.Boot == nil || s.Boot.After(time.Now()) {
		t.Errorf("static %+v", s)
	}
	if s.OS == "FreeBSD" {
		root := false
		for _, f := range l.FS {
			root = root || f.Mount == "/" && f.Total > 0 && f.Used <= f.Total
		}
		if !root || len(l.Net) == 0 || s.CPUModel == "" || s.Userland == "" || len(s.Disks) == 0 || s.Disks[0].Size == 0 {
			t.Errorf("incomplete FreeBSD data: fs=%+v net=%+v static=%+v", l.FS, l.Net, s)
		}
		var rx uint64
		for _, n := range l.Net {
			rx += n.RxBytes
		}
		if rx == 0 {
			t.Errorf("no traffic counted: %+v", l.Net)
		}
		o, err := OutdatedPackages(context.Background())
		t.Logf("outdated: %+v %v", o, err)
	}
	ps, err := c.Procs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	me := false
	for _, p := range ps {
		me = me || p.PID == os.Getpid() && p.RSS > 0 && p.User != ""
	}
	if !me {
		t.Error("own process missing from the list")
	}
}
