package eventlog

import (
	"os"
	"strings"
	"testing"
)

func TestRotation(t *testing.T) {
	d := t.TempDir()
	l, err := Open(d)
	if err != nil {
		t.Fatal(err)
	}
	l.MaxSize, l.Keep = 2000, 2
	for i := range 200 {
		l.Add(Event{Level: "info", Kind: "app", Action: "x", Data: map[string]any{"i": i}, Msg: strings.Repeat("a", 50)})
	}
	fs, _ := os.ReadDir(d)
	var sum int64
	for _, f := range fs {
		i, _ := f.Info()
		sum += i.Size()
		if i.Mode().Perm() != 0o600 {
			t.Error(i.Mode())
		}
	}
	if len(fs) != 3 || sum > 6000 {
		t.Fatal(len(fs), sum)
	}
	e, err := l.Read(20, func(e *Event) bool { return true })
	if err != nil || len(e) != 20 || e[0].Data["i"].(float64) != 199 || e[19].Data["i"].(float64) != 180 {
		t.Fatal(err, len(e), e[0])
	}
	l.Close()
	if l, err = Open(d); err != nil { // reopening appends
		t.Fatal(err)
	}
	if e, _ = l.Read(1, nil); e[0].Data["i"].(float64) != 199 {
		t.Fatal(e)
	}
}
