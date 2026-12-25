package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"0.1.0", "v0.1.0", 0}, {"0.9.0", "0.10.0", -1}, {"1.0.0", "0.99.9", 1}, {"1.0.0-rc1", "1.0.0", -1}, {"1.0.0", "1.0.0-rc1", 1}} {
		if g, err := Compare(c.a, c.b); err != nil || g != c.want {
			t.Errorf("%v: %d %v", c, g, err)
		}
	}
	if _, err := Compare("main", "1.0.0"); err == nil {
		t.Error("branch name accepted")
	}
}

func TestCheck(t *testing.T) {
	status, body := 200, `{"tag_name":"v0.2.0","published_at":"2027-01-01T00:00:00Z"}`
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer s.Close()
	old := URL
	URL = s.URL
	defer func() { URL = old }()
	if r, err := Check(context.Background(), "0.1.0"); err != nil || !r.Newer {
		t.Fatal(r, err)
	}
	body = `{"tag_name":"$(reboot)"}`
	if _, err := Check(context.Background(), "0.1.0"); err == nil {
		t.Fatal("bogus tag accepted")
	}
	status = 404
	if r, err := Check(context.Background(), "0.1.0"); err != nil || !r.None {
		t.Fatal(r, err)
	}
	status = 500
	if _, err := Check(context.Background(), "0.1.0"); err == nil {
		t.Fatal("server error ignored")
	}
}
