package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
	"seti-p2p/internal/routing"
)

// runSybilEclipseExperiment evaluates E7-8 defenses (subnet quota + disjoint lookup paths)
// comparing defense=off vs defense=on under identical Sybil and Eclipse attack scenarios.
func runSybilEclipseExperiment(n, k, alpha, lookupTrials int, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if lookupTrials < 10 {
		lookupTrials = 30
	}

	cfgOff := config.Default()
	cfgOff.KBucketSize = k
	cfgOff.Alpha = alpha
	cfgOff.NetworkSize = n
	cfgOff.SybilMaxPerSubnet = 0
	cfgOff.LookupDisjointPaths = 1
	if err := writeJSON(filepath.Join(outDir, "config-off.json"), cfgOff); err != nil {
		return err
	}
	cfgOn := cfgOff
	cfgOn.SybilMaxPerSubnet = 1
	cfgOn.LookupDisjointPaths = 2
	if err := writeJSON(filepath.Join(outDir, "config-on.json"), cfgOn); err != nil {
		return err
	}

	// Scenario A: Sybil bucket capture (20 trials, 20 Sybil contacts from 10.10.1.0/24).
	sybilFile, err := os.Create(filepath.Join(outDir, "sybil-bucket.csv"))
	if err != nil {
		return err
	}
	defer sybilFile.Close()
	sw := csv.NewWriter(sybilFile)
	_ = sw.Write([]string{"mode", "trial", "k", "max_per_subnet", "attacker_slots", "honest_slots", "capture_pct"})

	genBucketID := func(local []byte, bitIdx int) []byte {
		id := make([]byte, 32)
		_, _ = rand.Read(id)
		copy(id, local)
		bytePos := bitIdx / 8
		bitPos := 7 - (bitIdx % 8)
		id[bytePos] ^= 1 << bitPos
		for i := bytePos + 1; i < 32; i++ {
			var b [1]byte
			_, _ = rand.Read(b[:])
			id[i] = b[0]
		}
		return id
	}

	var offCapSum, onCapSum float64
	const sybilTrials = 20
	for _, quota := range []int{0, 1} {
		mode := "off"
		if quota > 0 {
			mode = "on"
		}
		for tr := 1; tr <= sybilTrials; tr++ {
			local := make([]byte, 32)
			_, _ = rand.Read(local)
			rt := routing.NewRoutingTable(local, k)
			rt.SetMaxPerSubnet(quota)
			for i := 1; i <= 20; i++ {
				_, _, _, _, _ = rt.Observe(routing.Contact{
					NodeID: genBucketID(local, 8),
					Host:   fmt.Sprintf("10.10.1.%d", i),
					Port:   uint16(9000 + i),
				})
			}
			for i := 1; i <= k; i++ {
				_, _, _, _, _ = rt.Observe(routing.Contact{
					NodeID: genBucketID(local, 8),
					Host:   fmt.Sprintf("10.20.%d.1", i),
					Port:   uint16(9100 + i),
				})
			}
			att, hon := 0, 0
			for _, b := range rt.Snapshot() {
				for _, c := range b.Contacts {
					if routing.SubnetOfHost(c.Host) == "10.10.1.0/24" {
						att++
					} else {
						hon++
					}
				}
			}
			capPct := float64(att) / float64(k) * 100.0
			if quota == 0 {
				offCapSum += capPct
			} else {
				onCapSum += capPct
			}
			_ = sw.Write([]string{
				mode, strconv.Itoa(tr), strconv.Itoa(k), strconv.Itoa(quota),
				strconv.Itoa(att), strconv.Itoa(hon), fmt.Sprintf("%.1f", capPct),
			})
		}
	}
	sw.Flush()

	// Scenario B: Eclipse lookup resistance (lookupTrials per mode on N=20, K=4).
	eclFile, err := os.Create(filepath.Join(outDir, "eclipse-lookup.csv"))
	if err != nil {
		return err
	}
	defer eclFile.Close()
	ew := csv.NewWriter(eclFile)
	_ = ew.Write([]string{"mode", "trial", "disjoint_paths", "success", "rpcs", "iters", "timeouts", "duration_ms"})

	runEclipseBatch := func(disjoint int) (int, []float64, error) {
		mode := "off"
		if disjoint >= 2 {
			mode = "on"
		}
		okCount := 0
		var durs []float64

		// Run 6 fresh eclipsed clusters x 5 lookups each = 30 trials per mode.
		clusters := 6
		perCluster := lookupTrials / clusters
		if perCluster < 1 {
			perCluster = 1
		}
		trialIdx := 0
		for cl := 0; cl < clusters && trialIdx < lookupTrials; cl++ {
			tmpRoot, err := os.MkdirTemp("", "seti-eclipse-*")
			if err != nil {
				return okCount, durs, err
			}
			var all []*node.Node
			cleanup := func() {
				for i := len(all) - 1; i >= 0; i-- {
					if all[i] != nil {
						all[i].Stop()
					}
				}
				_ = os.RemoveAll(tmpRoot)
			}

			ctx := context.Background()
			seedPort, err := allocFreePort()
			if err != nil {
				cleanup()
				return okCount, durs, err
			}
			seedCfg := config.Default()
			seedCfg.StateDir = filepath.Join(tmpRoot, "seed")
			seedCfg.ListenHost = "127.0.0.1"
			seedCfg.ListenPort = seedPort
			seedCfg.KBucketSize = k
			seedCfg.Alpha = alpha
			seed, err := node.New(seedCfg)
			if err != nil {
				cleanup()
				return okCount, durs, err
			}
			if err := seed.Start(ctx); err != nil {
				cleanup()
				return okCount, durs, err
			}
			all = append(all, seed)
			seedHex := hex.EncodeToString(seed.NodeID())

			peers := make([]*node.Node, 0, n-1)
			for i := 0; i < n-1; i++ {
				p, err := allocFreePort()
				if err != nil {
					cleanup()
					return okCount, durs, err
				}
				c := config.Default()
				c.StateDir = filepath.Join(tmpRoot, fmt.Sprintf("node-%02d", i+1))
				c.ListenHost = "127.0.0.1"
				c.ListenPort = p
				c.KBucketSize = k
				c.Alpha = alpha
				if i == 0 {
					c.LookupDisjointPaths = disjoint
				}
				c.BootstrapPeers = []config.Contact{{NodeID: seedHex, Host: "127.0.0.1", Port: seedPort}}
				nd, err := node.New(c)
				if err != nil {
					cleanup()
					return okCount, durs, err
				}
				if err := nd.Start(ctx); err != nil {
					cleanup()
					return okCount, durs, err
				}
				all = append(all, nd)
				if err := nd.Bootstrap(ctx); err != nil {
					cleanup()
					return okCount, durs, err
				}
				peers = append(peers, nd)
			}
			time.Sleep(800 * time.Millisecond)

			initiator := peers[0]
			// Ensure initiator knows enough peers to form disjoint subsets.
			for _, p := range peers[1 : len(peers)-perCluster] {
				if sc, err := p.SelfContact(); err == nil {
					_ = initiator.ObserveContact(sc)
				}
			}

			// Pick targets at the tail and eclipse the top-k closest contacts to the first target.
			targets := peers[len(peers)-perCluster:]
			topK := initiator.TableNearest(targets[0].NodeID(), k)
			stopped := make(map[string]bool)
			for _, c := range topK {
				isTarget := false
				for _, tgt := range targets {
					if bytes.Equal(c.NodeID, tgt.NodeID()) {
						isTarget = true
					}
				}
				if isTarget {
					continue
				}
				if bytes.Equal(c.NodeID, seed.NodeID()) {
					seed.Stop()
					stopped[string(seed.NodeID())] = true
					continue
				}
				for _, p := range peers[1:] {
					if bytes.Equal(p.NodeID(), c.NodeID) {
						p.Stop()
						stopped[string(p.NodeID())] = true
						break
					}
				}
			}
			time.Sleep(150 * time.Millisecond)

			for _, tgt := range targets {
				if trialIdx >= lookupTrials {
					break
				}
				trialIdx++
				t0 := time.Now()
				res, lerr := initiator.Lookup(ctx, tgt.NodeID())
				dur := time.Since(t0).Milliseconds()
				ok := lerr == nil && res.Success
				if ok {
					okCount++
				}
				durs = append(durs, float64(dur))
				_ = ew.Write([]string{
					mode, strconv.Itoa(trialIdx), strconv.Itoa(disjoint),
					strconv.FormatBool(ok), strconv.Itoa(res.RPCs),
					strconv.Itoa(res.Iterations), strconv.Itoa(res.Timeouts),
					strconv.FormatInt(dur, 10),
				})
				ew.Flush()
			}
			cleanup()
		}
		return okCount, durs, nil
	}

	offOK, offDurs, err := runEclipseBatch(1)
	if err != nil {
		return err
	}
	onOK, onDurs, err := runEclipseBatch(2)
	if err != nil {
		return err
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("stage=7 E7-8 Sybil/Eclipse defense comparison (N=%d, K=%d, alpha=%d)\n\n", n, k, alpha))
	sb.WriteString("Scenario A: Sybil bucket capture (20 trials, 20 Sybil nodes from 10.10.1.0/24)\n")
	sb.WriteString(fmt.Sprintf("  defense=off (max_per_subnet=0): avg_attacker_capture=%.1f%%\n", offCapSum/float64(sybilTrials)))
	sb.WriteString(fmt.Sprintf("  defense=on  (max_per_subnet=1): avg_attacker_capture=%.1f%%\n\n", onCapSum/float64(sybilTrials)))
	sb.WriteString(fmt.Sprintf("Scenario B: Eclipse lookup resistance (%d trials per mode, top-k contacts eclipsed)\n", lookupTrials))
	sb.WriteString(fmt.Sprintf("  defense=off (disjoint_paths=1): success=%d/%d (%.1f%%) dur_med=%.1fms dur_mean=%.1fms\n",
		offOK, lookupTrials, float64(offOK)/float64(lookupTrials)*100.0, percentile(offDurs, 50), sliceMean(offDurs)))
	sb.WriteString(fmt.Sprintf("  defense=on  (disjoint_paths=2): success=%d/%d (%.1f%%) dur_med=%.1fms dur_mean=%.1fms\n",
		onOK, lookupTrials, float64(onOK)/float64(lookupTrials)*100.0, percentile(onDurs, 50), sliceMean(onDurs)))

	if err := os.WriteFile(filepath.Join(outDir, "summary.txt"), []byte(sb.String()), 0o644); err != nil {
		return err
	}
	fmt.Print(sb.String())
	return nil
}
