package unit

import (
	"errors"
	"testing"
	"time"

	"seti-p2p/internal/routing"
	"seti-p2p/internal/tunnel"
)

func mkRouteContact(id byte) routing.Contact {
	nid := make([]byte, 32)
	nid[0] = id
	return routing.Contact{
		NodeID:            nid,
		IdentityAlgorithm: "ed25519",
		Host:              "127.0.0.1",
		Port:              9100 + uint16(id),
	}
}

func mkValidRoute() *tunnel.Route {
	init := mkRouteContact(0x99)
	return &tunnel.Route{
		TunnelID:         [16]byte{1, 2, 3},
		Path:             []routing.Contact{mkRouteContact(10), mkRouteContact(20), mkRouteContact(30), mkRouteContact(40)},
		MaxHops:          5,
		ExpiresAt:        time.Now().Add(2 * time.Minute),
		InitiatorID:      init.NodeID,
		InitiatorContact: init,
		DestinationID:    mkRouteContact(40).NodeID,
	}
}

func TestRouteValidateOK(t *testing.T) {
	r := mkValidRoute()
	if err := r.Validate(3, time.Now()); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestRouteValidateTooShort(t *testing.T) {
	r := mkValidRoute()
	r.Path = r.Path[:2]
	if err := r.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteTooShort) {
		t.Fatalf("err=%v, want ErrRouteTooShort", err)
	}
}

func TestRouteValidateTooLong(t *testing.T) {
	r := mkValidRoute()
	r.MaxHops = 2
	if err := r.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteTooLong) {
		t.Fatalf("err=%v, want ErrRouteTooLong", err)
	}
}

func TestRouteValidateLoop(t *testing.T) {
	r := mkValidRoute()
	r.Path[2] = r.Path[1]
	if err := r.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteLoop) {
		t.Fatalf("err=%v, want ErrRouteLoop", err)
	}
}

func TestRouteValidateBadDestination(t *testing.T) {
	r := mkValidRoute()
	r.DestinationID = mkRouteContact(0x55).NodeID
	if err := r.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteBadDestination) {
		t.Fatalf("err=%v, want ErrRouteBadDestination", err)
	}
}

func TestRouteValidateInitiatorInPath(t *testing.T) {
	r := mkValidRoute()
	r.Path[0] = routing.Contact{
		NodeID:            append([]byte(nil), r.InitiatorID...),
		IdentityAlgorithm: "ed25519",
		Host:              "127.0.0.1",
		Port:              9200,
	}
	if err := r.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteInitiatorInPath) {
		t.Fatalf("err=%v, want ErrRouteInitiatorInPath", err)
	}
}

func TestRouteValidateExpired(t *testing.T) {
	r := mkValidRoute()
	r.ExpiresAt = time.Now().Add(-time.Second)
	if err := r.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteExpired) {
		t.Fatalf("err=%v, want ErrRouteExpired", err)
	}
}

func TestRouteValidateBadHop(t *testing.T) {
	r := mkValidRoute()
	r.Path[1].Host = ""
	if err := r.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteBadHop) {
		t.Fatalf("err=%v, want ErrRouteBadHop", err)
	}
	r2 := mkValidRoute()
	r2.Path[1].NodeID = r2.Path[1].NodeID[:31]
	if err := r2.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteBadHop) {
		t.Fatalf("err=%v, want ErrRouteBadHop for short node_id", err)
	}
}

func TestRouteValidateBadInitiatorContact(t *testing.T) {
	r := mkValidRoute()
	r.InitiatorContact = routing.Contact{}
	if err := r.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteBadInitiator) {
		t.Fatalf("err=%v, want ErrRouteBadInitiator for empty contact", err)
	}

	r2 := mkValidRoute()
	r2.InitiatorContact.NodeID = mkRouteContact(0x77).NodeID
	if err := r2.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteBadInitiator) {
		t.Fatalf("err=%v, want ErrRouteBadInitiator for node_id mismatch", err)
	}

	r3 := mkValidRoute()
	r3.InitiatorContact.Host = ""
	if err := r3.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteBadInitiator) {
		t.Fatalf("err=%v, want ErrRouteBadInitiator for empty host", err)
	}

	r4 := mkValidRoute()
	r4.InitiatorContact.Port = 0
	if err := r4.Validate(3, time.Now()); !errors.Is(err, tunnel.ErrRouteBadInitiator) {
		t.Fatalf("err=%v, want ErrRouteBadInitiator for zero port", err)
	}
}

func TestRouteHelpers(t *testing.T) {
	r := mkValidRoute()
	relays := r.Relays()
	if len(relays) != 3 {
		t.Fatalf("Relays len=%d, want 3", len(relays))
	}
	if !r.Contains(r.Path[0].NodeID) {
		t.Fatal("Contains must find relay")
	}
	if r.Contains(mkRouteContact(0x77).NodeID) {
		t.Fatal("Contains must not find absent node")
	}
	if r.Destination().NodeID[0] != 40 {
		t.Fatalf("Destination mismatch")
	}
}
