package integration

import (
	"context"
	"testing"
	"time"
)

func TestTunnelE2EHandshake(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy tunnel test")
	}
	_, clients := newTunnelCluster(t, 27301, 20, 3)
	initiator := clients[0]
	destination := clients[19]
	destContact, err := destination.SelfContact()
	if err != nil {
		t.Fatalf("dest SelfContact: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tun, _, err := initiator.BuildTunnel(ctx, destContact, false, true)
	if err != nil {
		t.Fatalf("BuildTunnel e2e: %v", err)
	}
	if tun.E2ESession() == nil {
		t.Fatal("initiator E2E session not established")
	}
	t.Logf("e2e tunnel=%x path=%d", tun.ID[:4], len(tun.Route.Path))
}
