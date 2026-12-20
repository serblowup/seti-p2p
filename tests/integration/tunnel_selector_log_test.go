package integration

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSelectorLogWritten(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy selector-log test")
	}
	resultsDir := os.Getenv("SETI_RESULTS_DIR")
	if resultsDir == "" {
		resultsDir = t.TempDir()
	}
	seed, clients := newTunnelClusterWithResults(t, 27701, 20, 3, resultsDir)
	initiator := clients[0]
	destination := clients[19]
	destContact, err := destination.SelfContact()
	if err != nil {
		t.Fatalf("dest SelfContact: %v", err)
	}
	_ = seed
	useRating := os.Getenv("SETI_TUNNEL_RELAY_RATING_ENABLED") == "true"
	ctx, cancel := contextWithTimeout(60 * time.Second)
	defer cancel()
	if _, _, err := initiator.BuildTunnel(ctx, destContact, useRating, false); err != nil {
		t.Fatalf("BuildTunnel: %v", err)
	}
	path := filepath.Join(resultsDir, "5", "selector-log.jsonl")
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		t.Fatalf("empty selector-log.jsonl")
	}
	var rec map[string]any
	if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
		t.Fatalf("decode: %v", err)
	}
	wantMode := "random"
	if useRating {
		wantMode = "rating"
	}
	if rec["mode"] != wantMode {
		t.Fatalf("mode=%v, want %q", rec["mode"], wantMode)
	}
	if rec["tunnel_id"] == "" || rec["tunnel_id"] == nil {
		t.Fatalf("tunnel_id missing")
	}
	if _, ok := rec["accepted"]; !ok {
		t.Fatalf("accepted missing")
	}
	if _, ok := rec["rejected"]; !ok {
		t.Fatalf("rejected missing")
	}
}
