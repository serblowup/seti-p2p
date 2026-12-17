package main

import (
	"context"
	"crypto/rand"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// runFileTransferExperiment executes E7-4 goodput benchmark across 4 file sizes
// (1 KiB, 64 KiB, 256 KiB, 1 MiB) with reps transfers per size over a 3-relay E2E tunnel.
func runFileTransferExperiment(n, k, alpha, reps int, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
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

	tun, _, err := initiator.BuildTunnel(ctx, destContact, false, true)
	if err != nil {
		return fmt.Errorf("BuildTunnel e2e: %w", err)
	}

	f, err := os.Create(filepath.Join(outDir, "file-transfer.csv"))
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	_ = w.Write([]string{
		"size_label", "run", "file_size_bytes", "chunks", "wire_bytes",
		"duration_ms", "goodput_kbps", "overhead_ratio", "sha256_ok", "status",
	})

	sizes := []struct {
		label string
		bytes int
	}{
		{"1KiB", 1024},
		{"64KiB", 64 * 1024},
		{"256KiB", 256 * 1024},
		{"1MiB", 1024 * 1024},
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("stage=7 E7-4 file transfer over 3-relay E2E tunnel (N=%d, K=%d, reps=%d)\n\n", n+1, k, reps))
	sb.WriteString("size     runs  ok    dur_med_ms  goodput_med_kbps  goodput_mean_kbps  overhead_mean\n")

	for _, sc := range sizes {
		data := make([]byte, sc.bytes)
		if _, err := rand.Read(data); err != nil {
			return err
		}
		var durs, gputs, ovhs []float64
		okCnt := 0
		for r := 1; r <= reps; r++ {
			fname := fmt.Sprintf("bench_%s_%d.bin", sc.label, r)
			res, err := initiator.SendFileVia(ctx, tun.ID, fname, data)
			ok := err == nil && res.Status == "delivered" && res.SHA256OK
			if ok {
				okCnt++
			}
			durs = append(durs, float64(res.DurationMs))
			gputs = append(gputs, res.GoodputKBps)
			ovhs = append(ovhs, res.OverheadRatio)
			_ = w.Write([]string{
				sc.label,
				strconv.Itoa(r),
				strconv.Itoa(sc.bytes),
				strconv.Itoa(res.Chunks),
				strconv.FormatInt(res.WireBytes, 10),
				strconv.FormatInt(res.DurationMs, 10),
				fmt.Sprintf("%.2f", res.GoodputKBps),
				fmt.Sprintf("%.3f", res.OverheadRatio),
				strconv.FormatBool(res.SHA256OK),
				res.Status,
			})
			w.Flush()
		}
		sb.WriteString(fmt.Sprintf("%-7s  %4d  %d/%-2d  %10.1f  %16.1f  %17.1f  %13.3f\n",
			sc.label, reps, okCnt, reps,
			percentile(durs, 50), percentile(gputs, 50), sliceMean(gputs), sliceMean(ovhs),
		))
	}

	if err := os.WriteFile(filepath.Join(outDir, "file-transfer-summary.txt"), []byte(sb.String()), 0o644); err != nil {
		return err
	}
	fmt.Print(sb.String())
	return nil
}
