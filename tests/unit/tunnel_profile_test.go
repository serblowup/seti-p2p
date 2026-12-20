package unit

import (
	"testing"
	"time"

	"seti-p2p/internal/tunnel"
)

func TestProfileOnSuccessFailure(t *testing.T) {
	now := time.Now()
	p := &tunnel.RelayProfile{NodeID: make([]byte, 32)}

	p.OnSuccess(10, now)
	if p.Successes != 1 || p.ConsecutiveFailures != 0 {
		t.Fatalf("after first success: succ=%d cf=%d", p.Successes, p.ConsecutiveFailures)
	}
	if p.EMASuccess != 1.0 {
		t.Fatalf("EMASuccess=%v, want 1.0", p.EMASuccess)
	}
	if p.EMALatencyMs != 10 {
		t.Fatalf("EMALatencyMs=%v, want 10", p.EMALatencyMs)
	}

	p.OnSuccess(20, now)
	if p.EMALatencyMs < 10 || p.EMALatencyMs > 20 {
		t.Fatalf("EMALatencyMs=%v out of [10,20]", p.EMALatencyMs)
	}

	p.OnFailure(now)
	p.OnFailure(now)
	if p.Failures != 2 || p.ConsecutiveFailures != 2 {
		t.Fatalf("failures=%d cf=%d", p.Failures, p.ConsecutiveFailures)
	}
	p.OnSuccess(15, now)
	if p.ConsecutiveFailures != 0 {
		t.Fatalf("ConsecutiveFailures not reset: %d", p.ConsecutiveFailures)
	}
}

func TestProfileScoreMonotonic(t *testing.T) {
	now := time.Now()

	base := &tunnel.RelayProfile{}
	base.OnSuccess(50, now)
	s0 := base.Score(now)

	slower := &tunnel.RelayProfile{}
	slower.OnSuccess(500, now)
	if slower.Score(now) >= s0 {
		t.Fatalf("slower score=%v must be < base=%v", slower.Score(now), s0)
	}

	failing := &tunnel.RelayProfile{}
	failing.OnSuccess(50, now)
	failing.OnFailure(now)
	failing.OnFailure(now)
	if failing.Score(now) >= s0 {
		t.Fatalf("failing score=%v must be < base=%v", failing.Score(now), s0)
	}

	old := &tunnel.RelayProfile{}
	old.OnSuccess(50, now.Add(-10*time.Minute))
	if old.Score(now) >= s0 {
		t.Fatalf("stale score=%v must be < base=%v", old.Score(now), s0)
	}
}

func TestProfileScoreFreshNeutral(t *testing.T) {
	p := &tunnel.RelayProfile{}
	if got := p.Score(time.Now()); got != 0.5 {
		t.Fatalf("fresh score=%v, want 0.5", got)
	}
}

func TestSubnetOf(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"127.0.0.5", "127.0.0.0/24"},
		{"127.0.0.200", "127.0.0.0/24"},
		{"10.1.2.3", "10.1.2.0/24"},
		{"::1", "::/48"},
		{"2001:db8:1:2::1", "2001:db8:1::/48"},
		{"Node-01.Local", "host:node-01.local"},
		{"", ""},
	}
	for _, c := range cases {
		got := tunnel.SubnetOf(c.in)
		if got != c.want {
			t.Fatalf("SubnetOf(%q)=%q, want %q", c.in, got, c.want)
		}
	}
}
