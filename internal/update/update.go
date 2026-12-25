// Package update asks GitHub for the newest release when a person requests it.
// Installing stays a separate, manual step on the command line.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

var URL = "https://api.github.com/repos/DennoDhn/ServerDeck/releases/latest"

type Result struct {
	Current   string    `json:"current"`
	Latest    string    `json:"latest,omitempty"`
	Newer     bool      `json:"newer"`
	Published time.Time `json:"published,omitzero"`
	None      bool      `json:"no_release"`
}

var verRe = regexp.MustCompile(`^v?(\d{1,6})\.(\d{1,6})\.(\d{1,6})(-[0-9A-Za-z.-]+)?$`)

// Compare orders two semantic versions; a pre-release sorts before its release.
func Compare(a, b string) (int, error) {
	x, y := verRe.FindStringSubmatch(a), verRe.FindStringSubmatch(b)
	if x == nil || y == nil {
		return 0, errors.New("not a semantic version")
	}
	for i := 1; i <= 3; i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			if m < n {
				return -1, nil
			}
			return 1, nil
		}
	}
	switch {
	case x[4] == y[4]:
		return 0, nil
	case x[4] == "":
		return 1, nil
	case y[4] == "" || x[4] < y[4]:
		return -1, nil
	}
	return 1, nil
}

func Check(ctx context.Context, current string) (*Result, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ServerDeck")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	r := &Result{Current: current}
	if resp.StatusCode == http.StatusNotFound {
		r.None = true
		return r, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel struct {
		Tag       string    `json:"tag_name"`
		Published time.Time `json:"published_at"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, err
	}
	if !verRe.MatchString(rel.Tag) {
		return nil, errors.New("the release has no semantic version")
	}
	r.Latest, r.Published = rel.Tag, rel.Published
	c, err := Compare(current, rel.Tag)
	r.Newer = err == nil && c < 0
	return r, nil
}
