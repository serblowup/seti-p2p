package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
	"seti-p2p/internal/store"
)

func main() {
	var (
		cfgPath      = flag.String("config", "", "path to JSON config (empty = defaults + env)")
		dumpDir      = flag.String("dump-dir", "", "directory for routing table dumps (empty = disabled)")
		dumpInterval = flag.Duration("dump-interval", 0, "periodic dump interval (0 = only initial dump)")
		lookupHex    = flag.String("lookup", "", "hex NodeID to run FIND_NODE after bootstrap (overrides SETI_LOOKUP_TARGET)")
		readyFile    = flag.String("ready-file", "", "touch this file once bootstrap completes")
		bootDelay    = flag.Duration("boot-delay", 200*time.Millisecond, "delay before bootstrap to let listener settle")
		putRecordHex = flag.String("put-record", "", "hex-encoded JSON NodeRecord to publish via DHT after bootstrap")
		getKeyHex    = flag.String("get-key", "", "hex DHT key to fetch via FIND_VALUE after bootstrap")
		publishSelf  = flag.Bool("publish-self", false, "build a signed NodeRecord for this node and publish it via DHT")
		getAlias     = flag.String("get-alias", "", "alias to fetch via FIND_VALUE after bootstrap")

		buildTunnelTo = flag.String("build-tunnel", "", "hex NodeID to build a tunnel to after bootstrap")
		sendMessageTo = flag.String("send-message-to", "", "hex NodeID to send one APP_MESSAGE to")
		messageText   = flag.String("message-text", "", "message body when -send-message-to is set")
		sendViaTunnel = flag.String("send-via-tunnel", "", "hex tunnel_id to send one payload through")
		messageHex    = flag.String("message-hex", "", "hex payload for -send-via-tunnel")
		tunnelStats   = flag.String("tunnel-stats", "", "path to write tunnel snapshots as JSON")
		requireE2E    = flag.Bool("require-e2e", false, "fail if end-to-end session is not established")
		tunnelExper   = flag.Bool("tunnel-experiment", false, "enable experiment-mode logging to results/5")
		sendFilePath  = flag.String("send-file", "", "local file path to transfer over E2E tunnel")
		sendFileTo    = flag.String("send-file-to", "", "hex NodeID of file transfer recipient")
	)
	flag.Parse()

	log.SetFlags(log.LstdFlags | log.Lmicroseconds)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	nd, err := node.New(cfg)
	if err != nil {
		log.Fatalf("node: %v", err)
	}

	log.Printf("node id: %s", hex.EncodeToString(nd.NodeID()))

	ctx, cancel := signal.NotifyContext(context.Background(),
		syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if err := nd.Start(ctx); err != nil {
		log.Fatalf("start: %v", err)
	}

	select {
	case <-ctx.Done():
		nd.Stop()
		return
	case <-time.After(*bootDelay):
	}

	if err := nd.Bootstrap(ctx); err != nil {
		log.Printf("bootstrap: %v", err)
	}

	if len(cfg.BootstrapPeers) == 0 && nd.TableSize() > 0 {
		res, err := nd.Lookup(ctx, nd.NodeID())
		if err != nil {
			log.Printf("seed self-lookup: %v", err)
		} else {
			log.Printf("seed self-lookup done: success=%v rpcs=%d iters=%d closest=%d",
				res.Success, res.RPCs, res.Iterations, len(res.Closest))
		}
	}

	log.Printf("node ready, table=%d contacts", nd.TableSize())

	if *dumpDir != "" {
		prefix := fmt.Sprintf("routing-%s", shortHex(nd.NodeID(), 4))
		initial := filepath.Join(*dumpDir, prefix+"-initial.json")
		if err := nd.DumpRoutingTable(initial); err != nil {
			log.Printf("dump: %v", err)
		} else {
			log.Printf("routing table dumped to %s", initial)
		}
		if *dumpInterval > 0 {
			go periodicDump(ctx, nd, *dumpDir, prefix, *dumpInterval)
		}
	}

	if *readyFile != "" {
		_ = os.MkdirAll(filepath.Dir(*readyFile), 0o755)
		_ = os.WriteFile(*readyFile, []byte(hex.EncodeToString(nd.NodeID())), 0o644)
	}

	lookupTarget := *lookupHex
	if lookupTarget == "" {
		lookupTarget = os.Getenv("SETI_LOOKUP_TARGET")
	}
	if lookupTarget != "" {
		target, err := hex.DecodeString(lookupTarget)
		if err != nil || len(target) != 32 {
			log.Printf("lookup: invalid hex NodeID (want 64 hex chars, got %q)", lookupTarget)
		} else {
			select {
			case <-ctx.Done():
				nd.Stop()
				return
			case <-time.After(500 * time.Millisecond):
			}
			runLookup(ctx, nd, target)
		}
	}

	if *publishSelf {
		rec, err := nd.BuildSelfRecord()
		if err != nil {
			log.Printf("publish-self: %v", err)
		} else {
			key, _ := rec.Key()
			log.Printf("publish-self: key=%x seq=%d expires_at=%d",
				key, rec.SequenceNumber, rec.ExpiresAt)
			res, err := nd.Put(ctx, rec)
			if err != nil {
				log.Printf("publish-self: put: %v", err)
			} else {
				log.Printf("publish-self: replicas=%d acks=%d success=%v duration=%dms",
					res.Replicas, res.Acks, res.Success, res.DurationMs)
			}
		}
	}

	if *putRecordHex != "" {
		rec, err := decodeHexRecord(*putRecordHex)
		if err != nil {
			log.Printf("put-record: %v", err)
		} else {
			res, err := nd.Put(ctx, rec)
			if err != nil {
				log.Printf("put-record: %v", err)
			} else {
				log.Printf("put-record: key=%x replicas=%d acks=%d success=%v",
					res.Key, res.Replicas, res.Acks, res.Success)
			}
		}
	}

	if *getKeyHex != "" {
		key, err := hex.DecodeString(*getKeyHex)
		if err != nil || len(key) != 32 {
			log.Printf("get-key: invalid hex key %q", *getKeyHex)
		} else if nd.TableSize() == 0 {
			log.Printf("get-key: not found (empty routing table)")
		} else {
			rec, ok, err := nd.Get(ctx, key)
			if err != nil {
				log.Printf("get-key: %v", err)
			} else if !ok {
				log.Printf("get-key: not found")
			} else {
				log.Printf("get-key: found seq=%d addresses=%v", rec.SequenceNumber, rec.Addresses)
			}
		}
	}

	if *getAlias != "" {
		rec, ok, err := nd.GetAlias(ctx, *getAlias)
		if err != nil {
			log.Printf("get-alias: %v", err)
		} else if !ok {
			log.Printf("get-alias: not found")
		} else {
			log.Printf("get-alias: found node=%x seq=%d addresses=%v",
				rec.NodeID[:4], rec.SequenceNumber, rec.Addresses)
		}
	}

	if *buildTunnelTo != "" {
		target, err := hex.DecodeString(*buildTunnelTo)
		if err != nil || len(target) != 32 {
			log.Printf("build-tunnel: invalid hex NodeID")
		} else if res, err := nd.Lookup(ctx, target); err != nil {
			log.Printf("build-tunnel: lookup: %v", err)
		} else if len(res.Closest) == 0 {
			log.Printf("build-tunnel: no candidates")
		} else {
			dest := res.Closest[0]
			t, slog, err := nd.BuildTunnel(ctx, dest, cfg.TunnelRelayRatingEnabled, *requireE2E)
			if err != nil {
				log.Printf("build-tunnel: %v", err)
			} else {
				log.Printf("build-tunnel: id=%x hops=%d mode=%s accepted=%d rejected=%d",
					t.ID, len(t.Route.Path), slog.Mode, len(slog.Accepted), len(slog.Rejected))
			}
		}
	}

	if *sendMessageTo != "" && *messageText != "" {
		target, err := hex.DecodeString(*sendMessageTo)
		if err != nil || len(target) != 32 {
			log.Printf("send-message-to: invalid hex NodeID")
		} else if res, err := nd.Lookup(ctx, target); err != nil {
			log.Printf("send-message-to: lookup: %v", err)
		} else if len(res.Closest) == 0 {
			log.Printf("send-message-to: no candidates")
		} else {
			dest := res.Closest[0]
			rec, err := nd.SendMessage(ctx, dest, *messageText, *requireE2E)
			if err != nil {
				log.Printf("send-message-to: %v", err)
			} else {
				log.Printf("send-message-to: message_id=%x tunnel=%x status=%s direct_fallback=%v",
					rec.MessageID[:4], rec.TunnelID[:4], rec.Status, rec.DirectFallback)
			}
		}
	}

	if *sendViaTunnel != "" {
		tidRaw, err := hex.DecodeString(*sendViaTunnel)
		if err != nil || len(tidRaw) != 16 {
			log.Printf("send-via-tunnel: invalid hex tunnel_id")
		} else {
			body, err := hex.DecodeString(*messageHex)
			if err != nil {
				log.Printf("send-via-tunnel: invalid payload hex")
			} else {
				var tid [16]byte
				copy(tid[:], tidRaw)
				if err := nd.SendViaTunnel(ctx, tid, body); err != nil {
					log.Printf("send-via-tunnel: %v", err)
				} else {
					log.Printf("send-via-tunnel: sent %d bytes via %x", len(body), tid[:4])
				}
			}
		}
	}

	if *sendFilePath != "" && *sendFileTo != "" {
		target, err := hex.DecodeString(*sendFileTo)
		if err != nil || len(target) != 32 {
			log.Printf("send-file: invalid hex NodeID")
		} else if res, err := nd.Lookup(ctx, target); err != nil {
			log.Printf("send-file: lookup: %v", err)
		} else if len(res.Closest) == 0 {
			log.Printf("send-file: no candidates")
		} else {
			dest := res.Closest[0]
			fres, err := nd.SendFile(ctx, dest, *sendFilePath, *requireE2E)
			if err != nil {
				log.Printf("send-file: %v", err)
			} else {
				log.Printf("send-file: transfer_id=%x file=%q size=%d chunks=%d goodput_kbps=%.1f sha256_ok=%v status=%s",
					fres.TransferID[:4], fres.FileName, fres.FileSize, fres.Chunks, fres.GoodputKBps, fres.SHA256OK, fres.Status)
			}
		}
	}

	if *tunnelStats != "" {
		snaps := nd.TunnelSnapshots()
		b, err := json.MarshalIndent(snaps, "", "  ")
		if err != nil {
			log.Printf("tunnel-stats: marshal: %v", err)
		} else if err := os.WriteFile(*tunnelStats, b, 0o644); err != nil {
			log.Printf("tunnel-stats: write: %v", err)
		} else {
			log.Printf("tunnel-stats: wrote %d tunnels to %s", len(snaps), *tunnelStats)
		}
	}
	_ = tunnelExper

	go watchLookupTrigger(ctx, nd, cfg.StateDir)

	<-ctx.Done()
	nd.Stop()
	log.Printf("shutting down")
}

func periodicDump(ctx context.Context, nd *node.Node, dir, prefix string, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			path := filepath.Join(dir,
				fmt.Sprintf("%s-%d.json", prefix, time.Now().UnixMilli()))
			if err := nd.DumpRoutingTable(path); err != nil {
				log.Printf("periodic dump: %v", err)
			}
		}
	}
}

func watchLookupTrigger(ctx context.Context, nd *node.Node, stateDir string) {
	trigger := filepath.Join(stateDir, "lookup.trigger")
	done := filepath.Join(stateDir, "lookup.done")
	invalid := filepath.Join(stateDir, "lookup.done.invalid")

	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			raw, err := os.ReadFile(trigger)
			if err != nil {
				continue
			}
			target, err := hex.DecodeString(string(bytes.TrimSpace(raw)))
			if err != nil || len(target) != 32 {
				log.Printf("lookup trigger: invalid hex %q", string(raw))
				_ = os.Rename(trigger, invalid)
				continue
			}
			runLookup(ctx, nd, target)
			_ = os.Rename(trigger, done)
		}
	}
}

func runLookup(ctx context.Context, nd *node.Node, target []byte) {
	res, err := nd.Lookup(ctx, target)
	if err != nil {
		log.Printf("lookup: %v", err)
		return
	}
	log.Printf("lookup target=%s success=%v rpcs=%d iters=%d timeouts=%d duration=%dms closest=%d",
		shortHex(target, 4), res.Success, res.RPCs, res.Iterations,
		res.Timeouts, res.DurationMs, len(res.Closest))
	for _, c := range res.Closest {
		log.Printf("  closest: %s @ %s:%d", shortHex(c.NodeID, 4), c.Host, c.Port)
	}
}

func decodeHexRecord(s string) (*store.NodeRecord, error) {
	raw, err := hex.DecodeString(s)
	if err != nil {
		return nil, err
	}
	var rec store.NodeRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func shortHex(b []byte, n int) string {
	if len(b) < n {
		n = len(b)
	}
	return hex.EncodeToString(b[:n])
}
