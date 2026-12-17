package main

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type lookupRecord struct {
	Run               int    `json:"run"`
	Scheme            string `json:"scheme"`
	Initiator         string `json:"initiator"`
	Target            string `json:"target"`
	TargetKnownBefore bool   `json:"target_known_before"`
	UsedIntermediate  bool   `json:"used_intermediate"`
	Success           bool   `json:"success"`
	RPCs              int    `json:"rpcs"`
	Iters             int    `json:"iters"`
	Timeouts          int    `json:"timeouts"`
	DurationMs        int64  `json:"duration_ms"`
	Closest           int    `json:"closest"`
}

type nonDegeneracyReport struct {
	Scheme                     string  `json:"scheme"`
	N                          int     `json:"n"`
	K                          int     `json:"k"`
	Alpha                      int     `json:"alpha"`
	NodesWithLessThanNMinus1   int     `json:"nodes_with_less_than_n_minus_1"`
	PctLessThanNMinus1         float64 `json:"pct_less_than_n_minus_1"`
	FullCatalogNodes           int     `json:"full_catalog_nodes"`
	NodesWithAtLeastTwoBuckets int     `json:"nodes_with_at_least_two_buckets"`
	PctAtLeastTwoBuckets       float64 `json:"pct_at_least_two_buckets"`
	AvgContacts                float64 `json:"avg_contacts"`
	AvgNonEmptyBuckets         float64 `json:"avg_nonempty_buckets"`
	ControlLookupsTotal        int     `json:"control_lookups_total"`
	ControlLookupsUnknown      int     `json:"control_lookups_unknown_target"`
	ControlLookupsIntermediate int     `json:"control_lookups_used_intermediate"`
	ControlLookupsSuccess      int     `json:"control_lookups_success"`
	CriterionNoFullCatalog     bool    `json:"criterion_no_full_catalog"`
	CriterionLessThan80Pct     bool    `json:"criterion_lt_n_minus_1_80pct"`
	CriterionBuckets80Pct      bool    `json:"criterion_buckets_ge_2_80pct"`
	CriterionControl30Unknown  bool    `json:"criterion_30_unknown_lookups"`
	CriterionAllIntermediate   bool    `json:"criterion_all_used_intermediate"`
	Verdict                    string  `json:"verdict"`
}

type schemeComparisonRow struct {
	Scheme               string  `json:"scheme"`
	N                    int     `json:"n"`
	K                    int     `json:"k"`
	Alpha                int     `json:"alpha"`
	ConvergenceRuns      int     `json:"convergence_runs"`
	ConvergenceConverged int     `json:"convergence_converged"`
	ConvergenceMedianMs  float64 `json:"convergence_median_ms"`
	AvgContacts          float64 `json:"avg_contacts"`
	AvgNonEmptyBuckets   float64 `json:"avg_nonempty_buckets"`
	NonDegeneracyVerdict string  `json:"nondegeneracy_verdict"`
	LookupRuns           int     `json:"lookup_runs"`
	LookupSuccess        int     `json:"lookup_success"`
	LookupRPCsMean       float64 `json:"lookup_rpcs_mean"`
	LookupItersMean      float64 `json:"lookup_iters_mean"`
	LookupDurMinMs       float64 `json:"lookup_duration_min_ms"`
	LookupDurMaxMs       float64 `json:"lookup_duration_max_ms"`
	LookupDurMedianMs    float64 `json:"lookup_duration_median_ms"`
	LookupDurMeanMs      float64 `json:"lookup_duration_mean_ms"`
	LookupDurP95Ms       float64 `json:"lookup_duration_p95_ms"`
}

type configInvarianceReport struct {
	Schemes       []string `json:"schemes"`
	CheckedFields []string `json:"checked_fields"`
	Identical     bool     `json:"identical"`
	Diffs         []string `json:"diffs"`
}

func runSchemes(nodeBin string, schemeList []string, n, k, alpha, basePort, seeds, convRuns, lookupRuns int, outDir string, readyWait time.Duration) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	rows := make([]schemeComparisonRow, 0, len(schemeList))
	firstNodeCfgs := make(map[string]nodeConfig, len(schemeList))

	for idx, scheme := range schemeList {
		sDir := filepath.Join(outDir, scheme)
		if err := os.MkdirAll(sDir, 0o755); err != nil {
			return err
		}
		portBase := basePort + idx*(n+10)
		row, sampleCfg, err := runSingleSchemeExperiment(nodeBin, scheme, n, k, alpha, portBase, seeds, convRuns, lookupRuns, sDir, readyWait)
		if err != nil {
			return fmt.Errorf("scheme %s: %w", scheme, err)
		}
		rows = append(rows, row)
		firstNodeCfgs[scheme] = sampleCfg
	}

	inv := checkConfigInvariance(schemeList, firstNodeCfgs)
	if err := writeJSON(filepath.Join(outDir, "config-diff-check.json"), inv); err != nil {
		return err
	}

	if err := writeComparisonArtifacts(outDir, rows); err != nil {
		return err
	}
	return nil
}

func runSingleSchemeExperiment(nodeBin, scheme string, n, k, alpha, basePort, seeds, convRuns, lookupRuns int, sDir string, readyWait time.Duration) (schemeComparisonRow, nodeConfig, error) {
	var row schemeComparisonRow
	var sampleCfg nodeConfig

	row.Scheme = scheme
	row.N = n
	row.K = k
	row.Alpha = alpha
	row.ConvergenceRuns = convRuns

	convFile, err := os.Create(filepath.Join(sDir, "convergence.csv"))
	if err != nil {
		return row, sampleCfg, err
	}
	defer convFile.Close()
	convW := csv.NewWriter(convFile)
	_ = convW.Write([]string{
		"run", "scheme", "n", "k", "alpha",
		"round1_success_pct", "round2_success_pct",
		"contacts_before", "contacts_after", "drift_pct",
		"converged", "duration_ms",
	})

	var convDurs []float64
	for r := 1; r <= convRuns; r++ {
		t0 := time.Now()
		res, err := executeSingleStandRun(nodeBin, scheme, n, k, alpha, basePort, seeds, sDir, false, readyWait)
		if err != nil {
			return row, sampleCfg, fmt.Errorf("convergence run %d: %w", r, err)
		}
		durMs := time.Since(t0).Milliseconds()
		convDurs = append(convDurs, float64(durMs))
		if res.converged {
			row.ConvergenceConverged++
		}
		_ = convW.Write([]string{
			strconv.Itoa(r), scheme, strconv.Itoa(n), strconv.Itoa(k), strconv.Itoa(alpha),
			fmt.Sprintf("%.1f", res.round1Pct), fmt.Sprintf("%.1f", res.round2Pct),
			strconv.Itoa(res.contactsBefore), strconv.Itoa(res.contactsAfter),
			fmt.Sprintf("%.2f", res.driftPct), strconv.FormatBool(res.converged),
			strconv.FormatInt(durMs, 10),
		})
		convW.Flush()
	}
	row.ConvergenceMedianMs = percentile(convDurs, 50)

	workDir, err := os.MkdirTemp("", "seti-stage6-scheme-"+scheme+"-*")
	if err != nil {
		return row, sampleCfg, err
	}
	defer os.RemoveAll(workDir)

	cfgDir := filepath.Join(workDir, "configs")
	dumpDir := filepath.Join(workDir, "dumps")
	readyDir := filepath.Join(workDir, "ready")
	logDir := filepath.Join(workDir, "logs")
	for _, d := range []string{cfgDir, dumpDir, readyDir, logDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return row, sampleCfg, err
		}
	}

	nodes := make([]*runningNode, n)
	var graph []graphEdge
	var launchOrder []string
	defer func() {
		for _, rn := range nodes {
			if rn == nil {
				continue
			}
			if rn.cmd != nil && rn.cmd.Process != nil {
				_ = rn.cmd.Process.Kill()
				_, _ = rn.cmd.Process.Wait()
			}
			if rn.logFile != nil {
				_ = rn.logFile.Close()
			}
		}
	}()

	for i := 1; i <= n; i++ {
		port := uint16(basePort + i - 1)
		peerIndices := bootstrapPeerIndices(scheme, i, seeds)
		peers := make([]bootstrapPeer, 0, len(peerIndices))
		peerPorts := make([]uint16, 0, len(peerIndices))
		for _, pi := range peerIndices {
			pPort := uint16(basePort + pi - 1)
			peerPorts = append(peerPorts, pPort)
			var pinnedID string
			if pi-1 >= 0 && pi-1 < len(nodes) && nodes[pi-1] != nil {
				pinnedID = nodes[pi-1].nodeID
			}
			peers = append(peers, bootstrapPeer{
				NodeID: pinnedID,
				Host:   "127.0.0.1",
				Port:   pPort,
			})
		}
		graph = append(graph, graphEdge{From: i, Port: port, Peers: peerPorts})
		launchOrder = append(launchOrder, fmt.Sprintf("node-%02d port=%d bootstrap=%v", i, port, peerPorts))

		idStr := fmt.Sprintf("node-%02d", i)
		stateDir := filepath.Join(workDir, idStr)
		cfgPath := filepath.Join(cfgDir, idStr+".json")
		logPath := filepath.Join(logDir, idStr+".log")
		readyPath := filepath.Join(readyDir, idStr+".ready")

		cfg := nodeConfig{
			StateDir:               filepath.ToSlash(stateDir),
			ListenHost:             "127.0.0.1",
			ListenPort:             port,
			BootstrapPeers:         peers,
			NodeIDBits:             256,
			KBucketSize:            k,
			Alpha:                  alpha,
			ConnectTimeoutMs:       3000,
			ReadTimeoutMs:          5000,
			PingTimeoutMs:          5000,
			WriteTimeoutMs:         5000,
			MaxFramePayload:        65536,
			ProtocolVersion:        1,
			LogLevel:               "INFO",
			TTLSeconds:             180,
			SecurityEnabled:        true,
			SecurityAEAD:           "aes-gcm",
			SecuritySessionReplay:  1024,
			TunnelMinRelays:        3,
			TunnelMaxHops:          5,
			TunnelTTLSeconds:       120,
			TunnelAckTimeoutMs:     3000,
			TunnelPoolSize:         3,
			TunnelDegradeThreshold: 2,
			NetworkSize:            n,
		}
		if i == 2 {
			sampleCfg = cfg
		}
		if err := writeJSON(cfgPath, cfg); err != nil {
			return row, sampleCfg, err
		}

		lf, err := os.Create(logPath)
		if err != nil {
			return row, sampleCfg, err
		}
		cmd := exec.Command(nodeBin,
			"-config", cfgPath,
			"-dump-dir", dumpDir,
			"-dump-interval", "1s",
			"-ready-file", readyPath,
			"-boot-delay", "150ms",
		)
		cmd.Stdout = lf
		cmd.Stderr = lf
		if err := cmd.Start(); err != nil {
			_ = lf.Close()
			return row, sampleCfg, fmt.Errorf("start %s: %w", idStr, err)
		}
		rn := &runningNode{
			idx:      i,
			port:     port,
			stateDir: stateDir,
			cfgPath:  cfgPath,
			logPath:  logPath,
			ready:    readyPath,
			cmd:      cmd,
			logFile:  lf,
		}
		nodes[i-1] = rn
		nid, err := waitForReady(readyPath, readyWait)
		if err != nil {
			return row, sampleCfg, fmt.Errorf("%s not ready: %w", idStr, err)
		}
		rn.nodeID = nid
	}

	time.Sleep(1500 * time.Millisecond)

	initialDumps, err := collectLatestDumps(dumpDir, nodes)
	if err != nil {
		return row, sampleCfg, err
	}

	outCfg := filepath.Join(sDir, "configs")
	outDumps := filepath.Join(sDir, "dumps")
	for _, d := range []string{outCfg, outDumps} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return row, sampleCfg, err
		}
	}
	if err := writeJSON(filepath.Join(sDir, "bootstrap-graph.json"), graph); err != nil {
		return row, sampleCfg, err
	}
	if err := os.WriteFile(filepath.Join(sDir, "launch-order.txt"), []byte(strings.Join(launchOrder, "\n")+"\n"), 0o644); err != nil {
		return row, sampleCfg, err
	}
	for i, rn := range nodes {
		idStr := fmt.Sprintf("node-%02d", rn.idx)
		_ = copyFile(rn.cfgPath, filepath.Join(outCfg, idStr+".json"))
		_ = writeJSON(filepath.Join(outDumps, idStr+".json"), initialDumps[i])
	}
	if err := writeBucketsCSV(filepath.Join(sDir, "buckets.csv"), initialDumps); err != nil {
		return row, sampleCfg, err
	}

	lookups, err := runControlLookups(nodes, dumpDir, initialDumps, scheme, lookupRuns)
	if err != nil {
		return row, sampleCfg, err
	}
	if err := writeLookupArtifacts(sDir, scheme, lookups); err != nil {
		return row, sampleCfg, err
	}

	nd := evaluateNonDegeneracy(scheme, n, k, alpha, initialDumps, lookups)
	if err := writeJSON(filepath.Join(sDir, "nondegeneracy.json"), nd); err != nil {
		return row, sampleCfg, err
	}

	row.AvgContacts = nd.AvgContacts
	row.AvgNonEmptyBuckets = nd.AvgNonEmptyBuckets
	row.NonDegeneracyVerdict = nd.Verdict
	row.LookupRuns = len(lookups)

	var rpcsSum, itersSum float64
	durs := make([]float64, 0, len(lookups))
	for _, l := range lookups {
		if l.Success {
			row.LookupSuccess++
		}
		rpcsSum += float64(l.RPCs)
		itersSum += float64(l.Iters)
		durs = append(durs, float64(l.DurationMs))
	}
	if len(lookups) > 0 {
		row.LookupRPCsMean = rpcsSum / float64(len(lookups))
		row.LookupItersMean = itersSum / float64(len(lookups))
		row.LookupDurMinMs = sliceMin(durs)
		row.LookupDurMaxMs = sliceMax(durs)
		row.LookupDurMedianMs = percentile(durs, 50)
		row.LookupDurMeanMs = sliceMean(durs)
		row.LookupDurP95Ms = percentile(durs, 95)
	}

	if err := writeJSON(filepath.Join(sDir, "summary.json"), row); err != nil {
		return row, sampleCfg, err
	}
	return row, sampleCfg, nil
}

func collectInitialDumps(dumpDir string, nodes []*runningNode) ([]routingDump, error) {
	out := make([]routingDump, len(nodes))
	for i, rn := range nodes {
		p := filepath.Join(dumpDir, "routing-"+rn.nodeID[:8]+"-initial.json")
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read initial dump for node-%02d: %w", rn.idx, err)
		}
		var d routingDump
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, err
		}
		nonEmpty := 0
		for _, b := range d.Buckets {
			if len(b.Contacts) > 0 {
				nonEmpty++
			}
		}
		d.NonEmptyBuckets = nonEmpty
		out[i] = d
	}
	return out, nil
}

func writeBucketsCSV(path string, dumps []routingDump) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{"node_id", "total_contacts", "nonempty_buckets", "bucket_index", "contacts_in_bucket"})
	for _, d := range dumps {
		for _, b := range d.Buckets {
			if len(b.Contacts) == 0 {
				continue
			}
			_ = w.Write([]string{
				d.NodeID,
				strconv.Itoa(d.TotalContacts),
				strconv.Itoa(d.NonEmptyBuckets),
				strconv.Itoa(b.Index),
				strconv.Itoa(len(b.Contacts)),
			})
		}
	}
	w.Flush()
	return w.Error()
}

func dumpHasTarget(d routingDump, targetID string) bool {
	for _, b := range d.Buckets {
		for _, c := range b.Contacts {
			if c.NodeID == targetID {
				return true
			}
		}
	}
	return false
}

func runControlLookups(nodes []*runningNode, dumpDir string, initialDumps []routingDump, scheme string, want int) ([]lookupRecord, error) {
	n := len(nodes)
	type pair struct{ i, j int }
	var candidates []pair
	for offset := 1; offset < n; offset++ {
		for i := 0; i < n; i++ {
			j := (i + offset) % n
			if !dumpHasTarget(initialDumps[i], nodes[j].nodeID) {
				candidates = append(candidates, pair{i: i, j: j})
			}
		}
	}

	records := make([]lookupRecord, 0, want)
	for _, p := range candidates {
		if len(records) >= want {
			break
		}
		latest, err := collectLatestDumps(dumpDir, []*runningNode{nodes[p.i]})
		if err == nil && dumpHasTarget(latest[0], nodes[p.j].nodeID) {
			continue
		}

		rn := nodes[p.i]
		targetID := nodes[p.j].nodeID
		_ = os.Remove(filepath.Join(rn.stateDir, "lookup.done"))
		if err := os.WriteFile(filepath.Join(rn.stateDir, "lookup.trigger"), []byte(targetID), 0o644); err != nil {
			return nil, err
		}
		if err := waitFile(filepath.Join(rn.stateDir, "lookup.done"), 15*time.Second); err != nil {
			records = append(records, lookupRecord{
				Run:               len(records) + 1,
				Scheme:            scheme,
				Initiator:         rn.nodeID,
				Target:            targetID,
				TargetKnownBefore: false,
				UsedIntermediate:  false,
				Success:           false,
			})
			continue
		}
		rec, ok := lastLookupDetails(rn.logPath, targetID[:8])
		rec.Run = len(records) + 1
		rec.Scheme = scheme
		rec.Initiator = rn.nodeID
		rec.Target = targetID
		rec.TargetKnownBefore = false
		if ok {
			rec.UsedIntermediate = rec.RPCs >= 2 || rec.Iters >= 2
		}
		records = append(records, rec)
	}
	return records, nil
}

func lastLookupDetails(logPath, targetShort string) (lookupRecord, bool) {
	var rec lookupRecord
	b, err := os.ReadFile(logPath)
	if err != nil {
		return rec, false
	}
	lines := strings.Split(string(b), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		m := lookupLineRe.FindStringSubmatch(lines[i])
		if len(m) == 8 && m[1] == targetShort {
			rec.Success = m[2] == "true"
			rec.RPCs, _ = strconv.Atoi(m[3])
			rec.Iters, _ = strconv.Atoi(m[4])
			rec.Timeouts, _ = strconv.Atoi(m[5])
			rec.DurationMs, _ = strconv.ParseInt(m[6], 10, 64)
			rec.Closest, _ = strconv.Atoi(m[7])
			return rec, true
		}
	}
	return rec, false
}

func writeLookupArtifacts(sDir, scheme string, records []lookupRecord) error {
	csvPath := filepath.Join(sDir, "lookups.csv")
	f, err := os.Create(csvPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{
		"run", "scheme", "initiator", "target",
		"target_known_before", "used_intermediate",
		"success", "rpcs", "iters", "timeouts", "duration_ms", "closest",
	})

	tracePath := filepath.Join(sDir, "lookup-traces.jsonl")
	tf, err := os.Create(tracePath)
	if err != nil {
		return err
	}
	defer tf.Close()
	enc := json.NewEncoder(tf)

	var okCount int
	var rpcsVals, itersVals, durVals []float64
	for _, r := range records {
		if r.Success {
			okCount++
		}
		rpcsVals = append(rpcsVals, float64(r.RPCs))
		itersVals = append(itersVals, float64(r.Iters))
		durVals = append(durVals, float64(r.DurationMs))
		_ = w.Write([]string{
			strconv.Itoa(r.Run),
			r.Scheme,
			r.Initiator[:8],
			r.Target[:8],
			strconv.FormatBool(r.TargetKnownBefore),
			strconv.FormatBool(r.UsedIntermediate),
			strconv.FormatBool(r.Success),
			strconv.Itoa(r.RPCs),
			strconv.Itoa(r.Iters),
			strconv.Itoa(r.Timeouts),
			strconv.FormatInt(r.DurationMs, 10),
			strconv.Itoa(r.Closest),
		})
		_ = enc.Encode(r)
	}
	w.Flush()

	summary := fmt.Sprintf(
		"scheme=%s runs=%d success=%d/%d\n"+
			"rpcs: min=%.0f max=%.0f median=%.2f mean=%.2f p95=%.2f\n"+
			"iters: min=%.0f max=%.0f median=%.2f mean=%.2f p95=%.2f\n"+
			"duration_ms: min=%.0f max=%.0f median=%.2f mean=%.2f p95=%.2f\n",
		scheme, len(records), okCount, len(records),
		sliceMin(rpcsVals), sliceMax(rpcsVals), percentile(rpcsVals, 50), sliceMean(rpcsVals), percentile(rpcsVals, 95),
		sliceMin(itersVals), sliceMax(itersVals), percentile(itersVals, 50), sliceMean(itersVals), percentile(itersVals, 95),
		sliceMin(durVals), sliceMax(durVals), percentile(durVals, 50), sliceMean(durVals), percentile(durVals, 95),
	)
	return os.WriteFile(filepath.Join(sDir, "lookups-summary.txt"), []byte(summary), 0o644)
}

func evaluateNonDegeneracy(scheme string, n, k, alpha int, dumps []routingDump, lookups []lookupRecord) nonDegeneracyReport {
	r := nonDegeneracyReport{
		Scheme:              scheme,
		N:                   n,
		K:                   k,
		Alpha:               alpha,
		ControlLookupsTotal: len(lookups),
	}
	var sumContacts, sumBuckets int
	for _, d := range dumps {
		sumContacts += d.TotalContacts
		sumBuckets += d.NonEmptyBuckets
		if d.TotalContacts < n-1 {
			r.NodesWithLessThanNMinus1++
		} else {
			r.FullCatalogNodes++
		}
		if d.NonEmptyBuckets >= 2 {
			r.NodesWithAtLeastTwoBuckets++
		}
	}
	if len(dumps) > 0 {
		r.PctLessThanNMinus1 = float64(r.NodesWithLessThanNMinus1) / float64(len(dumps)) * 100.0
		r.PctAtLeastTwoBuckets = float64(r.NodesWithAtLeastTwoBuckets) / float64(len(dumps)) * 100.0
		r.AvgContacts = float64(sumContacts) / float64(len(dumps))
		r.AvgNonEmptyBuckets = float64(sumBuckets) / float64(len(dumps))
	}
	for _, l := range lookups {
		if !l.TargetKnownBefore {
			r.ControlLookupsUnknown++
		}
		if l.UsedIntermediate {
			r.ControlLookupsIntermediate++
		}
		if l.Success {
			r.ControlLookupsSuccess++
		}
	}
	r.CriterionNoFullCatalog = r.FullCatalogNodes == 0
	r.CriterionLessThan80Pct = r.PctLessThanNMinus1 >= 80.0
	r.CriterionBuckets80Pct = r.PctAtLeastTwoBuckets >= 80.0
	r.CriterionControl30Unknown = r.ControlLookupsUnknown >= 30
	r.CriterionAllIntermediate = r.ControlLookupsTotal > 0 && r.ControlLookupsIntermediate == r.ControlLookupsTotal
	if r.CriterionNoFullCatalog && r.CriterionLessThan80Pct && r.CriterionBuckets80Pct && r.CriterionControl30Unknown && r.CriterionAllIntermediate {
		r.Verdict = "PASS"
	} else {
		r.Verdict = "FAIL"
	}
	return r
}

func checkConfigInvariance(schemes []string, cfgs map[string]nodeConfig) configInvarianceReport {
	rep := configInvarianceReport{
		Schemes: schemes,
		CheckedFields: []string{
			"node_id_bits", "k_bucket_size", "alpha", "ttl_seconds",
			"connect_timeout_ms", "read_timeout_ms", "ping_timeout_ms", "write_timeout_ms",
			"max_frame_payload", "protocol_version", "security_enabled", "security_aead",
			"tunnel_min_relays", "tunnel_max_hops", "tunnel_pool_size", "network_size",
		},
		Identical: true,
	}
	if len(schemes) < 2 {
		return rep
	}
	base := cfgs[schemes[0]]
	for _, s := range schemes[1:] {
		c := cfgs[s]
		check := func(name string, eq bool) {
			if !eq {
				rep.Identical = false
				rep.Diffs = append(rep.Diffs, fmt.Sprintf("%s differs between %s and %s", name, schemes[0], s))
			}
		}
		check("node_id_bits", base.NodeIDBits == c.NodeIDBits)
		check("k_bucket_size", base.KBucketSize == c.KBucketSize)
		check("alpha", base.Alpha == c.Alpha)
		check("ttl_seconds", base.TTLSeconds == c.TTLSeconds)
		check("connect_timeout_ms", base.ConnectTimeoutMs == c.ConnectTimeoutMs)
		check("read_timeout_ms", base.ReadTimeoutMs == c.ReadTimeoutMs)
		check("ping_timeout_ms", base.PingTimeoutMs == c.PingTimeoutMs)
		check("write_timeout_ms", base.WriteTimeoutMs == c.WriteTimeoutMs)
		check("max_frame_payload", base.MaxFramePayload == c.MaxFramePayload)
		check("protocol_version", base.ProtocolVersion == c.ProtocolVersion)
		check("security_enabled", base.SecurityEnabled == c.SecurityEnabled)
		check("security_aead", base.SecurityAEAD == c.SecurityAEAD)
		check("tunnel_min_relays", base.TunnelMinRelays == c.TunnelMinRelays)
		check("tunnel_max_hops", base.TunnelMaxHops == c.TunnelMaxHops)
		check("tunnel_pool_size", base.TunnelPoolSize == c.TunnelPoolSize)
		check("network_size", base.NetworkSize == c.NetworkSize)
	}
	return rep
}

func writeComparisonArtifacts(outDir string, rows []schemeComparisonRow) error {
	csvPath := filepath.Join(outDir, "comparison.csv")
	f, err := os.Create(csvPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{
		"scheme", "n", "k", "alpha",
		"conv_runs", "conv_ok", "conv_median_ms",
		"avg_contacts", "avg_nonempty_buckets", "nondegeneracy",
		"lookup_runs", "lookup_ok", "rpcs_mean", "iters_mean",
		"dur_min_ms", "dur_max_ms", "dur_median_ms", "dur_mean_ms", "dur_p95_ms",
	})

	var sb strings.Builder
	sb.WriteString("scheme       N   K  A  conv_ok  conv_med_ms  avg_cnt  avg_bkt  nondegen  lookups  rpcs_avg  iters_avg  dur_med  dur_p95\n")
	for _, r := range rows {
		_ = w.Write([]string{
			r.Scheme, strconv.Itoa(r.N), strconv.Itoa(r.K), strconv.Itoa(r.Alpha),
			strconv.Itoa(r.ConvergenceRuns), strconv.Itoa(r.ConvergenceConverged), fmt.Sprintf("%.1f", r.ConvergenceMedianMs),
			fmt.Sprintf("%.2f", r.AvgContacts), fmt.Sprintf("%.2f", r.AvgNonEmptyBuckets), r.NonDegeneracyVerdict,
			strconv.Itoa(r.LookupRuns), strconv.Itoa(r.LookupSuccess),
			fmt.Sprintf("%.2f", r.LookupRPCsMean), fmt.Sprintf("%.2f", r.LookupItersMean),
			fmt.Sprintf("%.0f", r.LookupDurMinMs), fmt.Sprintf("%.0f", r.LookupDurMaxMs),
			fmt.Sprintf("%.2f", r.LookupDurMedianMs), fmt.Sprintf("%.2f", r.LookupDurMeanMs), fmt.Sprintf("%.2f", r.LookupDurP95Ms),
		})
		sb.WriteString(fmt.Sprintf("%-11s %2d  %2d  %1d  %d/%-5d  %11.1f  %7.2f  %7.2f  %-8s  %2d/%-4d  %8.2f  %9.2f  %7.2f  %7.2f\n",
			r.Scheme, r.N, r.K, r.Alpha,
			r.ConvergenceConverged, r.ConvergenceRuns, r.ConvergenceMedianMs,
			r.AvgContacts, r.AvgNonEmptyBuckets, r.NonDegeneracyVerdict,
			r.LookupSuccess, r.LookupRuns, r.LookupRPCsMean, r.LookupItersMean,
			r.LookupDurMedianMs, r.LookupDurP95Ms,
		))
	}
	w.Flush()
	if err := os.WriteFile(filepath.Join(outDir, "comparison.txt"), []byte(sb.String()), 0o644); err != nil {
		return err
	}
	fmt.Print(sb.String())
	return nil
}

func sliceMin(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	m := v[0]
	for _, x := range v[1:] {
		if x < m {
			m = x
		}
	}
	return m
}

func sliceMax(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	m := v[0]
	for _, x := range v[1:] {
		if x > m {
			m = x
		}
	}
	return m
}

func sliceMean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}

func percentile(v []float64, p float64) float64 {
	if len(v) == 0 {
		return 0
	}
	cp := append([]float64(nil), v...)
	sort.Float64s(cp)
	if len(cp) == 1 {
		return cp[0]
	}
	rank := (p / 100.0) * float64(len(cp)-1)
	lo := int(math.Floor(rank))
	hi := int(math.Ceil(rank))
	if lo == hi {
		return cp[lo]
	}
	frac := rank - float64(lo)
	return cp[lo]*(1-frac) + cp[hi]*frac
}
