package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSendFileE2EMultipleSizes verifies E7-4 end-to-end file transfer over a
// 3-relay tunnel with E2E encryption across 1 KiB, 64 KiB, and 256 KiB payloads.
func TestSendFileE2EMultipleSizes(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy file transfer test")
	}
	_, clients := newTunnelCluster(t, 28601, 20, 3)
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

	sizes := []struct {
		name string
		size int
	}{
		{"small_1k.bin", 1024},
		{"medium_64k.bin", 64 * 1024},
		{"large_256k.bin", 256 * 1024},
	}

	for _, tc := range sizes {
		data := make([]byte, tc.size)
		if _, err := rand.Read(data); err != nil {
			t.Fatal(err)
		}
		res, err := initiator.SendFileVia(ctx, tun.ID, tc.name, data)
		if err != nil {
			t.Fatalf("SendFileVia(%s): %v", tc.name, err)
		}
		if res.Status != "delivered" || !res.SHA256OK {
			t.Fatalf("SendFileVia(%s) bad result: %+v", tc.name, res)
		}

		savedPath := filepath.Join(destination.FileReceiveDir(), tc.name)
		got, err := os.ReadFile(savedPath)
		if err != nil {
			t.Fatalf("read received file %s: %v", savedPath, err)
		}
		wantSum := sha256.Sum256(data)
		gotSum := sha256.Sum256(got)
		if !bytes.Equal(wantSum[:], gotSum[:]) {
			t.Fatalf("SHA-256 mismatch for %s", tc.name)
		}
		t.Logf("file %s: size=%d chunks=%d dur=%dms goodput=%.1f KiB/s overhead=%.2f",
			tc.name, res.FileSize, res.Chunks, res.DurationMs, res.GoodputKBps, res.OverheadRatio)
	}
}
