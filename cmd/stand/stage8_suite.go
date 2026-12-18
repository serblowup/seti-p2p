package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
)

type stage8FileArtifact struct {
	Path   string `json:"path"`
	Rows   int    `json:"rows"`
	SHA256 string `json:"sha256"`
}

type stage8Manifest struct {
	Stage            int                  `json:"stage"`
	ExperimentID     string               `json:"experiment_id"`
	StartedAtUTC     string               `json:"started_at_utc"`
	FinishedAtUTC    string               `json:"finished_at_utc"`
	GitCommit        string               `json:"git_commit"`
	GitBranch        string               `json:"git_branch"`
	GitDirty         bool                 `json:"git_dirty"`
	GoVersion        string               `json:"go_version"`
	GOOS             string               `json:"goos"`
	GOARCH           string               `json:"goarch"`
	Seed             int64                `json:"seed"`
	TimeBase         string               `json:"time_base"`
	Units            map[string]string    `json:"units"`
	N                int                  `json:"n"`
	K                int                  `json:"k"`
	Alpha            int                  `json:"alpha"`
	R                int                  `json:"r"`
	TunnelMinRelays  int                  `json:"tunnel_min_relays"`
	TunnelMaxHops    int                  `json:"tunnel_max_hops"`
	TunnelPoolSize   int                  `json:"tunnel_pool_size"`
	TTLSeconds       int                  `json:"ttl_seconds"`
	TimeoutsMs       map[string]int       `json:"timeouts_ms"`
	BootstrapSchemes []string             `json:"bootstrap_schemes"`
	NetemIncluded    bool                 `json:"netem_included"`
	Artifacts        []stage8FileArtifact `json:"artifacts"`
}

func runStage8Suite(nodeBin string, schemes []string, n, k, alpha, basePort, seeds, convRuns, lookupRuns int, seedVal int64, outDir string, readyWait time.Duration) error {
	if convRuns < 5 {
		convRuns = 5
	}
	if lookupRuns < 30 {
		lookupRuns = 30
	}
	startedAt := time.Now().UTC()
	expID := fmt.Sprintf("stage8-%s-n%d-k%d", startedAt.Format("20060102-150405"), n, k)

	rawDir := filepath.Join(outDir, "raw")
	cfgDir := filepath.Join(outDir, "configs")
	workDir := filepath.Join(outDir, "work")
	for _, d := range []string{rawDir, cfgDir, workDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}

	schemesWork := filepath.Join(workDir, "schemes")
	if err := runSchemes(nodeBin, schemes, n, k, alpha, basePort, seeds, convRuns, lookupRuns, schemesWork, readyWait); err != nil {
		return fmt.Errorf("stage8 schemes: %w", err)
	}
	if err := exportStage8Schemes(expID, schemes, schemesWork, rawDir, cfgDir); err != nil {
		return fmt.Errorf("stage8 export schemes: %w", err)
	}

	if err := runStage8Messages(expID, n, k, alpha, 30, filepath.Join(rawDir, "messages.csv")); err != nil {
		return fmt.Errorf("stage8 messages: %w", err)
	}

	failWork := filepath.Join(workDir, "failures")
	if err := runFailures(n, k, alpha, basePort, 10, failWork); err != nil {
		return fmt.Errorf("stage8 failures: %w", err)
	}
	if err := copyCSVWithRunID(expID, filepath.Join(failWork, "keeper-failure.csv"), filepath.Join(rawDir, "failures_keeper.csv")); err != nil {
		return err
	}
	if err := copyCSVWithRunID(expID, filepath.Join(failWork, "lookup-candidate-failure.csv"), filepath.Join(rawDir, "failures_lookup.csv")); err != nil {
		return err
	}

	if err := runStage8RelayFailures(expID, n, k, alpha, 10, filepath.Join(rawDir, "failures_relay.csv")); err != nil {
		return fmt.Errorf("stage8 relay failures: %w", err)
	}

	filesWork := filepath.Join(workDir, "files")
	if err := runFileTransferExperiment(n, k, alpha, 5, filesWork); err != nil {
		return fmt.Errorf("stage8 files: %w", err)
	}
	if err := copyCSVWithRunID(expID, filepath.Join(filesWork, "file-transfer.csv"), filepath.Join(rawDir, "files.csv")); err != nil {
		return err
	}

	profileWork := filepath.Join(workDir, "relay-profile")
	if err := runRelayProfileExperiment(n, k, alpha, 30, profileWork); err != nil {
		return fmt.Errorf("stage8 relay-profile: %w", err)
	}
	if err := mergeRelayProfileCSVs(expID, profileWork, filepath.Join(rawDir, "relay_profile.csv")); err != nil {
		return err
	}
	_ = copyFileRaw(filepath.Join(profileWork, "config-random.json"), filepath.Join(cfgDir, "relay-profile-random.json"))
	_ = copyFileRaw(filepath.Join(profileWork, "config-rating.json"), filepath.Join(cfgDir, "relay-profile-rating.json"))

	sybilWork := filepath.Join(workDir, "sybil-eclipse")
	if err := runSybilEclipseExperiment(n, k, alpha, 30, sybilWork); err != nil {
		return fmt.Errorf("stage8 sybil-eclipse: %w", err)
	}
	if err := copyCSVWithRunID(expID, filepath.Join(sybilWork, "sybil-bucket.csv"), filepath.Join(rawDir, "sybil_bucket.csv")); err != nil {
		return err
	}
	if err := copyCSVWithRunID(expID, filepath.Join(sybilWork, "eclipse-lookup.csv"), filepath.Join(rawDir, "eclipse_lookup.csv")); err != nil {
		return err
	}
	_ = copyFileRaw(filepath.Join(sybilWork, "config-off.json"), filepath.Join(cfgDir, "sybil-eclipse-off.json"))
	_ = copyFileRaw(filepath.Join(sybilWork, "config-on.json"), filepath.Join(cfgDir, "sybil-eclipse-on.json"))

	netemIncluded := false
	netemSrc := filepath.Join("results", "7", "netem", "netem-raw.csv")
	if _, err := os.Stat(netemSrc); err == nil {
		if err := copyCSVWithRunID(expID, netemSrc, filepath.Join(rawDir, "netem.csv")); err == nil {
			netemIncluded = true
		}
	}

	_ = os.RemoveAll(workDir)

	baseCfg := config.Default()
	baseCfg.KBucketSize = k
	baseCfg.Alpha = alpha
	baseCfg.NetworkSize = n
	_ = writeJSON(filepath.Join(cfgDir, "baseline.json"), baseCfg)

	var artifacts []stage8FileArtifact
	for _, dir := range []string{rawDir, cfgDir} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			full := filepath.Join(dir, e.Name())
			rel, _ := filepath.Rel(outDir, full)
			rel = filepath.ToSlash(rel)
			sum, rows := hashAndCountRows(full)
			artifacts = append(artifacts, stage8FileArtifact{
				Path:   rel,
				Rows:   rows,
				SHA256: sum,
			})
		}
	}

	commit, branch, dirty := gitInfo()
	man := stage8Manifest{
		Stage:           8,
		ExperimentID:    expID,
		StartedAtUTC:    startedAt.Format(time.RFC3339),
		FinishedAtUTC:   time.Now().UTC().Format(time.RFC3339),
		GitCommit:       commit,
		GitBranch:       branch,
		GitDirty:        dirty,
		GoVersion:       runtime.Version(),
		GOOS:            runtime.GOOS,
		GOARCH:          runtime.GOARCH,
		Seed:            seedVal,
		TimeBase:        "monotonic_ns",
		Units: map[string]string{
			"duration": "ms",
			"goodput":  "KiB/s",
			"overhead": "ratio",
			"drift":    "pct",
		},
		N:               n,
		K:               k,
		Alpha:           alpha,
		R:               3,
		TunnelMinRelays: baseCfg.TunnelMinRelays,
		TunnelMaxHops:   baseCfg.TunnelMaxHops,
		TunnelPoolSize:  baseCfg.TunnelPoolSize,
		TTLSeconds:      baseCfg.TTLSeconds,
		TimeoutsMs: map[string]int{
			"connect":    baseCfg.ConnectTimeoutMs,
			"read":       baseCfg.ReadTimeoutMs,
			"ping":       baseCfg.PingTimeoutMs,
			"write":      baseCfg.WriteTimeoutMs,
			"tunnel_ack": baseCfg.TunnelAckTimeoutMs,
			"file":       baseCfg.FileTimeoutMs,
		},
		BootstrapSchemes: schemes,
		NetemIncluded:    netemIncluded,
		Artifacts:        artifacts,
	}
	if err := writeJSON(filepath.Join(outDir, "manifest.json"), man); err != nil {
		return err
	}
	fmt.Printf("stage8 suite complete: %s (%d artifacts)\n", outDir, len(artifacts))
	return nil
}

func exportStage8Schemes(expID string, schemes []string, schemesWork, rawDir, cfgDir string) error {
	_ = copyFileRaw(filepath.Join(schemesWork, "config-diff-check.json"), filepath.Join(cfgDir, "schemes-config-diff-check.json"))

	convFile, err := os.Create(filepath.Join(rawDir, "convergence.csv"))
	if err != nil {
		return err
	}
	defer convFile.Close()
	cw := csv.NewWriter(convFile)
	_ = cw.Write([]string{
		"run_id", "scheme", "run", "converged", "convergence_ms", "drift_pct",
		"nondegeneracy_pass", "avg_contacts", "avg_nonempty_buckets",
	})

	lkFile, err := os.Create(filepath.Join(rawDir, "lookups.csv"))
	if err != nil {
		return err
	}
	defer lkFile.Close()
	lw := csv.NewWriter(lkFile)
	_ = lw.Write([]string{
		"run_id", "scheme", "lookup_idx", "initiator", "target",
		"target_known_before", "used_intermediate", "success", "rpcs", "iters", "timeouts", "duration_ms",
	})

	for _, sc := range schemes {
		scDir := filepath.Join(schemesWork, sc)
		_ = copyFileRaw(filepath.Join(scDir, "bootstrap-graph.json"), filepath.Join(cfgDir, fmt.Sprintf("bootstrap-graph-%s.json", sc)))
		_ = copyFileRaw(filepath.Join(scDir, "nondegeneracy.json"), filepath.Join(cfgDir, fmt.Sprintf("nondegeneracy-%s.json", sc)))

		avgContacts := "0"
		avgBuckets := "0"
		nondegPass := "false"
		if b, err := os.ReadFile(filepath.Join(scDir, "summary.json")); err == nil {
			s := string(b)
			avgContacts = extractJSONField(s, "avg_contacts", "0")
			avgBuckets = extractJSONField(s, "avg_nonempty_buckets", "0")
			if extractJSONField(s, "nondegeneracy_verdict", "") == "PASS" {
				nondegPass = "true"
			}
		}

		if rows, err := readCSVRows(filepath.Join(scDir, "convergence.csv")); err == nil && len(rows) > 1 {
			for _, r := range rows[1:] {
				if len(r) < 12 {
					continue
				}
				_ = cw.Write([]string{
					fmt.Sprintf("%s-%s-r%s", expID, sc, r[0]),
					sc, r[0], r[10], r[11], r[9], nondegPass, avgContacts, avgBuckets,
				})
			}
		}

		if rows, err := readCSVRows(filepath.Join(scDir, "lookups.csv")); err == nil && len(rows) > 1 {
			for _, r := range rows[1:] {
				if len(r) < 11 {
					continue
				}
				_ = lw.Write([]string{
					fmt.Sprintf("%s-%s-l%s", expID, sc, r[0]),
					sc, r[0], r[2], r[3], r[4], r[5], r[6], r[7], r[8], r[9], r[10],
				})
			}
		}
	}
	cw.Flush()
	lw.Flush()
	return nil
}

func runStage8Messages(expID string, n, k, alpha, trials int, outPath string) error {
	_, clients, cleanup, err := startInProcessCluster(n, k, alpha, 0, 3)
	if err != nil {
		return err
	}
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()

	initiator := clients[0]
	destination := clients[len(clients)-1]
	destContact, err := destination.SelfContact()
	if err != nil {
		return err
	}

	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{
		"run_id", "trial", "tunnel_build_ms", "first_message_ms",
		"established_message_ms", "build_ok", "first_delivered", "established_delivered", "direct_fallback",
	})

	for i := 1; i <= trials; i++ {
		t0 := time.Now()
		tun, _, bErr := initiator.BuildTunnel(ctx, destContact, false, true)
		buildMs := float64(time.Since(t0).Microseconds()) / 1000.0
		if bErr != nil {
			_ = w.Write([]string{
				fmt.Sprintf("%s-msg-%02d", expID, i), strconv.Itoa(i),
				fmt.Sprintf("%.3f", buildMs), "0", "0", "false", "false", "false", "false",
			})
			continue
		}

		t1 := time.Now()
		rec1, err1 := initiator.SendMessageVia(ctx, tun.ID, destContact, fmt.Sprintf("stage8-first-%d", i))
		firstOnlyMs := float64(time.Since(t1).Microseconds()) / 1000.0
		firstTotalMs := buildMs + firstOnlyMs

		t2 := time.Now()
		rec2, err2 := initiator.SendMessageVia(ctx, tun.ID, destContact, fmt.Sprintf("stage8-est-%d", i))
		estMs := float64(time.Since(t2).Microseconds()) / 1000.0

		_ = initiator.CloseTunnel(ctx, tun.ID)

		_ = w.Write([]string{
			fmt.Sprintf("%s-msg-%02d", expID, i),
			strconv.Itoa(i),
			fmt.Sprintf("%.3f", buildMs),
			fmt.Sprintf("%.3f", firstTotalMs),
			fmt.Sprintf("%.3f", estMs),
			"true",
			strconv.FormatBool(err1 == nil && rec1.Status == "delivered"),
			strconv.FormatBool(err2 == nil && rec2.Status == "delivered"),
			strconv.FormatBool(rec1.DirectFallback || rec2.DirectFallback),
		})
	}
	w.Flush()
	return w.Error()
}

func runStage8RelayFailures(expID string, n, k, alpha, repsPerMode int, outPath string) error {
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{
		"run_id", "mode", "run", "detect_ms", "switch_ms", "recovery_ms",
		"total_ms", "switched", "recovered", "delivered", "direct_fallback",
	})

	runMode := func(mode string, usePool bool) error {
		for r := 1; r <= repsPerMode; r++ {
			seed, clients, cleanup, err := startInProcessCluster(n, k, alpha, 0, 3)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)

			initiator := clients[0]
			destination := clients[len(clients)-1]
			destContact, err := destination.SelfContact()
			if err != nil {
				cancel()
				cleanup()
				return err
			}

			var activeID [16]byte
			var relayID []byte
			if usePool {
				tuns, err := initiator.EnsurePool(ctx, destContact, false, true, 3)
				if err != nil || len(tuns) < 2 {
					cancel()
					cleanup()
					_ = w.Write([]string{
						fmt.Sprintf("%s-%s-%02d", expID, mode, r), mode, strconv.Itoa(r),
						"0", "0", "0", "0", "false", "false", "false", "false",
					})
					continue
				}
				activeID = tuns[0].ID
				relays := tuns[0].Route.Relays()
				relayID = relays[len(relays)-1].NodeID
			} else {
				tun, _, err := initiator.BuildTunnel(ctx, destContact, false, true)
				if err != nil {
					cancel()
					cleanup()
					_ = w.Write([]string{
						fmt.Sprintf("%s-%s-%02d", expID, mode, r), mode, strconv.Itoa(r),
						"0", "0", "0", "0", "false", "false", "false", "false",
					})
					continue
				}
				activeID = tun.ID
				relays := tun.Route.Relays()
				relayID = relays[len(relays)-1].NodeID
			}

			allNodes := append([]*node.Node{seed}, clients...)
			for _, nd := range allNodes {
				if bytes.Equal(nd.NodeID(), relayID) {
					nd.Stop()
					break
				}
			}

			t0 := time.Now()
			rec, sendErr := initiator.SendMessageVia(ctx, activeID, destContact, fmt.Sprintf("stage8-fail-%s-%d", mode, r))
			totalMs := float64(time.Since(t0).Microseconds()) / 1000.0

			cancel()
			cleanup()

			_ = w.Write([]string{
				fmt.Sprintf("%s-%s-%02d", expID, mode, r),
				mode,
				strconv.Itoa(r),
				fmt.Sprintf("%.3f", rec.DetectMs),
				fmt.Sprintf("%.3f", rec.SwitchMs),
				fmt.Sprintf("%.3f", rec.RecoveryMs),
				fmt.Sprintf("%.3f", totalMs),
				strconv.FormatBool(rec.Switched),
				strconv.FormatBool(rec.Recovered),
				strconv.FormatBool(sendErr == nil && rec.Status == "delivered"),
				strconv.FormatBool(rec.DirectFallback),
			})
		}
		return nil
	}

	if err := runMode("pool_switch", true); err != nil {
		return err
	}
	if err := runMode("rebuild", false); err != nil {
		return err
	}
	w.Flush()
	return w.Error()
}

func mergeRelayProfileCSVs(expID, profileDir, dst string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	wroteHeader := false
	for _, name := range []string{"random.csv", "rating.csv"} {
		rows, err := readCSVRows(filepath.Join(profileDir, name))
		if err != nil || len(rows) < 2 {
			continue
		}
		if !wroteHeader {
			_ = w.Write(append([]string{"run_id"}, rows[0]...))
			wroteHeader = true
		}
		for i, r := range rows[1:] {
			_ = w.Write(append([]string{fmt.Sprintf("%s-%s-%02d", expID, strings.TrimSuffix(name, ".csv"), i+1)}, r...))
		}
	}
	w.Flush()
	return w.Error()
}

func copyCSVWithRunID(expID, src, dst string) error {
	rows, err := readCSVRows(src)
	if err != nil || len(rows) == 0 {
		return err
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if rows[0][0] == "run_id" {
		for _, r := range rows {
			_ = w.Write(r)
		}
	} else {
		_ = w.Write(append([]string{"run_id"}, rows[0]...))
		base := strings.TrimSuffix(filepath.Base(dst), ".csv")
		for i, r := range rows[1:] {
			_ = w.Write(append([]string{fmt.Sprintf("%s-%s-%03d", expID, base, i+1)}, r...))
		}
	}
	w.Flush()
	return w.Error()
}

func readCSVRows(path string) ([][]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return csv.NewReader(f).ReadAll()
}

func copyFileRaw(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func hashAndCountRows(path string) (string, int) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", 0
	}
	sum := sha256.Sum256(b)
	lines := bytes.Count(b, []byte{'\n'})
	if strings.HasSuffix(path, ".csv") && lines > 0 {
		lines--
	}
	return hex.EncodeToString(sum[:]), lines
}

func extractJSONField(body, key, fallback string) string {
	needle := `"` + key + `":`
	idx := strings.Index(body, needle)
	if idx < 0 {
		return fallback
	}
	rest := strings.TrimSpace(body[idx+len(needle):])
	end := strings.IndexAny(rest, ",}\r\n")
	if end < 0 {
		return fallback
	}
	return strings.Trim(strings.TrimSpace(rest[:end]), `"`)
}

func gitInfo() (string, string, bool) {
	commit := "unknown"
	branch := "unknown"
	dirty := false
	if out, err := exec.Command("git", "rev-parse", "HEAD").Output(); err == nil {
		commit = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "status", "--porcelain").Output(); err == nil {
		dirty = len(strings.TrimSpace(string(out))) > 0
	}
	return commit, branch, dirty
}
