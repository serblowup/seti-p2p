package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"seti-p2p/internal/config"
)

// runRelayProfileExperiment compares RandomSelector vs RatingSelector (E7-7)
// on identical N=21, K=4 clusters where 6 relays are stopped after bootstrap.
func runRelayProfileExperiment(n, k, alpha, trials int, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if trials < 10 {
		trials = 30
	}

	// Save the two comparable configurations differing only in tunnel_relay_rating_enabled.
	cfgRandom := config.Default()
	cfgRandom.KBucketSize = k
	cfgRandom.Alpha = alpha
	cfgRandom.NetworkSize = n + 1
	cfgRandom.TunnelRelayRatingEnabled = false
	if err := writeJSON(filepath.Join(outDir, "config-random.json"), cfgRandom); err != nil {
		return err
	}
	cfgRating := cfgRandom
	cfgRating.TunnelRelayRatingEnabled = true
	if err := writeJSON(filepath.Join(outDir, "config-rating.json"), cfgRating); err != nil {
		return err
	}

	type modeStats struct {
		mode            string
		trials          int
		buildOK         int
		deliverOK       int
		degradedPicked  int
		totalRelaysPick int
		durs            []float64
	}

	runMode := func(useRating bool) (modeStats, error) {
		mode := "random"
		if useRating {
			mode = "rating"
		}
		st := modeStats{mode: mode, trials: trials}

		_, clients, cleanup, err := startInProcessCluster(n, k, alpha, 0, 3)
		if err != nil {
			return st, err
		}
		defer cleanup()

		initiator := clients[0]
		destination := clients[len(clients)-1]
		destContact, err := destination.SelfContact()
		if err != nil {
			return st, err
		}

		// Stop 6 intermediate relays after bootstrap so they remain in routing tables as degraded/failed nodes.
		degradedSet := make(map[string]bool)
		degradedCount := 6
		if len(clients)-2 < degradedCount {
			degradedCount = (len(clients) - 2) / 3
		}
		for i := 1; i <= degradedCount; i++ {
			degradedSet[string(clients[i].NodeID())] = true
			clients[i].Stop()
		}
		time.Sleep(250 * time.Millisecond)

		f, err := os.Create(filepath.Join(outDir, mode+".csv"))
		if err != nil {
			return st, err
		}
		defer f.Close()
		w := csv.NewWriter(f)
		_ = w.Write([]string{
			"trial", "mode", "build_ok", "delivered", "degraded_relays_in_route",
			"duration_ms", "tunnel_id",
		})

		ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
		defer cancel()

		for tr := 1; tr <= trials; tr++ {
			t0 := time.Now()
			tun, slog, berr := initiator.BuildTunnel(ctx, destContact, useRating, false)
			degradedInRoute := 0
			for _, id := range slog.Accepted {
				st.totalRelaysPick++
				if degradedSet[string(id)] {
					degradedInRoute++
					st.degradedPicked++
				}
			}
			buildOK := berr == nil && tun != nil
			delivered := false
			tidHex := ""
			if buildOK {
				st.buildOK++
				tidHex = hex.EncodeToString(tun.ID[:4])
				rec, serr := initiator.SendMessageVia(ctx, tun.ID, destContact, fmt.Sprintf("profile-%s-%d", mode, tr))
				if serr == nil && rec.Status == "delivered" && !rec.DirectFallback {
					delivered = true
					st.deliverOK++
				}
				_ = initiator.CloseTunnel(ctx, tun.ID)
			}
			durMs := time.Since(t0).Milliseconds()
			st.durs = append(st.durs, float64(durMs))
			_ = w.Write([]string{
				strconv.Itoa(tr),
				mode,
				strconv.FormatBool(buildOK),
				strconv.FormatBool(delivered),
				strconv.Itoa(degradedInRoute),
				strconv.FormatInt(durMs, 10),
				tidHex,
			})
			w.Flush()
		}
		return st, nil
	}

	randStats, err := runMode(false)
	if err != nil {
		return err
	}
	rateStats, err := runMode(true)
	if err != nil {
		return err
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("stage=7 E7-7 relay profiling comparison (N=%d, K=%d, degraded_relays=6, trials=%d)\n\n", n+1, k, trials))
	sb.WriteString("mode    trials  build_ok  deliver_ok  degraded_pick_pct  dur_med_ms  dur_mean_ms  dur_p95_ms\n")
	for _, s := range []modeStats{randStats, rateStats} {
		degPct := 0.0
		if s.totalRelaysPick > 0 {
			degPct = float64(s.degradedPicked) / float64(s.totalRelaysPick) * 100.0
		}
		sb.WriteString(fmt.Sprintf("%-6s  %6d  %2d/%-5d  %2d/%-7d  %16.1f%%  %10.1f  %11.1f  %10.1f\n",
			s.mode, s.trials,
			s.buildOK, s.trials,
			s.deliverOK, s.trials,
			degPct,
			percentile(s.durs, 50), sliceMean(s.durs), percentile(s.durs, 95),
		))
	}
	_ = bytes.Equal
	if err := os.WriteFile(filepath.Join(outDir, "comparison.txt"), []byte(sb.String()), 0o644); err != nil {
		return err
	}
	fmt.Print(sb.String())
	return nil
}
