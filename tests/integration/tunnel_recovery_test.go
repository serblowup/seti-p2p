package integration

import (
	"bytes"
	"context"
	"testing"
	"time"

	"seti-p2p/internal/node"
)

func TestTunnelRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy tunnel recovery test")
	}
	seed, clients := newTunnelCluster(t, 27601, 20, 3)
	initiator := clients[0]
	destination := clients[19]
	destContact, err := destination.SelfContact()
	if err != nil {
		t.Fatalf("dest SelfContact: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	tun, _, err := initiator.BuildTunnel(ctx, destContact, false, false)
	if err != nil {
		t.Fatalf("BuildTunnel: %v", err)
	}
	if len(tun.Route.Path) != 4 {
		t.Fatalf("path len=%d, want 4", len(tun.Route.Path))
	}

	rec, err := initiator.SendMessageVia(ctx, tun.ID, destContact, "before-failure")
	if err != nil {
		t.Fatalf("pre-failure SendMessageVia: %v", err)
	}
	if rec.Status != "delivered" {
		t.Fatalf("pre-failure status=%q, want delivered", rec.Status)
	}

	failedRelay := tun.Route.Path[1]
	var failedNode *node.Node
	if bytes.Equal(seed.NodeID(), failedRelay.NodeID) {
		failedNode = seed
	} else {
		for _, c := range clients {
			if bytes.Equal(c.NodeID(), failedRelay.NodeID) {
				failedNode = c
				break
			}
		}
	}
	if failedNode == nil {
		t.Fatalf("failed relay %x not found in cluster", failedRelay.NodeID[:4])
	}
	failedNode.Stop()
	time.Sleep(200 * time.Millisecond)

	rec2, err := initiator.SendMessageVia(ctx, tun.ID, destContact, "after-failure")
	if err != nil {
		t.Fatalf("post-failure SendMessageVia: %v", err)
	}
	if rec2.Status != "delivered" {
		t.Fatalf("post-failure status=%q, want delivered", rec2.Status)
	}
	if !rec2.Recovered {
		t.Fatalf("post-failure Recovered=false, want true")
	}
	if rec2.TunnelID == tun.ID {
		t.Fatalf("post-failure tunnel_id unchanged, want new tunnel")
	}

	var oldState string
	snaps := initiator.TunnelSnapshots()
	for _, s := range snaps {
		if s.TunnelID == tun.ID {
			oldState = s.State
		}
	}
	if oldState != "" && oldState == "ACTIVE" {
		t.Fatalf("old tunnel state=%q, want DEGRADED/DEAD", oldState)
	}
	var newActive bool
	for _, s := range snaps {
		if s.TunnelID == rec2.TunnelID && s.State == "ACTIVE" {
			newActive = true
		}
	}
	if !newActive {
		t.Fatalf("new tunnel %x not ACTIVE", rec2.TunnelID[:4])
	}
	t.Logf("recovered: old=%x new=%x rtt_ms=%d",
		tun.ID[:4], rec2.TunnelID[:4], rec2.DeliveredAtMs-rec2.SentAtMs)
}
