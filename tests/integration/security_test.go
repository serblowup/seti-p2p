package integration

import (
	"bytes"
	"context"
	"testing"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
)

func newSecureCluster(t *testing.T, basePort uint16, nClients int) (*node.Node, []*node.Node) {
	t.Helper()
	mk := func(port uint16, peers []config.Contact) *node.Node {
		cfg := config.Default()
		cfg.StateDir = t.TempDir()
		cfg.ListenHost = "127.0.0.1"
		cfg.ListenPort = port
		cfg.KBucketSize = 4
		cfg.BootstrapPeers = peers
		cfg.SecurityEnabled = true
		cfg.SecurityAEAD = "aes-gcm"
		cfg.SecuritySessionReplay = 1024
		nd, err := node.New(cfg)
		if err != nil {
			t.Fatalf("node.New: %v", err)
		}
		if err := nd.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		t.Cleanup(func() { nd.Stop() })
		return nd
	}
	seed := mk(basePort, nil)
	clients := make([]*node.Node, 0, nClients)
	for i := 0; i < nClients; i++ {
		c := mk(basePort+uint16(1+i), []config.Contact{{Host: "127.0.0.1", Port: basePort}})
		if err := c.Bootstrap(context.Background()); err != nil {
			t.Fatalf("Bootstrap: %v", err)
		}
		clients = append(clients, c)
	}
	time.Sleep(300 * time.Millisecond)
	return seed, clients
}

func TestSecureDHTRegression(t *testing.T) {
	_, clients := newSecureCluster(t, 26101, 5)
	c1 := clients[0]
	c2 := clients[1]

	ctx := context.Background()
	res, err := c1.Lookup(ctx, c2.NodeID())
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if !res.Success {
		t.Fatalf("lookup failed over secure channel: rpcs=%d iters=%d", res.RPCs, res.Iterations)
	}

	rec, err := c1.BuildSelfRecord()
	if err != nil {
		t.Fatalf("BuildSelfRecord: %v", err)
	}
	key, _ := rec.Key()
	if _, err := c1.Put(ctx, rec); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, ok, err := c2.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !ok {
		t.Fatal("Get returned false over secure channel")
	}
	if !bytes.Equal(got.NodeID, rec.NodeID) {
		t.Fatal("record node_id mismatch")
	}
}
