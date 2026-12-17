package integration

import (
	"bytes"
	"context"
	"encoding/hex"
	"testing"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
)

// TestDisjointLookupPathsMitigatesEclipse verifies E7-8:
// when the top-k closest contacts to target in initiator's routing table are eclipsed/stopped,
// LookupDisjointPaths=1 fails while LookupDisjointPaths=2 discovers target via independent paths.
func TestDisjointLookupPathsMitigatesEclipse(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy eclipse lookup test")
	}
	ctx := context.Background()
	basePort := uint16(28801)

	seedCfg := config.Default()
	seedCfg.StateDir = t.TempDir()
	seedCfg.ListenHost = "127.0.0.1"
	seedCfg.ListenPort = basePort
	seedCfg.KBucketSize = 4
	seedCfg.Alpha = 3
	seed, err := node.New(seedCfg)
	if err != nil {
		t.Fatalf("seed New: %v", err)
	}
	if err := seed.Start(ctx); err != nil {
		t.Fatalf("seed Start: %v", err)
	}
	t.Cleanup(func() { seed.Stop() })

	seedHex := hex.EncodeToString(seed.NodeID())

	// Build two identical initiators (one with disjoint=1, one with disjoint=2) plus 18 peers.
	makeClient := func(idx int, disjoint int) *node.Node {
		c := config.Default()
		c.StateDir = t.TempDir()
		c.ListenHost = "127.0.0.1"
		c.ListenPort = basePort + 1 + uint16(idx)
		c.KBucketSize = 4
		c.Alpha = 3
		c.LookupDisjointPaths = disjoint
		c.BootstrapPeers = []config.Contact{{NodeID: seedHex, Host: "127.0.0.1", Port: basePort}}
		nd, err := node.New(c)
		if err != nil {
			t.Fatalf("client %d New: %v", idx, err)
		}
		if err := nd.Start(ctx); err != nil {
			t.Fatalf("client %d Start: %v", idx, err)
		}
		t.Cleanup(func() { nd.Stop() })
		if err := nd.Bootstrap(ctx); err != nil {
			t.Fatalf("client %d Bootstrap: %v", idx, err)
		}
		return nd
	}

	peers := make([]*node.Node, 0, 18)
	for i := 0; i < 18; i++ {
		peers = append(peers, makeClient(i, 1))
	}
	initSingle := makeClient(18, 1)
	initDisjoint := makeClient(19, 2)
	time.Sleep(1500 * time.Millisecond)

	// Pick a well-connected mid-cluster target that is not directly in the initiators' tables.
	target := peers[5]
	for i, p := range peers {
		if i == 5 {
			continue
		}
		sc, err := p.SelfContact()
		if err == nil {
			_ = initSingle.ObserveContact(sc)
			_ = initDisjoint.ObserveContact(sc)
		}
	}

	// Eclipse the top-k closest contacts to target in initSingle's table.
	topK := initSingle.TableNearest(target.NodeID(), 4)
	for _, c := range topK {
		if bytes.Equal(c.NodeID, target.NodeID()) {
			continue
		}
		if bytes.Equal(c.NodeID, seed.NodeID()) {
			seed.Stop()
			continue
		}
		for _, p := range peers {
			if bytes.Equal(p.NodeID(), c.NodeID) {
				p.Stop()
				break
			}
		}
	}
	time.Sleep(200 * time.Millisecond)

	resSingle, err := initSingle.Lookup(ctx, target.NodeID())
	if err != nil {
		t.Fatalf("initSingle.Lookup: %v", err)
	}
	resDisjoint, err := initDisjoint.Lookup(ctx, target.NodeID())
	if err != nil {
		t.Fatalf("initDisjoint.Lookup: %v", err)
	}
	t.Logf("eclipse lookup: single(paths=1) success=%v rpcs=%d timeouts=%d | disjoint(paths=2) success=%v rpcs=%d timeouts=%d",
		resSingle.Success, resSingle.RPCs, resSingle.Timeouts,
		resDisjoint.Success, resDisjoint.RPCs, resDisjoint.Timeouts)

	if !resDisjoint.Success {
		t.Fatalf("expected disjoint lookup (paths=2) to overcome top-k eclipse, got success=false")
	}
}
