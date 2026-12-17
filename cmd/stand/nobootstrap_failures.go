package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
)

type rawEvent struct {
	TimestampMs int64          `json:"ts_ms"`
	Scenario    string         `json:"scenario"`
	Run         int            `json:"run"`
	Event       string         `json:"event"`
	Details     map[string]any `json:"details"`
}

func allocFreePort() (uint16, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	return port, nil
}

func startInProcessCluster(nClients int, k, alpha int, basePort uint16, minRelays int) (*node.Node, []*node.Node, func(), error) {
	_ = basePort
	tmpRoot, err := os.MkdirTemp("", "seti-stage6-cluster-*")
	if err != nil {
		return nil, nil, nil, err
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
		return nil, nil, nil, err
	}
	seedCfg := config.Default()
	seedCfg.StateDir = filepath.Join(tmpRoot, "seed")
	seedCfg.ListenHost = "127.0.0.1"
	seedCfg.ListenPort = seedPort
	seedCfg.KBucketSize = k
	seedCfg.Alpha = alpha
	seedCfg.TunnelMinRelays = minRelays
	seedCfg.TunnelMaxHops = 5
	seedCfg.TunnelSubnetDiversity = false
	seedCfg.NetworkSize = nClients + 1

	seed, err := node.New(seedCfg)
	if err != nil {
		cleanup()
		return nil, nil, nil, err
	}
	if err := seed.Start(ctx); err != nil {
		cleanup()
		return nil, nil, nil, err
	}
	all = append(all, seed)
	seedHex := hex.EncodeToString(seed.NodeID())

	clients := make([]*node.Node, 0, nClients)
	for i := 0; i < nClients; i++ {
		p, err := allocFreePort()
		if err != nil {
			cleanup()
			return nil, nil, nil, err
		}
		c := config.Default()
		c.StateDir = filepath.Join(tmpRoot, fmt.Sprintf("node-%02d", i+1))
		c.ListenHost = "127.0.0.1"
		c.ListenPort = p
		c.KBucketSize = k
		c.Alpha = alpha
		c.TunnelMinRelays = minRelays
		c.TunnelMaxHops = 5
		c.TunnelSubnetDiversity = false
		c.NetworkSize = nClients + 1
		c.BootstrapPeers = []config.Contact{{NodeID: seedHex, Host: "127.0.0.1", Port: seedPort}}

		nd, err := node.New(c)
		if err != nil {
			cleanup()
			return nil, nil, nil, err
		}
		if err := nd.Start(ctx); err != nil {
			cleanup()
			return nil, nil, nil, err
		}
		all = append(all, nd)
		if err := nd.Bootstrap(ctx); err != nil {
			cleanup()
			return nil, nil, nil, fmt.Errorf("client %d bootstrap: %w", i, err)
		}
		clients = append(clients, nd)
	}
	time.Sleep(1500 * time.Millisecond)
	return seed, clients, cleanup, nil
}

func tableContains(nd *node.Node, targetID []byte) bool {
	for _, b := range nd.TableSnapshot() {
		for _, c := range b.Contacts {
			if bytes.Equal(c.NodeID, targetID) {
				return true
			}
		}
	}
	return false
}

func runNoBootstrap(n, k, alpha, basePort int, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	evFile, err := os.Create(filepath.Join(outDir, "events.jsonl"))
	if err != nil {
		return err
	}
	defer evFile.Close()
	evEnc := json.NewEncoder(evFile)
	emit := func(run int, ev string, details map[string]any) {
		_ = evEnc.Encode(rawEvent{
			TimestampMs: time.Now().UnixMilli(),
			Scenario:    "no_bootstrap",
			Run:         run,
			Event:       ev,
			Details:     details,
		})
	}

	csvFile, err := os.Create(filepath.Join(outDir, "no-bootstrap.csv"))
	if err != nil {
		return err
	}
	defer csvFile.Close()
	cw := csv.NewWriter(csvFile)
	_ = cw.Write([]string{"op_index", "operation", "initiator", "target_or_key", "success", "rpcs", "iters", "duration_ms"})

	seed, clients, cleanup, err := startInProcessCluster(n-1, k, alpha, uint16(basePort), 3)
	if err != nil {
		return err
	}
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	type published struct {
		ownerIdx int
		key      []byte
	}
	var pubKeys []published
	for idx := 0; idx < 5 && idx < len(clients); idx++ {
		rec, err := clients[idx].BuildSelfRecord()
		if err != nil {
			return err
		}
		putRes, err := clients[idx].Put(ctx, rec)
		if err != nil {
			return err
		}
		key, _ := rec.Key()
		pubKeys = append(pubKeys, published{ownerIdx: idx, key: key})
		emit(0, "record_published", map[string]any{
			"owner":    hex.EncodeToString(clients[idx].NodeID()[:4]),
			"key":      hex.EncodeToString(key[:4]),
			"acks":     putRes.Acks,
			"replicas": putRes.Replicas,
		})
	}

	seedID := hex.EncodeToString(seed.NodeID()[:4])
	seed.Stop()
	time.Sleep(300 * time.Millisecond)
	emit(0, "seed_stopped", map[string]any{"seed_id": seedID})

	opIdx := 0
	fnOK, fnTotal := 0, 0
	for i := 0; i < len(clients) && fnTotal < 10; i++ {
		for j := len(clients) - 1; j >= 0 && fnTotal < 10; j-- {
			if i == j {
				continue
			}
			if tableContains(clients[i], clients[j].NodeID()) {
				continue
			}
			fnTotal++
			opIdx++
			t0 := time.Now()
			res, err := clients[i].Lookup(ctx, clients[j].NodeID())
			dur := time.Since(t0).Milliseconds()
			ok := err == nil && res.Success
			if ok {
				fnOK++
			}
			_ = cw.Write([]string{
				strconv.Itoa(opIdx), "FIND_NODE",
				hex.EncodeToString(clients[i].NodeID()[:4]),
				hex.EncodeToString(clients[j].NodeID()[:4]),
				strconv.FormatBool(ok),
				strconv.Itoa(res.RPCs),
				strconv.Itoa(res.Iterations),
				strconv.FormatInt(dur, 10),
			})
			emit(fnTotal, "find_node_after_seed_stop", map[string]any{
				"initiator": hex.EncodeToString(clients[i].NodeID()[:4]),
				"target":    hex.EncodeToString(clients[j].NodeID()[:4]),
				"success":   ok,
				"rpcs":      res.RPCs,
				"iters":     res.Iterations,
				"dur_ms":    dur,
			})
			break
		}
	}

	fvOK, fvTotal := 0, 0
	for _, p := range pubKeys {
		for rOff := 1; rOff <= 2; rOff++ {
			readerIdx := (p.ownerIdx + 5 + rOff) % len(clients)
			if readerIdx == p.ownerIdx {
				readerIdx = (readerIdx + 1) % len(clients)
			}
			fvTotal++
			opIdx++
			t0 := time.Now()
			rec, found, err := clients[readerIdx].Get(ctx, p.key)
			dur := time.Since(t0).Milliseconds()
			ok := err == nil && found && rec != nil
			if ok {
				fvOK++
			}
			_ = cw.Write([]string{
				strconv.Itoa(opIdx), "FIND_VALUE",
				hex.EncodeToString(clients[readerIdx].NodeID()[:4]),
				hex.EncodeToString(p.key[:4]),
				strconv.FormatBool(ok),
				"0", "0",
				strconv.FormatInt(dur, 10),
			})
			emit(fvTotal, "find_value_after_seed_stop", map[string]any{
				"reader":  hex.EncodeToString(clients[readerIdx].NodeID()[:4]),
				"key":     hex.EncodeToString(p.key[:4]),
				"success": ok,
				"dur_ms":  dur,
			})
		}
	}
	cw.Flush()

	summary := fmt.Sprintf(
		"no-bootstrap (N=%d, K=%d, alpha=%d, seed=%s stopped)\n"+
			"FIND_NODE:  %d/%d successful\n"+
			"FIND_VALUE: %d/%d successful\n"+
			"artifacts: %s\n",
		n, k, alpha, seedID, fnOK, fnTotal, fvOK, fvTotal, outDir,
	)
	if err := os.WriteFile(filepath.Join(outDir, "no-bootstrap.txt"), []byte(summary), 0o644); err != nil {
		return err
	}
	fmt.Print(summary)
	return nil
}

func runFailures(n, k, alpha, basePort, reps int, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	evFile, err := os.Create(filepath.Join(outDir, "events.jsonl"))
	if err != nil {
		return err
	}
	defer evFile.Close()
	evEnc := json.NewEncoder(evFile)
	emit := func(scenario string, run int, ev string, details map[string]any) {
		_ = evEnc.Encode(rawEvent{
			TimestampMs: time.Now().UnixMilli(),
			Scenario:    scenario,
			Run:         run,
			Event:       ev,
			Details:     details,
		})
	}

	kOK, kDurs, err := runKeeperFailures(n, k, alpha, basePort, reps, outDir, emit)
	if err != nil {
		return err
	}
	lOK, lDurs, err := runLookupCandidateFailures(n, k, alpha, basePort+400, reps, outDir, emit)
	if err != nil {
		return err
	}
	rOK, rDurs, err := runRelayFailures(n, k, alpha, basePort+800, reps, outDir, emit)
	if err != nil {
		return err
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("stage=6 failures (N=%d, K=%d, alpha=%d, reps=%d)\n", n, k, alpha, reps))
	sb.WriteString(fmt.Sprintf("keeper_failure:           %d/%d success (median=%.1fms mean=%.1fms)\n", kOK, reps, percentile(kDurs, 50), sliceMean(kDurs)))
	sb.WriteString(fmt.Sprintf("lookup_candidate_failure: %d/%d success (median=%.1fms mean=%.1fms)\n", lOK, reps, percentile(lDurs, 50), sliceMean(lDurs)))
	sb.WriteString(fmt.Sprintf("relay_failure:            %d/%d success (median=%.1fms mean=%.1fms)\n", rOK, reps, percentile(rDurs, 50), sliceMean(rDurs)))
	sb.WriteString(fmt.Sprintf("artifacts: %s\n", outDir))

	if err := os.WriteFile(filepath.Join(outDir, "failures-summary.txt"), []byte(sb.String()), 0o644); err != nil {
		return err
	}
	fmt.Print(sb.String())
	return nil
}

func runKeeperFailures(n, k, alpha, basePort, reps int, outDir string, emit func(string, int, string, map[string]any)) (int, []float64, error) {
	f, err := os.Create(filepath.Join(outDir, "keeper-failure.csv"))
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"run", "key", "killed_keeper", "reader", "acks_before", "success", "duration_ms"})

	okCount := 0
	var durs []float64
	for r := 1; r <= reps; r++ {
		seed, clients, cleanup, err := startInProcessCluster(n-1, k, alpha, uint16(basePort+(r-1)*(n+5)), 3)
		if err != nil {
			return okCount, durs, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		owner := clients[0]
		rec, err := owner.BuildSelfRecord()
		if err != nil {
			cancel()
			cleanup()
			return okCount, durs, err
		}
		putRes, err := owner.Put(ctx, rec)
		if err != nil {
			cancel()
			cleanup()
			return okCount, durs, err
		}
		key, _ := rec.Key()

		var victim *node.Node
		var victimID []byte
		for _, st := range putRes.StoredAt {
			if bytes.Equal(st.NodeID, owner.NodeID()) {
				continue
			}
			if bytes.Equal(st.NodeID, seed.NodeID()) {
				victim = seed
				victimID = seed.NodeID()
				break
			}
			for _, c := range clients {
				if bytes.Equal(c.NodeID(), st.NodeID) {
					victim = c
					victimID = c.NodeID()
					break
				}
			}
			if victim != nil {
				break
			}
		}

		var reader *node.Node
		for _, c := range clients[1:] {
			if victim != nil && bytes.Equal(c.NodeID(), victim.NodeID()) {
				continue
			}
			isHolder := false
			for _, st := range putRes.StoredAt {
				if bytes.Equal(st.NodeID, c.NodeID()) {
					isHolder = true
					break
				}
			}
			if !isHolder {
				reader = c
				break
			}
		}
		if reader == nil {
			reader = clients[len(clients)-1]
		}

		if victim != nil {
			victim.Stop()
			time.Sleep(200 * time.Millisecond)
			emit("keeper_failure", r, "keeper_stopped", map[string]any{
				"key":    hex.EncodeToString(key[:4]),
				"keeper": hex.EncodeToString(victimID[:4]),
			})
		}

		t0 := time.Now()
		got, found, gerr := reader.Get(ctx, key)
		dur := time.Since(t0).Milliseconds()
		ok := gerr == nil && found && got != nil
		if ok {
			okCount++
		}
		durs = append(durs, float64(dur))
		vHex := "none"
		if len(victimID) >= 4 {
			vHex = hex.EncodeToString(victimID[:4])
		}
		_ = w.Write([]string{
			strconv.Itoa(r),
			hex.EncodeToString(key[:4]),
			vHex,
			hex.EncodeToString(reader.NodeID()[:4]),
			strconv.Itoa(putRes.Acks),
			strconv.FormatBool(ok),
			strconv.FormatInt(dur, 10),
		})
		w.Flush()
		emit("keeper_failure", r, "find_value_done", map[string]any{
			"success": ok,
			"dur_ms":  dur,
		})
		cancel()
		cleanup()
	}
	return okCount, durs, nil
}

func runLookupCandidateFailures(n, k, alpha, basePort, reps int, outDir string, emit func(string, int, string, map[string]any)) (int, []float64, error) {
	f, err := os.Create(filepath.Join(outDir, "lookup-candidate-failure.csv"))
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"run", "initiator", "target", "killed_candidate", "timeouts", "rpcs", "iters", "success", "duration_ms"})

	okCount := 0
	var durs []float64
	for r := 1; r <= reps; r++ {
		seed, clients, cleanup, err := startInProcessCluster(n-1, k, alpha, uint16(basePort+(r-1)*(n+5)), 3)
		if err != nil {
			return okCount, durs, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)

		var initiator, target, victim *node.Node
		for i := 0; i < len(clients) && victim == nil; i++ {
			for j := len(clients) - 1; j >= 0 && victim == nil; j-- {
				if i == j || tableContains(clients[i], clients[j].NodeID()) {
					continue
				}
				nearest := clients[i].TableNearest(clients[j].NodeID(), k)
				if len(nearest) < 2 {
					continue
				}
				candID := nearest[0].NodeID
				if bytes.Equal(candID, seed.NodeID()) {
					victim = seed
				} else {
					for _, c := range clients {
						if bytes.Equal(c.NodeID(), candID) {
							victim = c
							break
						}
					}
				}
				if victim != nil && !bytes.Equal(victim.NodeID(), clients[j].NodeID()) {
					initiator = clients[i]
					target = clients[j]
				} else {
					victim = nil
				}
			}
		}

		if victim == nil {
			cancel()
			cleanup()
			return okCount, durs, fmt.Errorf("run %d: could not find lookup candidate to kill", r)
		}

		victim.Stop()
		time.Sleep(200 * time.Millisecond)
		emit("lookup_candidate_failure", r, "candidate_stopped", map[string]any{
			"initiator": hex.EncodeToString(initiator.NodeID()[:4]),
			"target":    hex.EncodeToString(target.NodeID()[:4]),
			"candidate": hex.EncodeToString(victim.NodeID()[:4]),
		})

		t0 := time.Now()
		res, lerr := initiator.Lookup(ctx, target.NodeID())
		dur := time.Since(t0).Milliseconds()
		ok := lerr == nil && res.Success && res.Timeouts >= 1
		if ok {
			okCount++
		}
		durs = append(durs, float64(dur))
		_ = w.Write([]string{
			strconv.Itoa(r),
			hex.EncodeToString(initiator.NodeID()[:4]),
			hex.EncodeToString(target.NodeID()[:4]),
			hex.EncodeToString(victim.NodeID()[:4]),
			strconv.Itoa(res.Timeouts),
			strconv.Itoa(res.RPCs),
			strconv.Itoa(res.Iterations),
			strconv.FormatBool(ok),
			strconv.FormatInt(dur, 10),
		})
		w.Flush()
		emit("lookup_candidate_failure", r, "lookup_done", map[string]any{
			"success":  ok,
			"timeouts": res.Timeouts,
			"rpcs":     res.RPCs,
			"iters":    res.Iterations,
			"dur_ms":   dur,
		})
		cancel()
		cleanup()
	}
	return okCount, durs, nil
}

func runRelayFailures(n, k, alpha, basePort, reps int, outDir string, emit func(string, int, string, map[string]any)) (int, []float64, error) {
	f, err := os.Create(filepath.Join(outDir, "relay-failure.csv"))
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"run", "old_tunnel", "killed_relay", "new_tunnel", "recovered", "direct_fallback", "delivered", "recovery_ms"})

	okCount := 0
	var durs []float64
	for r := 1; r <= reps; r++ {
		seed, clients, cleanup, err := startInProcessCluster(n, k, alpha, uint16(basePort+(r-1)*(n+5)), 3)
		if err != nil {
			return okCount, durs, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)

		initiator := clients[0]
		destination := clients[len(clients)-1]
		destContact, err := destination.SelfContact()
		if err != nil {
			cancel()
			cleanup()
			return okCount, durs, err
		}

		tun, _, err := initiator.BuildTunnel(ctx, destContact, false, true)
		if err != nil {
			cancel()
			cleanup()
			return okCount, durs, fmt.Errorf("run %d BuildTunnel: %w", r, err)
		}
		if _, err := initiator.SendMessageVia(ctx, tun.ID, destContact, "before-failure"); err != nil {
			cancel()
			cleanup()
			return okCount, durs, fmt.Errorf("run %d pre-failure send: %w", r, err)
		}

		failedRelay := tun.Route.Path[1]
		var failedNode *node.Node
		if bytes.Equal(seed.NodeID(), failedRelay.NodeID) {
			failedNode = seed
		} else {
			for _, c := range clients {
				if bytes.Equal(c.NodeID(), failedRelay.NodeID) {
					failedNode = c
					break
				}
			}
		}
		if failedNode == nil {
			cancel()
			cleanup()
			return okCount, durs, fmt.Errorf("run %d: failed relay not found", r)
		}

		failedNode.Stop()
		time.Sleep(200 * time.Millisecond)
		emit("relay_failure", r, "relay_stopped", map[string]any{
			"old_tunnel": hex.EncodeToString(tun.ID[:4]),
			"relay":      hex.EncodeToString(failedRelay.NodeID[:4]),
		})

		t0 := time.Now()
		rec2, serr := initiator.SendMessageVia(ctx, tun.ID, destContact, "after-failure")
		recMs := time.Since(t0).Milliseconds()
		ok := serr == nil && rec2.Status == "delivered" && rec2.Recovered && !rec2.DirectFallback && rec2.TunnelID != tun.ID
		if ok {
			okCount++
		}
		durs = append(durs, float64(recMs))
		newTun := ""
		if serr == nil {
			newTun = hex.EncodeToString(rec2.TunnelID[:4])
		}
		_ = w.Write([]string{
			strconv.Itoa(r),
			hex.EncodeToString(tun.ID[:4]),
			hex.EncodeToString(failedRelay.NodeID[:4]),
			newTun,
			strconv.FormatBool(serr == nil && rec2.Recovered),
			strconv.FormatBool(serr == nil && rec2.DirectFallback),
			strconv.FormatBool(ok),
			strconv.FormatInt(recMs, 10),
		})
		w.Flush()
		emit("relay_failure", r, "tunnel_recovered", map[string]any{
			"new_tunnel":  newTun,
			"recovered":   ok,
			"recovery_ms": recMs,
		})
		cancel()
		cleanup()
	}
	return okCount, durs, nil
}
