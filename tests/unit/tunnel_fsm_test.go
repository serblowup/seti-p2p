package unit

import (
	"testing"

	"seti-p2p/internal/tunnel"
)

func TestTransitionHappyPaths(t *testing.T) {
	cases := []struct {
		from tunnel.State
		ev   tunnel.Event
		want tunnel.State
	}{
		{tunnel.StateBuilding, tunnel.EventBuildOK, tunnel.StateActive},
		{tunnel.StateBuilding, tunnel.EventBuildFail, tunnel.StateDead},
		{tunnel.StateBuilding, tunnel.EventClose, tunnel.StateClosing},
		{tunnel.StateActive, tunnel.EventDataAck, tunnel.StateActive},
		{tunnel.StateActive, tunnel.EventAckTimeout, tunnel.StateDegraded},
		{tunnel.StateActive, tunnel.EventHopFailed, tunnel.StateDegraded},
		{tunnel.StateActive, tunnel.EventClose, tunnel.StateClosing},
		{tunnel.StateActive, tunnel.EventTTLExpired, tunnel.StateClosing},
		{tunnel.StateDegraded, tunnel.EventDataAck, tunnel.StateActive},
		{tunnel.StateDegraded, tunnel.EventBuildOK, tunnel.StateActive},
		{tunnel.StateDegraded, tunnel.EventBuildFail, tunnel.StateDead},
		{tunnel.StateDegraded, tunnel.EventClose, tunnel.StateClosing},
		{tunnel.StateClosing, tunnel.EventClose, tunnel.StateDead},
	}
	for _, c := range cases {
		got, err := tunnel.Transition(c.from, c.ev)
		if err != nil {
			t.Fatalf("%s + %s: %v", c.from, c.ev, err)
		}
		if got != c.want {
			t.Fatalf("%s + %s: got %s, want %s", c.from, c.ev, got, c.want)
		}
	}
}

func TestTransitionInvalid(t *testing.T) {
	cases := []struct {
		from tunnel.State
		ev   tunnel.Event
	}{
		{tunnel.StateBuilding, tunnel.EventDataAck},
		{tunnel.StateBuilding, tunnel.EventAckTimeout},
		{tunnel.StateBuilding, tunnel.EventHopFailed},
		{tunnel.StateBuilding, tunnel.EventTTLExpired},
		{tunnel.StateActive, tunnel.EventBuildOK},
		{tunnel.StateActive, tunnel.EventBuildFail},
		{tunnel.StateClosing, tunnel.EventDataAck},
		{tunnel.StateClosing, tunnel.EventBuildOK},
		{tunnel.StateClosing, tunnel.EventAckTimeout},
		{tunnel.StateDead, tunnel.EventBuildOK},
		{tunnel.StateDead, tunnel.EventClose},
		{tunnel.StateDead, tunnel.EventDataAck},
	}
	for _, c := range cases {
		if _, err := tunnel.Transition(c.from, c.ev); err == nil {
			t.Fatalf("%s + %s: expected error", c.from, c.ev)
		}
	}
}

func TestStateEventStrings(t *testing.T) {
	states := []tunnel.State{
		tunnel.StateBuilding, tunnel.StateActive,
		tunnel.StateDegraded, tunnel.StateClosing, tunnel.StateDead,
	}
	names := []string{"BUILDING", "ACTIVE", "DEGRADED", "CLOSING", "DEAD"}
	for i, s := range states {
		if s.String() != names[i] {
			t.Fatalf("State(%d).String()=%q, want %q", i, s.String(), names[i])
		}
	}
	events := []tunnel.Event{
		tunnel.EventBuildOK, tunnel.EventBuildFail, tunnel.EventDataAck,
		tunnel.EventAckTimeout, tunnel.EventHopFailed, tunnel.EventClose,
		tunnel.EventTTLExpired,
	}
	enames := []string{"BUILD_OK", "BUILD_FAIL", "DATA_ACK", "ACK_TIMEOUT",
		"HOP_FAILED", "CLOSE", "TTL_EXPIRED"}
	for i, e := range events {
		if e.String() != enames[i] {
			t.Fatalf("Event(%d).String()=%q, want %q", i, e.String(), enames[i])
		}
	}
}
