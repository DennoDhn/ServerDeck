// Package eventlog writes structured events as JSON lines with built-in,
// size-bounded rotation. Total size never exceeds MaxSize*(Keep+1).
package eventlog

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Event struct {
	Time   time.Time      `json:"time"`
	Level  string         `json:"level"` // info, warn, error
	Kind   string         `json:"kind"`  // app or security
	Action string         `json:"action"`
	User   string         `json:"user,omitempty"`
	Remote string         `json:"remote,omitempty"`
	Msg    string         `json:"msg,omitempty"`
	Data   map[string]any `json:"data,omitempty"`
}

type Log struct {
	mu      sync.Mutex
	path    string
	f       *os.File
	size    int64
	MaxSize int64
	Keep    int
	failed  bool
}

func Open(dir string) (*Log, error) {
	l := &Log{path: filepath.Join(dir, "events.jsonl"), MaxSize: 1 << 20, Keep: 4}
	return l, l.open()
}

func (l *Log) open() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, st.Size()
	return nil
}

func (l *Log) name(i int) string {
	if i == 0 {
		return l.path
	}
	return fmt.Sprintf("%s.%d", l.path, i)
}

func (l *Log) rotate() error {
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
	_ = os.Remove(l.name(l.Keep))
	for i := l.Keep - 1; i >= 0; i-- {
		if err := os.Rename(l.name(i), l.name(i+1)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return l.open()
}

func (l *Log) Add(e Event) {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	e.Time = e.Time.UTC().Truncate(time.Millisecond)
	b, err := json.Marshal(e)
	if err != nil {
		b, _ = json.Marshal(Event{Time: e.Time, Level: "error", Kind: "app", Action: "log.marshal", Msg: err.Error()})
	}
	b = append(b, '\n')
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil || l.size+int64(len(b)) > l.MaxSize {
		if l.f == nil {
			err = l.open()
		} else {
			err = l.rotate()
		}
	}
	if err == nil {
		var n int
		n, err = l.f.Write(b)
		l.size += int64(n)
	}
	if err != nil && !l.failed {
		// Falls through to daemon(8), which forwards stderr to syslog. Once is enough.
		fmt.Fprintln(os.Stderr, "serverdeck: event log not writable:", err)
	}
	l.failed = err != nil
}

func (l *Log) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		l.f.Close()
		l.f = nil
	}
}

// Read returns up to limit matching events, newest first.
func (l *Log) Read(limit int, match func(*Event) bool) ([]Event, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Event{}
	for i := 0; i <= l.Keep && len(out) < limit; i++ {
		f, err := os.Open(l.name(i))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return out, err
		}
		var page []Event
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var e Event
			if json.Unmarshal(sc.Bytes(), &e) == nil && (match == nil || match(&e)) {
				page = append(page, e)
				if len(page) > 2*limit { // keep only the tail
					page = append(page[:0], page[len(page)-limit:]...)
				}
			}
		}
		f.Close()
		for j := len(page) - 1; j >= 0 && len(out) < limit; j-- {
			out = append(out, page[j])
		}
	}
	return out, nil
}
