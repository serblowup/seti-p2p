package main

import (
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

type bootstrapPeer struct {
	NodeID string `json:"node_id,omitempty"`
	Host   string `json:"host"`
	Port   uint16 `json:"port"`
}

type nodeConfig struct {
	StateDir                 string          `json:"state_dir"`
	ListenHost               string          `json:"listen_host"`
	ListenPort               uint16          `json:"listen_port"`
	BootstrapPeers           []bootstrapPeer `json:"bootstrap_peers"`
	NodeIDBits               int             `json:"node_id_bits"`
	KBucketSize              int             `json:"k_bucket_size"`
	Alpha                    int             `json:"alpha"`
	ConnectTimeoutMs         int             `json:"connect_timeout_ms"`
	ReadTimeoutMs            int             `json:"read_timeout_ms"`
	PingTimeoutMs            int             `json:"ping_timeout_ms"`
	WriteTimeoutMs           int             `json:"write_timeout_ms"`
	MaxFramePayload          int             `json:"max_frame_payload"`
	ProtocolVersion          uint8           `json:"protocol_version"`
	LogLevel                 string          `json:"log_level"`
	TTLSeconds               int             `json:"ttl_seconds"`
	SecurityEnabled          bool            `json:"security_enabled"`
	SecurityAEAD             string          `json:"security_aead"`
	SecuritySessionReplay    int             `json:"security_session_replay_lru"`
	TunnelMinRelays          int             `json:"tunnel_min_relays"`
	TunnelMaxHops            int             `json:"tunnel_max_hops"`
	TunnelTTLSeconds         int             `json:"tunnel_ttl_seconds"`
	TunnelAckTimeoutMs       int             `json:"tunnel_ack_timeout_ms"`
	TunnelRelayRatingEnabled bool            `json:"tunnel_relay_rating_enabled"`
	TunnelSubnetDiversity    bool            `json:"tunnel_subnet_diversity"`
	TunnelPoolSize           int             `json:"tunnel_pool_size"`
	TunnelDegradeThreshold   int             `json:"tunnel_degrade_threshold"`
	NetworkSize              int             `json:"network_size"`
}

type routingDump struct {
	NodeID          string `json:"node_id"`
	TotalContacts   int    `json:"total_contacts"`
	NonEmptyBuckets int    `json:"non_empty_buckets"`
	Buckets         []struct {
		Index    int `json:"index"`
		Contacts []struct {
			NodeID string `json:"node_id"`
			Host   string `json:"host"`
			Port   uint16 `json:"port"`
		} `json:"contacts"`
	} `json:"buckets"`
}

type manifest struct {
	Stage               int               `json:"stage"`
	Command             string            `json:"command"`
	RunID               string            `json:"run_id"`
	StartedAtRFC3339    string            `json:"started_at"`
	TimeBase            string            `json:"time_base"`
	GoVersion           string            `json:"go_version"`
	GOOS                string            `json:"goos"`
	GOARCH              string            `json:"goarch"`
	Scheme              string            `json:"scheme"`
	Nodes               int               `json:"n"`
	KBucketSize         int               `json:"k"`
	Alpha               int               `json:"alpha"`
	ReplicationFactor   int               `json:"r"`
	TTLSeconds          int               `json:"ttl_seconds"`
	BasePort            int               `json:"base_port"`
	Seeds               int               `json:"seeds"`
	TimeoutsMs          map[string]int    `json:"timeouts_ms"`
	ConvergenceCriteria map[string]string `json:"convergence_criteria"`
}

type graphEdge struct {
	From  int      `json:"node"`
	Port  uint16   `json:"port"`
	Peers []uint16 `json:"bootstrap_ports"`
}

type runningNode struct {
	idx      int
	port     uint16
	stateDir string
	cfgPath  string
	logPath  string
	ready    string
	nodeID   string
	cmd      *exec.Cmd
	logFile  *os.File
}

var lookupLineRe = regexp.MustCompile(`lookup target=([0-9a-f]+) success=(true|false) rpcs=(\d+) iters=(\d+) timeouts=(\d+) duration=(\d+)ms closest=(\d+)`)

func main() {
	var (
		cmdName       = flag.String("cmd", "stand", "subcommand: stand, schemes, no-bootstrap, failures, files, relay-profile, sybil-eclipse, stage8, perturb")
		nodeBin       = flag.String("node-bin", "", "path to node binary")
		scheme        = flag.String("scheme", "star", "bootstrap scheme: star, ring, tree, multi-seed")
		schemesCSV    = flag.String("schemes", "star,ring,tree,multi-seed", "comma-separated bootstrap schemes for schemes cmd")
		nodes         = flag.Int("nodes", 20, "number of logical nodes")
		kSize         = flag.Int("k", 4, "k_bucket_size")
		alpha         = flag.Int("alpha", 3, "alpha")
		basePort      = flag.Int("base-port", 19101, "starting TCP port")
		seeds         = flag.Int("seeds", 4, "seed count for multi-seed")
		runs          = flag.Int("runs", 1, "number of convergence runs")
		lookupRuns    = flag.Int("lookup-runs", 30, "number of control lookups per scheme")
		seedVal       = flag.Int64("seed", 20261217, "deterministic orchestrator PRNG seed")
		outDir        = flag.String("out", "", "output run directory")
		readyWait     = flag.Duration("ready-timeout", 60*time.Second, "per-node ready timeout")
		perturbCase   = flag.Int("case", 1, "defense perturbation menu item (1..16)")
		perturbAlias  = flag.String("alias", "defense-key", "alias for menu item 1")
		perturbMsg    = flag.String("msg", "defense-demo-message", "message text for menu items 2, 9, 10, 11")
		perturbSize   = flag.Int("msg-size", 40000, "large message size for menu item 2")
		perturbTarget = flag.String("target", "", "hex target NodeID or 'missing' for menu item 3")
		killCount     = flag.Int("kill-count", 1, "keepers to stop for menu item 8 (1..3)")
		relayPos      = flag.String("relay-pos", "last", "relay position to stop for menu item 9 (first|middle|last)")
		minRelays     = flag.Int("min-relays", 3, "tunnel_min_relays for menu item 11")
		maxHops       = flag.Int("max-hops", 5, "tunnel_max_hops for menu item 11")
		ttlSec        = flag.Int("ttl", 180, "ttl_seconds for menu item 15")
		pingMs        = flag.Int("ping-timeout-ms", 5000, "ping_timeout_ms for menu item 5")
		readMs        = flag.Int("read-timeout-ms", 5000, "read_timeout_ms for menu item 5")
	)
	flag.Parse()

	if *nodeBin == "" {
		if runtime.GOOS == "windows" {
			*nodeBin = filepath.Join("bin", "node.exe")
		} else {
			*nodeBin = filepath.Join("bin", "node")
		}
	}
	if *cmdName == "stand" || *cmdName == "schemes" || *cmdName == "stage8" {
		if _, err := os.Stat(*nodeBin); err != nil {
			fatalf("node binary not found at %s: %v", *nodeBin, err)
		}
	}
	if *nodes < 5 {
		fatalf("nodes must be >= 5, got %d", *nodes)
	}
	switch *scheme {
	case "star", "ring", "tree", "multi-seed":
	default:
		fatalf("unsupported scheme %q", *scheme)
	}

	runID := fmt.Sprintf("run-%s-%s-n%d", time.Now().UTC().Format("20060102-150405"), *scheme, *nodes)
	if *outDir == "" {
		*outDir = filepath.Join("results", "6", runID)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatalf("mkdir %s: %v", *outDir, err)
	}

	switch *cmdName {
	case "stand":
		if err := runStand(*nodeBin, *scheme, *nodes, *kSize, *alpha, *basePort, *seeds, *runs, *outDir, runID, *readyWait); err != nil {
			fatalf("stand failed: %v", err)
		}
	case "schemes":
		var list []string
		for _, s := range strings.Split(*schemesCSV, ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				list = append(list, s)
			}
		}
		targetOut := *outDir
		if targetOut == filepath.Join("results", "6", runID) {
			targetOut = filepath.Join("results", "6", "schemes")
		}
		if err := runSchemes(*nodeBin, list, *nodes, *kSize, *alpha, *basePort, *seeds, *runs, *lookupRuns, targetOut, *readyWait); err != nil {
			fatalf("schemes failed: %v", err)
		}
	case "no-bootstrap":
		targetOut := *outDir
		if targetOut == filepath.Join("results", "6", runID) {
			targetOut = filepath.Join("results", "6", "no-bootstrap")
		}
		if err := runNoBootstrap(*nodes, *kSize, *alpha, *basePort, targetOut); err != nil {
			fatalf("no-bootstrap failed: %v", err)
		}
	case "failures":
		targetOut := *outDir
		if targetOut == filepath.Join("results", "6", runID) {
			targetOut = filepath.Join("results", "6", "failures")
		}
		if err := runFailures(*nodes, *kSize, *alpha, *basePort, *runs, targetOut); err != nil {
			fatalf("failures failed: %v", err)
		}
	case "files":
		targetOut := *outDir
		if targetOut == filepath.Join("results", "6", runID) {
			targetOut = filepath.Join("results", "7", "files")
		}
		if err := runFileTransferExperiment(*nodes, *kSize, *alpha, *runs, targetOut); err != nil {
			fatalf("files failed: %v", err)
		}
	case "relay-profile":
		targetOut := *outDir
		if targetOut == filepath.Join("results", "6", runID) {
			targetOut = filepath.Join("results", "7", "relay-profile")
		}
		if err := runRelayProfileExperiment(*nodes, *kSize, *alpha, *lookupRuns, targetOut); err != nil {
			fatalf("relay-profile failed: %v", err)
		}
	case "sybil-eclipse":
		targetOut := *outDir
		if targetOut == filepath.Join("results", "6", runID) {
			targetOut = filepath.Join("results", "7", "sybil-eclipse")
		}
		if err := runSybilEclipseExperiment(*nodes, *kSize, *alpha, *lookupRuns, targetOut); err != nil {
			fatalf("sybil-eclipse failed: %v", err)
		}
	case "stage8":
		var list []string
		for _, s := range strings.Split(*schemesCSV, ",") {
			s = strings.TrimSpace(s)
			if s != "" {
				list = append(list, s)
			}
		}
		targetOut := *outDir
		if targetOut == filepath.Join("results", "6", runID) {
			targetOut = filepath.Join("results", "8")
		}
		if err := runStage8Suite(*nodeBin, list, *nodes, *kSize, *alpha, *basePort, *seeds, *runs, *lookupRuns, *seedVal, targetOut, *readyWait); err != nil {
			fatalf("stage8 failed: %v", err)
		}
	case "perturb":
		if err := runPerturb(perturbOpts{
			CaseNum:       *perturbCase,
			Nodes:         *nodes,
			K:             *kSize,
			Alpha:         *alpha,
			Alias:         *perturbAlias,
			Msg:           *perturbMsg,
			MsgSize:       *perturbSize,
			TargetHex:     *perturbTarget,
			KillCount:     *killCount,
			RelayPos:      *relayPos,
			MinRelays:     *minRelays,
			MaxHops:       *maxHops,
			TTLSec:        *ttlSec,
			PingTimeoutMs: *pingMs,
			ReadTimeoutMs: *readMs,
		}); err != nil {
			fatalf("perturb failed: %v", err)
		}
	default:
		fatalf("unknown cmd %q", *cmdName)
	}
}

func runStand(nodeBin, scheme string, n, k, alpha, basePort, seeds, runs int, outDir, runID string, readyWait time.Duration) error {
	m := manifest{
		Stage:             6,
		Command:           "stand",
		RunID:             runID,
		StartedAtRFC3339:  time.Now().UTC().Format(time.RFC3339),
		TimeBase:          "UTC / monotonic duration_ms",
		GoVersion:         runtime.Version(),
		GOOS:              runtime.GOOS,
		GOARCH:            runtime.GOARCH,
		Scheme:            scheme,
		Nodes:             n,
		KBucketSize:       k,
		Alpha:             alpha,
		ReplicationFactor: 3,
		TTLSeconds:        180,
		BasePort:          basePort,
		Seeds:             seeds,
		TimeoutsMs: map[string]int{
			"connect": 3000,
			"read":    5000,
			"ping":    5000,
			"write":   5000,
		},
		ConvergenceCriteria: map[string]string{
			"min_consecutive_rounds":   "2",
			"min_round_lookup_success": "95%",
			"max_contacts_drift":       "10%",
		},
	}
	if err := writeJSON(filepath.Join(outDir, "manifest.json"), m); err != nil {
		return err
	}

	convFile, err := os.Create(filepath.Join(outDir, "convergence.csv"))
	if err != nil {
		return err
	}
	defer convFile.Close()
	convW := csv.NewWriter(convFile)
	_ = convW.Write([]string{
		"run", "scheme", "n", "k", "alpha",
		"round1_success_pct", "round2_success_pct",
		"contacts_before", "contacts_after", "drift_pct",
		"converged", "duration_ms",
	})

	var lastSummary string
	convergedRuns := 0
	for r := 1; r <= runs; r++ {
		runStart := time.Now()
		saveArtifacts := r == runs
		portOffset := basePort + (r-1)*(n+5)

		res, err := executeSingleStandRun(nodeBin, scheme, n, k, alpha, portOffset, seeds, outDir, saveArtifacts, readyWait)
		if err != nil {
			return fmt.Errorf("run %d: %w", r, err)
		}
		durMs := time.Since(runStart).Milliseconds()
		if res.converged {
			convergedRuns++
		}
		_ = convW.Write([]string{
			strconv.Itoa(r),
			scheme,
			strconv.Itoa(n),
			strconv.Itoa(k),
			strconv.Itoa(alpha),
			fmt.Sprintf("%.1f", res.round1Pct),
			fmt.Sprintf("%.1f", res.round2Pct),
			strconv.Itoa(res.contactsBefore),
			strconv.Itoa(res.contactsAfter),
			fmt.Sprintf("%.2f", res.driftPct),
			strconv.FormatBool(res.converged),
			strconv.FormatInt(durMs, 10),
		})
		convW.Flush()
		lastSummary = fmt.Sprintf(
			"stage=6 cmd=stand run_id=%s scheme=%s n=%d k=%d alpha=%d\n"+
				"runs=%d converged=%d/%d\n"+
				"last_run: unique_node_ids=%d/%d keys_present=%d/%d round1=%.1f%% round2=%.1f%% contacts=%d->%d drift=%.2f%% duration=%dms\n"+
				"artifacts: %s\n",
			runID, scheme, n, k, alpha,
			runs, convergedRuns, runs,
			res.uniqueIDs, n, res.keysPresent, n, res.round1Pct, res.round2Pct,
			res.contactsBefore, res.contactsAfter, res.driftPct, durMs,
			outDir,
		)
	}

	if err := os.WriteFile(filepath.Join(outDir, "summary.txt"), []byte(lastSummary), 0o644); err != nil {
		return err
	}
	fmt.Print(lastSummary)
	return nil
}

type standRunResult struct {
	uniqueIDs      int
	keysPresent    int
	round1Pct      float64
	round2Pct      float64
	contactsBefore int
	contactsAfter  int
	driftPct       float64
	converged      bool
}

func executeSingleStandRun(nodeBin, scheme string, n, k, alpha, basePort, seeds int, outDir string, saveArtifacts bool, readyWait time.Duration) (standRunResult, error) {
	var res standRunResult

	workDir, err := os.MkdirTemp("", "seti-stage6-stand-*")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(workDir)

	cfgDir := filepath.Join(workDir, "configs")
	dumpDir := filepath.Join(workDir, "dumps")
	readyDir := filepath.Join(workDir, "ready")
	logDir := filepath.Join(workDir, "logs")
	for _, d := range []string{cfgDir, dumpDir, readyDir, logDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return res, err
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
		if err := writeJSON(cfgPath, cfg); err != nil {
			return res, err
		}

		lf, err := os.Create(logPath)
		if err != nil {
			return res, err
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
			return res, fmt.Errorf("start %s: %w", idStr, err)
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
			return res, fmt.Errorf("%s not ready: %w", idStr, err)
		}
		rn.nodeID = nid
	}

	time.Sleep(1500 * time.Millisecond)

	seenIDs := make(map[string]struct{}, n)
	for _, rn := range nodes {
		seenIDs[rn.nodeID] = struct{}{}
		if fileExists(filepath.Join(rn.stateDir, "identity.key")) && fileExists(filepath.Join(rn.stateDir, "identity.pub")) {
			res.keysPresent++
		}
	}
	res.uniqueIDs = len(seenIDs)

	roundSize := 10
	if n < roundSize {
		roundSize = n
	}
	var dumpsAfter []routingDump
	prevPct := 0.0
	for round := 0; round < 6; round++ {
		dumpsBefore, err := collectLatestDumps(dumpDir, nodes)
		if err != nil {
			return res, err
		}
		cBefore := 0
		for _, d := range dumpsBefore {
			cBefore += d.TotalContacts
		}
		curPct, err := runConvergenceRound(nodes, dumpsBefore, roundSize, round)
		if err != nil {
			return res, err
		}
		time.Sleep(1200 * time.Millisecond)
		dumpsAfter, err = collectLatestDumps(dumpDir, nodes)
		if err != nil {
			return res, err
		}
		cAfter := 0
		for _, d := range dumpsAfter {
			cAfter += d.TotalContacts
		}
		drift := 0.0
		if cBefore > 0 {
			drift = math.Abs(float64(cAfter-cBefore)) / float64(cBefore) * 100.0
		}
		res.round1Pct = prevPct
		res.round2Pct = curPct
		res.contactsBefore = cBefore
		res.contactsAfter = cAfter
		res.driftPct = drift
		if round >= 1 && prevPct >= 95.0 && curPct >= 95.0 && drift <= 10.0 {
			res.converged = true
			break
		}
		prevPct = curPct
	}

	if saveArtifacts {
		outCfg := filepath.Join(outDir, "configs")
		outDumps := filepath.Join(outDir, "dumps")
		outLogs := filepath.Join(outDir, "logs")
		for _, d := range []string{outCfg, outDumps, outLogs} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				return res, err
			}
		}
		if err := writeJSON(filepath.Join(outDir, "bootstrap-graph.json"), graph); err != nil {
			return res, err
		}
		if err := os.WriteFile(filepath.Join(outDir, "launch-order.txt"), []byte(strings.Join(launchOrder, "\n")+"\n"), 0o644); err != nil {
			return res, err
		}

		nf, err := os.Create(filepath.Join(outDir, "nodes.csv"))
		if err != nil {
			return res, err
		}
		nw := csv.NewWriter(nf)
		_ = nw.Write([]string{"index", "node_id", "port", "contacts", "nonempty_buckets", "has_identity_key", "has_identity_pub", "log_bytes"})

		for i, rn := range nodes {
			idStr := fmt.Sprintf("node-%02d", rn.idx)
			_ = copyFile(rn.cfgPath, filepath.Join(outCfg, idStr+".json"))
			_ = writeJSON(filepath.Join(outDumps, idStr+".json"), dumpsAfter[i])
			_ = copyFile(rn.logPath, filepath.Join(outLogs, idStr+".log"))
			var logSize int64
			if st, err := os.Stat(rn.logPath); err == nil {
				logSize = st.Size()
			}
			_ = nw.Write([]string{
				strconv.Itoa(rn.idx),
				rn.nodeID,
				strconv.Itoa(int(rn.port)),
				strconv.Itoa(dumpsAfter[i].TotalContacts),
				strconv.Itoa(dumpsAfter[i].NonEmptyBuckets),
				strconv.FormatBool(fileExists(filepath.Join(rn.stateDir, "identity.key"))),
				strconv.FormatBool(fileExists(filepath.Join(rn.stateDir, "identity.pub"))),
				strconv.FormatInt(logSize, 10),
			})
		}
		nw.Flush()
		_ = nf.Close()
	}

	return res, nil
}

func bootstrapPeerIndices(scheme string, i, seeds int) []int {
	switch scheme {
	case "star":
		if i == 1 {
			return nil
		}
		return []int{1}
	case "ring":
		if i == 1 {
			return nil
		}
		return []int{i - 1}
	case "tree":
		if i == 1 {
			return nil
		}
		return []int{i / 2}
	case "multi-seed":
		if i <= seeds {
			if i == 1 {
				return nil
			}
			return []int{i - 1}
		}
		primary := (i-seeds-1)%seeds + 1
		secondary := primary%seeds + 1
		return []int{primary, secondary}
	default:
		return nil
	}
}

func waitForReady(path string, timeout time.Duration) (string, error) {
	dl := time.Now().Add(timeout)
	for time.Now().Before(dl) {
		b, err := os.ReadFile(path)
		if err == nil {
			s := strings.TrimSpace(string(b))
			if len(s) == 64 {
				return s, nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return "", fmt.Errorf("timeout waiting for %s", path)
}

func collectLatestDumps(dumpDir string, nodes []*runningNode) ([]routingDump, error) {
	out := make([]routingDump, len(nodes))
	entries, err := os.ReadDir(dumpDir)
	if err != nil {
		return nil, err
	}
	for i, rn := range nodes {
		prefix := "routing-" + rn.nodeID[:8] + "-"
		var matches []string
		for _, e := range entries {
			if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".json") {
				matches = append(matches, e.Name())
			}
		}
		if len(matches) == 0 {
			return nil, fmt.Errorf("no dump found for node-%02d (%s)", rn.idx, rn.nodeID[:8])
		}
		sort.Strings(matches)
		chosen := matches[len(matches)-1]
		if chosen == prefix+"initial.json" && len(matches) > 1 {
			chosen = matches[len(matches)-2]
		}
		raw, err := os.ReadFile(filepath.Join(dumpDir, chosen))
		if err != nil {
			return nil, err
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

func runConvergenceRound(nodes []*runningNode, dumps []routingDump, count int, offset int) (float64, error) {
	n := len(nodes)
	okCount := 0
	for k := 0; k < count; k++ {
		initIdx := (k*2 + offset) % n
		targetIdx := (initIdx + n/2 + k) % n
		if targetIdx == initIdx {
			targetIdx = (initIdx + 1) % n
		}
		rn := nodes[initIdx]
		targetID := nodes[targetIdx].nodeID

		_ = os.Remove(filepath.Join(rn.stateDir, "lookup.done"))
		trigger := filepath.Join(rn.stateDir, "lookup.trigger")
		if err := os.WriteFile(trigger, []byte(targetID), 0o644); err != nil {
			return 0, err
		}
		if err := waitFile(filepath.Join(rn.stateDir, "lookup.done"), 15*time.Second); err != nil {
			continue
		}
		success, found := lastLookupResult(rn.logPath, targetID[:8])
		if found && success {
			okCount++
		}
	}
	return float64(okCount) / float64(count) * 100.0, nil
}

func waitFile(path string, timeout time.Duration) error {
	dl := time.Now().Add(timeout)
	for time.Now().Before(dl) {
		if fileExists(path) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for %s", path)
}

func lastLookupResult(logPath, targetShort string) (bool, bool) {
	b, err := os.ReadFile(logPath)
	if err != nil {
		return false, false
	}
	lines := strings.Split(string(b), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		m := lookupLineRe.FindStringSubmatch(lines[i])
		if len(m) >= 3 && m[1] == targetShort {
			return m[2] == "true", true
		}
	}
	return false, false
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "ERROR: "+format+"\n", args...)
	os.Exit(1)
}
