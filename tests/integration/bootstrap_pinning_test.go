package integration

import (
	"context"
	"encoding/hex"
	"testing"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
)

func TestBootstrapPinnedNodeID(t *testing.T) {
	ctx := context.Background()

	seedCfg := config.Default()
	seedCfg.StateDir = t.TempDir()
	seedCfg.ListenHost = "127.0.0.1"
	seedCfg.ListenPort = 27951
	seed, err := node.New(seedCfg)
	if err != nil {
		t.Fatalf("seed New: %v", err)
	}
	if err := seed.Start(ctx); err != nil {
		t.Fatalf("seed Start: %v", err)
	}
	t.Cleanup(func() { seed.Stop() })

	seedHex := hex.EncodeToString(seed.NodeID())

	goodCfg := config.Default()
	goodCfg.StateDir = t.TempDir()
	goodCfg.ListenHost = "127.0.0.1"
	goodCfg.ListenPort = 27952
	goodCfg.BootstrapPeers = []config.Contact{
		{NodeID: seedHex, Host: "127.0.0.1", Port: seedCfg.ListenPort},
	}
	goodNode, err := node.New(goodCfg)
	if err != nil {
		t.Fatalf("goodNode New: %v", err)
	}
	if err := goodNode.Start(ctx); err != nil {
		t.Fatalf("goodNode Start: %v", err)
	}
	t.Cleanup(func() { goodNode.Stop() })

	if err := goodNode.Bootstrap(ctx); err != nil {
		t.Fatalf("Bootstrap with matching pinned NodeID failed: %v", err)
	}

	wrongID := append([]byte(nil), seed.NodeID()...)
	wrongID[0] ^= 0xFF
	badCfg := config.Default()
	badCfg.StateDir = t.TempDir()
	badCfg.ListenHost = "127.0.0.1"
	badCfg.ListenPort = 27953
	badCfg.BootstrapPeers = []config.Contact{
		{NodeID: hex.EncodeToString(wrongID), Host: "127.0.0.1", Port: seedCfg.ListenPort},
	}
	badNode, err := node.New(badCfg)
	if err != nil {
		t.Fatalf("badNode New: %v", err)
	}
	if err := badNode.Start(ctx); err != nil {
		t.Fatalf("badNode Start: %v", err)
	}
	t.Cleanup(func() { badNode.Stop() })

	if err := badNode.Bootstrap(ctx); err == nil {
		t.Fatal("expected Bootstrap with mismatched pinned NodeID to fail, got nil")
	}
}
