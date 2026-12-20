package integration

import (
	"context"
	"testing"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
)

func newTunnelCluster(t *testing.T, basePort uint16, nClients int, minRelays int) (*node.Node, []*node.Node) {
	t.Helper()
	seedCfg := config.Default()
	seedCfg.StateDir = t.TempDir()
	seedCfg.ListenHost = "127.0.0.1"
	seedCfg.ListenPort = basePort
	seedCfg.KBucketSize = 4
	seedCfg.TunnelMinRelays = minRelays
	seedCfg.TunnelMaxHops = 5
	seedCfg.TunnelSubnetDiversity = false
	seed, err := node.New(seedCfg)
	if err != nil {
		t.Fatalf("seed New: %v", err)
	}
	ctx := context.Background()
	if err := seed.Start(ctx); err != nil {
		t.Fatalf("seed Start: %v", err)
	}
	t.Cleanup(func() { seed.Stop() })

	clients := make([]*node.Node, 0, nClients)
	for i := 0; i < nClients; i++ {
		c := config.Default()
		c.StateDir = t.TempDir()
		c.ListenHost = "127.0.0.1"
		c.ListenPort = basePort + 1 + uint16(i)
		c.KBucketSize = 4
		c.TunnelMinRelays = minRelays
		c.TunnelMaxHops = 5
		c.TunnelSubnetDiversity = false
		c.BootstrapPeers = []config.Contact{{Host: "127.0.0.1", Port: basePort}}
		nd, err := node.New(c)
		if err != nil {
			t.Fatalf("client %d New: %v", i, err)
		}
		if err := nd.Start(ctx); err != nil {
			t.Fatalf("client %d Start: %v", i, err)
		}
		t.Cleanup(func() { nd.Stop() })
		if err := nd.Bootstrap(ctx); err != nil {
			t.Fatalf("client %d Bootstrap: %v", i, err)
		}
		clients = append(clients, nd)
	}
	time.Sleep(2 * time.Second)
	return seed, clients
}

func TestTunnelBuildAndSend(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy tunnel test")
	}
	_, clients := newTunnelCluster(t, 27201, 20, 3)
	initiator := clients[0]
	destination := clients[19]
	destContact, err := destination.SelfContact()
	if err != nil {
		t.Fatalf("dest SelfContact: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	tun, slog, err := initiator.BuildTunnel(ctx, destContact, false, false)
	if err != nil {
		t.Fatalf("BuildTunnel: %v (initiator table=%d)", err, initiator.TableSize())
	}
	t.Logf("build ok: tunnel=%x path=%d mode=%s accepted=%d rejected=%d",
		tun.ID[:4], len(tun.Route.Path), slog.Mode, len(slog.Accepted), len(slog.Rejected))
	if len(tun.Route.Path) != 4 {
		t.Fatalf("path len=%d, want 4 (3 relays + destination)", len(tun.Route.Path))
	}
	if slog.Mode != "random" {
		t.Fatalf("selector mode=%q, want random", slog.Mode)
	}
	snaps := initiator.TunnelSnapshots()
	if len(snaps) == 0 {
		t.Fatal("no tunnel snapshots after build")
	}
	first := snaps[0]
	if first.State != "ACTIVE" {
		t.Fatalf("tunnel state=%q, want ACTIVE", first.State)
	}
	if first.Hops != 4 {
		t.Fatalf("snapshot hops=%d, want 4", first.Hops)
	}
	if len(first.Relays) != 3 {
		t.Fatalf("snapshot relays=%d, want 3", len(first.Relays))
	}
	body := []byte("hello tunnel")
	if err := initiator.SendViaTunnel(ctx, tun.ID, body); err != nil {
		t.Fatalf("SendViaTunnel: %v", err)
	}
	t.Logf("send ok: tunnel=%x path=%d state=%s relays=%d",
		tun.ID[:4], len(tun.Route.Path), first.State, len(first.Relays))
}
