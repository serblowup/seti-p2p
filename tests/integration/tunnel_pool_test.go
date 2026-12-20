package integration

import (
	"bytes"
	"context"
	"testing"
	"time"

	"seti-p2p/internal/node"
)

func TestTunnelPool(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy tunnel pool test")
	}
	seed, clients := newTunnelCluster(t, 27801, 20, 3)
	initiator := clients[0]
	destination := clients[19]
	destContact, err := destination.SelfContact()
	if err != nil {
		t.Fatalf("dest SelfContact: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	if _, err := initiator.EnsurePool(ctx, destContact, false, false, 3); err != nil {
		t.Fatalf("EnsurePool: %v", err)
	}
	if got := initiator.TunnelPoolSize(); got < 3 {
		t.Fatalf("pool size=%d, want >= 3", got)
	}

	active, ok := initiator.ActiveTunnelFromPool()
	if !ok {
		t.Fatalf("no active tunnel in pool")
	}
	if len(active.Route.Path) != 4 {
		t.Fatalf("active path len=%d, want 4", len(active.Route.Path))
	}

	rec1, err := initiator.SendMessageVia(ctx, active.ID, destContact, "pool-before-failure")
	if err != nil {
		t.Fatalf("pre-failure SendMessageVia: %v", err)
	}
	if rec1.Status != "delivered" {
		t.Fatalf("pre-failure status=%q, want delivered", rec1.Status)
	}
	if rec1.DirectFallback {
		t.Fatalf("pre-failure DirectFallback=true")
	}

	failedRelay := active.Route.Path[1]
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
		t.Fatalf("failed relay %x not found", failedRelay.NodeID[:4])
	}
	failedNode.Stop()
	time.Sleep(200 * time.Millisecond)

	rec2, err := initiator.SendMessageVia(ctx, active.ID, destContact, "pool-after-failure")
	if err != nil {
		t.Fatalf("post-failure SendMessageVia: %v", err)
	}
	if rec2.Status != "delivered" {
		t.Fatalf("post-failure status=%q, want delivered", rec2.Status)
	}
	if rec2.DirectFallback {
		t.Fatalf("post-failure DirectFallback=true")
	}
	if rec2.TunnelID == active.ID && !rec2.Recovered {
		t.Fatalf("post-failure tunnel not switched and not rebuilt")
	}
	if rec2.Switched {
		t.Logf("switched to standby: old=%x new=%x rtt_ms=%d", active.ID[:4], rec2.TunnelID[:4], rec2.DeliveredAtMs-rec2.SentAtMs)
	} else if rec2.Recovered {
		t.Logf("rebuilt with exclude: old=%x new=%x rtt_ms=%d", active.ID[:4], rec2.TunnelID[:4], rec2.DeliveredAtMs-rec2.SentAtMs)
	}
}
