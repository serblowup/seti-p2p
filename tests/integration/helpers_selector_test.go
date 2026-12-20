package integration

import (
	"context"
	"testing"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
)

func newTunnelClusterWithResults(t *testing.T, basePort uint16, nClients int, minRelays int, resultsDir string) (*node.Node, []*node.Node) {
	t.Helper()
	seedCfg := config.Default()
	seedCfg.StateDir = t.TempDir()
	seedCfg.ListenHost = "127.0.0.1"
	seedCfg.ListenPort = basePort
	seedCfg.KBucketSize = 4
	seedCfg.TunnelMinRelays = minRelays
	seedCfg.TunnelMaxHops = 5
	seedCfg.TunnelSubnetDiversity = false
	seedCfg.ResultsDir = resultsDir
	seedCfg.TunnelExperiment = true
	seedCfg.NetworkSize = nClients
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
		c.ResultsDir = resultsDir
		c.TunnelExperiment = true
		c.NetworkSize = nClients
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

func contextWithTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}
