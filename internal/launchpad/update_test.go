package launchpad

import (
	"net/http"
	"strings"
	"testing"
)

func TestRateLimitedReleaseHint(t *testing.T) {
	for _, c := range []struct {
		status    int
		remaining string
		limited   bool
	}{{403, "0", true}, {403, "", false}, {429, "", true}, {500, "", false}} {
		r := &http.Response{StatusCode: c.status, Header: make(http.Header)}
		r.Header.Set("X-RateLimit-Remaining", c.remaining)
		if got := strings.Contains(releaseStatusError(r).Error(), "rate limit"); got != c.limited {
			t.Fatalf("status=%d, remaining=%q: limited=%v", c.status, c.remaining, got)
		}
	}
}

func TestNewerVersionDoesNotOfferDowngrade(t *testing.T) {
	cases := []struct {
		candidate string
		current   string
		want      bool
	}{
		{"0.2.1", "0.2.0", true},
		{"0.3.0", "0.2.9", true},
		{"0.2.0", "0.2.0", false},
		{"0.1.0", "0.2.0", false},
	}
	for _, item := range cases {
		if got := newerVersion(item.candidate, item.current); got != item.want {
			t.Fatalf("newerVersion(%q, %q) = %v, want %v", item.candidate, item.current, got, item.want)
		}
	}
}
