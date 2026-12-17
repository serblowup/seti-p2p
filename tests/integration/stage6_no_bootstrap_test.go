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

func TestNoBootstrapFindNodeAndFindValue(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy stage 6 no-bootstrap test")
	}
	ctx := context.Background()
	basePort := uint16(28401)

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
	clients := make([]*node.Node, 0, 19)
	for i := 0; i < 19; i++ {
		c := config.Default()
		c.StateDir = t.TempDir()
		c.ListenHost = "127.0.0.1"
		c.ListenPort = basePort + 1 + uint16(i)
		c.KBucketSize = 4
		c.Alpha = 3
		c.BootstrapPeers = []config.Contact{{NodeID: seedHex, Host: "127.0.0.1", Port: basePort}}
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
	time.Sleep(1500 * time.Millisecond)

	rec, err := clients[0].BuildSelfRecord()
	if err != nil {
		t.Fatalf("BuildSelfRecord: %v", err)
	}
	putRes, err := clients[0].Put(ctx, rec)
	if err != nil || !putRes.Success {
		t.Fatalf("Put before seed stop failed: res=%+v err=%v", putRes, err)
	}
	key, err := rec.Key()
	if err != nil {
		t.Fatalf("rec.Key: %v", err)
	}

	seed.Stop()
	time.Sleep(300 * time.Millisecond)

	findNodeChecked := false
	for i := 1; i < len(clients) && !findNodeChecked; i++ {
		for j := len(clients) - 1; j >= 1; j-- {
			if i == j {
				continue
			}
			inTable := false
			for _, b := range clients[i].TableSnapshot() {
				for _, c := range b.Contacts {
					if bytes.Equal(c.NodeID, clients[j].NodeID()) {
						inTable = true
					}
				}
			}
			if inTable {
				continue
			}
			res, err := clients[i].Lookup(ctx, clients[j].NodeID())
			if err != nil || !res.Success {
				t.Fatalf("FIND_NODE after seed stop failed: res=%+v err=%v", res, err)
			}
			findNodeChecked = true
			break
		}
	}
	if !findNodeChecked {
		t.Fatal("could not find non-adjacent pair for post-seed FIND_NODE")
	}

	got, found, err := clients[len(clients)-1].Get(ctx, key)
	if err != nil || !found || got == nil {
		t.Fatalf("FIND_VALUE after seed stop failed: found=%v err=%v", found, err)
	}
	if !bytes.Equal(got.NodeID, clients[0].NodeID()) {
		t.Fatalf("FIND_VALUE returned wrong owner")
	}
}
