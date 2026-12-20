package unit

import (
	"bytes"
	"testing"
	"time"

	"seti-p2p/internal/routing"
	"seti-p2p/internal/tunnel"
)

func mkSelectorContact(id byte, host string) routing.Contact {
	nid := make([]byte, 32)
	nid[0] = id
	return routing.Contact{
		NodeID:            nid,
		IdentityAlgorithm: "ed25519",
		Host:              host,
		Port:              9100 + uint16(id),
	}
}

func TestSelectorRejectsInitiatorAndDestination(t *testing.T) {
	self := mkSelectorContact(1, "10.0.0.1")
	dest := mkSelectorContact(2, "10.0.0.2")
	pool := []routing.Contact{
		self,
		dest,
		mkSelectorContact(3, "10.0.0.3"),
		mkSelectorContact(4, "10.0.0.4"),
	}
	sel := &tunnel.RandomSelector{}
	out, logv, err := sel.Select(pool, self.NodeID, dest.NodeID, 2, nil, time.Now())
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("selected=%d, want 2", len(out))
	}
	reasons := map[tunnel.RejectReason]int{}
	for _, r := range logv.Rejected {
		reasons[r.Reason]++
	}
	if reasons[tunnel.RejectInitiator] != 1 {
		t.Fatalf("initiator rejections=%d, want 1", reasons[tunnel.RejectInitiator])
	}
	if reasons[tunnel.RejectDestination] != 1 {
		t.Fatalf("destination rejections=%d, want 1", reasons[tunnel.RejectDestination])
	}
}

func TestSelectorRejectsDuplicates(t *testing.T) {
	self := mkSelectorContact(1, "10.0.0.1")
	dest := mkSelectorContact(2, "10.0.0.2")
	dup := mkSelectorContact(3, "10.0.0.3")
	pool := []routing.Contact{dup, dup, mkSelectorContact(4, "10.0.0.4")}
	sel := &tunnel.RandomSelector{}
	out, logv, err := sel.Select(pool, self.NodeID, dest.NodeID, 2, nil, time.Now())
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("selected=%d, want 2", len(out))
	}
	found := false
	for _, r := range logv.Rejected {
		if r.Reason == tunnel.RejectDuplicate {
			found = true
		}
	}
	if !found {
		t.Fatal("expected duplicate rejection")
	}
}

func TestSelectorNotEnoughCandidates(t *testing.T) {
	self := mkSelectorContact(1, "10.0.0.1")
	dest := mkSelectorContact(2, "10.0.0.2")
	pool := []routing.Contact{mkSelectorContact(3, "10.0.0.3")}
	sel := &tunnel.RandomSelector{}
	_, _, err := sel.Select(pool, self.NodeID, dest.NodeID, 3, nil, time.Now())
	if err == nil {
		t.Fatal("expected error when not enough candidates")
	}
}

func TestSelectorSubnetDiversity(t *testing.T) {
	self := mkSelectorContact(1, "10.0.0.1")
	dest := mkSelectorContact(2, "10.0.0.2")
	pool := []routing.Contact{
		mkSelectorContact(3, "10.0.1.1"),
		mkSelectorContact(4, "10.0.1.2"),
		mkSelectorContact(5, "10.0.1.3"),
	}
	sel := &tunnel.RandomSelector{SubnetDiversity: true}
	_, _, err := sel.Select(pool, self.NodeID, dest.NodeID, 2, nil, time.Now())
	if err == nil {
		t.Fatal("expected error for subnet clash with all candidates in same /24")
	}
}

func TestRatingSelectorPrefersHighScore(t *testing.T) {
	self := mkSelectorContact(1, "10.0.0.1")
	dest := mkSelectorContact(2, "10.0.0.2")
	good := mkSelectorContact(3, "10.0.1.1")
	bad := mkSelectorContact(4, "10.0.2.1")
	now := time.Now()
	store := tunnel.NewProfileStore()
	store.Update(good.NodeID, func(p *tunnel.RelayProfile) {
		p.OnSuccess(10, now)
		p.OnSuccess(10, now)
		p.OnSuccess(10, now)
	})
	store.Update(bad.NodeID, func(p *tunnel.RelayProfile) {
		p.OnFailure(now)
		p.OnFailure(now)
		p.OnFailure(now)
	})
	sel := &tunnel.RatingSelector{MinScore: 0.01}
	out, _, err := sel.Select([]routing.Contact{bad, good}, self.NodeID, dest.NodeID, 1, store, now)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("selected=%d, want 1", len(out))
	}
	if !bytes.Equal(out[0].NodeID, good.NodeID) {
		t.Fatal("rating selector must pick higher-score relay")
	}
}
