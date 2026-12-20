package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
	"seti-p2p/internal/store"
)

type perturbOpts struct {
	CaseNum       int
	Nodes         int
	K             int
	Alpha         int
	Alias         string
	Msg           string
	MsgSize       int
	TargetHex     string
	KillCount     int
	RelayPos      string
	MinRelays     int
	MaxHops       int
	TTLSec        int
	PingTimeoutMs int
	ReadTimeoutMs int
}

func startCustomCluster(nClients, k, alpha, minRelays, maxHops, ttlSec, pingMs, readMs int) (*node.Node, []*node.Node, func(), error) {
	tmpRoot, err := os.MkdirTemp("", "seti-perturb-*")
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
	makeCfg := func(dir string, port uint16, peers []config.Contact) config.Config {
		c := config.Default()
		c.StateDir = dir
		c.ListenHost = "127.0.0.1"
		c.ListenPort = port
		c.KBucketSize = k
		c.Alpha = alpha
		c.TunnelMinRelays = minRelays
		c.TunnelMaxHops = maxHops
		c.TunnelSubnetDiversity = false
		c.TTLSeconds = ttlSec
		c.PingTimeoutMs = pingMs
		c.ReadTimeoutMs = readMs
		c.NetworkSize = nClients + 1
		c.BootstrapPeers = peers
		return c
	}

	seed, err := node.New(makeCfg(filepath.Join(tmpRoot, "seed"), seedPort, nil))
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
		nd, err := node.New(makeCfg(
			filepath.Join(tmpRoot, fmt.Sprintf("node-%02d", i+1)),
			p,
			[]config.Contact{{NodeID: seedHex, Host: "127.0.0.1", Port: seedPort}},
		))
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
			return nil, nil, nil, err
		}
		clients = append(clients, nd)
	}
	time.Sleep(1200 * time.Millisecond)
	return seed, clients, cleanup, nil
}

func runPerturb(o perturbOpts) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	switch o.CaseNum {
	case 1:
		_, clients, cleanup, err := startCustomCluster(o.Nodes-1, o.K, o.Alpha, o.MinRelays, o.MaxHops, o.TTLSec, o.PingTimeoutMs, o.ReadTimeoutMs)
		if err != nil {
			return err
		}
		defer cleanup()
		owner := clients[0]
		reader := clients[len(clients)-1]
		rec, err := owner.BuildSelfRecord()
		if err != nil {
			return err
		}
		putRes, err := owner.PutAlias(ctx, o.Alias, rec)
		if err != nil {
			return err
		}
		got, ok, err := reader.GetAlias(ctx, o.Alias)
		if err != nil {
			return err
		}
		fmt.Printf("[menu 1] alias=%q key=%x replicas=%d acks=%d put_ok=%v find_value_ok=%v seq=%d owner_match=%v\n",
			o.Alias, putRes.Key[:8], putRes.Replicas, putRes.Acks, putRes.Success, ok, got.SequenceNumber, ok && bytes.Equal(got.NodeID, owner.NodeID()))
		return nil

	case 2:
		_, clients, cleanup, err := startCustomCluster(o.Nodes, o.K, o.Alpha, o.MinRelays, o.MaxHops, o.TTLSec, o.PingTimeoutMs, o.ReadTimeoutMs)
		if err != nil {
			return err
		}
		defer cleanup()
		initNode := clients[0]
		destNode := clients[len(clients)-1]
		destC, _ := destNode.SelfContact()
		tun, _, err := initNode.BuildTunnel(ctx, destC, false, true)
		if err != nil {
			return err
		}
		rec1, err1 := initNode.SendMessageVia(ctx, tun.ID, destC, o.Msg)
		fmt.Printf("[menu 2] custom_msg len=%d status=%s direct_fallback=%v err=%v\n", len(o.Msg), rec1.Status, rec1.DirectFallback, err1)
		big := strings.Repeat("A", o.MsgSize)
		rec2, err2 := initNode.SendMessageVia(ctx, tun.ID, destC, big)
		fmt.Printf("[menu 2] sized_msg len=%d status=%s err=%v\n", len(big), rec2.Status, err2)
		over := strings.Repeat("B", 70000)
		rec3, err3 := initNode.SendMessageVia(ctx, tun.ID, destC, over)
		fmt.Printf("[menu 2] oversized_msg len=%d status=%s rejected=%v err=%v\n", len(over), rec3.Status, err3 != nil, err3)
		return nil

	case 3, 4, 6:
		_, clients, cleanup, err := startCustomCluster(o.Nodes-1, o.K, o.Alpha, o.MinRelays, o.MaxHops, o.TTLSec, o.PingTimeoutMs, o.ReadTimeoutMs)
		if err != nil {
			return err
		}
		defer cleanup()
		initiator := clients[0]
		var target []byte
		label := "existing"
		if o.TargetHex == "missing" || o.TargetHex == "random" {
			target = make([]byte, 32)
			_, _ = rand.Read(target)
			label = "missing_random"
		} else if o.TargetHex != "" {
			b, err := hex.DecodeString(o.TargetHex)
			if err != nil || len(b) != 32 {
				return fmt.Errorf("invalid target hex: %q", o.TargetHex)
			}
			target = b
			label = "custom"
		} else {
			target = clients[len(clients)-1].NodeID()
		}
		res, err := initiator.Lookup(ctx, target)
		if err != nil {
			return err
		}
		fmt.Printf("[menu %d] N=%d K=%d ALPHA=%d target_kind=%s target=%x table=%d success=%v rpcs=%d iters=%d timeouts=%d closest=%d dur=%dms\n",
			o.CaseNum, o.Nodes, o.K, o.Alpha, label, target[:4], initiator.TableSize(), res.Success, res.RPCs, res.Iterations, res.Timeouts, len(res.Closest), res.DurationMs)
		return nil

	case 5:
		seed, clients, cleanup, err := startCustomCluster(o.Nodes-1, o.K, o.Alpha, o.MinRelays, o.MaxHops, o.TTLSec, o.PingTimeoutMs, o.ReadTimeoutMs)
		if err != nil {
			return err
		}
		defer cleanup()
		_ = seed
		initiator := clients[0]
		victim := clients[len(clients)/2]
		target := clients[len(clients)-1].NodeID()
		victim.Stop()
		t0 := time.Now()
		res, err := initiator.Lookup(ctx, target)
		if err != nil {
			return err
		}
		fmt.Printf("[menu 5] ping_timeout=%dms read_timeout=%dms killed=%x success=%v rpcs=%d iters=%d timeouts=%d dur=%dms\n",
			o.PingTimeoutMs, o.ReadTimeoutMs, victim.NodeID()[:4], res.Success, res.RPCs, res.Iterations, res.Timeouts, time.Since(t0).Milliseconds())
		return nil

	case 7, 8:
		seed, clients, cleanup, err := startCustomCluster(o.Nodes-1, o.K, o.Alpha, o.MinRelays, o.MaxHops, o.TTLSec, o.PingTimeoutMs, o.ReadTimeoutMs)
		if err != nil {
			return err
		}
		defer cleanup()
		owner := clients[0]
		reader := clients[len(clients)-1]
		rec, err := owner.BuildSelfRecord()
		if err != nil {
			return err
		}
		putRes, err := owner.Put(ctx, rec)
		if err != nil {
			return err
		}
		allNodes := append([]*node.Node{seed}, clients...)
		killed := 0
		if o.CaseNum == 8 {
			for _, stC := range putRes.StoredAt {
				if killed >= o.KillCount {
					break
				}
				for _, nd := range allNodes {
					if bytes.Equal(nd.NodeID(), stC.NodeID) && !bytes.Equal(nd.NodeID(), reader.NodeID()) {
						nd.Stop()
						killed++
						break
					}
				}
			}
		}
		key, _ := rec.Key()
		got, ok, err := reader.Get(ctx, key)
		seq := uint64(0)
		if ok && got != nil {
			seq = got.SequenceNumber
		}
		fmt.Printf("[menu %d] R=%d ack_threshold=%d replicas=%d acks=%d killed_keepers=%d find_value_ok=%v seq=%d err=%v\n",
			o.CaseNum, node.ReplicationFactor, node.StoreAckThreshold, putRes.Replicas, putRes.Acks, killed, ok, seq, err)
		return nil

	case 9, 10:
		seed, clients, cleanup, err := startCustomCluster(o.Nodes, o.K, o.Alpha, o.MinRelays, o.MaxHops, o.TTLSec, o.PingTimeoutMs, o.ReadTimeoutMs)
		if err != nil {
			return err
		}
		defer cleanup()
		initiator := clients[0]
		destination := clients[len(clients)-1]
		destC, _ := destination.SelfContact()
		tuns, err := initiator.EnsurePool(ctx, destC, false, true, 3)
		if err != nil || len(tuns) == 0 {
			return fmt.Errorf("ensure pool: %v", err)
		}
		tun := tuns[0]
		relays := tun.Route.Relays()
		var killID []byte
		killRole := "destination"
		if o.CaseNum == 9 {
			idx := len(relays) - 1
			if o.RelayPos == "first" {
				idx = 0
			} else if o.RelayPos == "middle" && len(relays) >= 2 {
				idx = len(relays) / 2
			}
			killID = relays[idx].NodeID
			killRole = fmt.Sprintf("relay_%s(idx=%d)", o.RelayPos, idx)
		} else {
			killID = destination.NodeID()
		}
		for _, nd := range append([]*node.Node{seed}, clients...) {
			if bytes.Equal(nd.NodeID(), killID) {
				nd.Stop()
				break
			}
		}
		t0 := time.Now()
		rec, sendErr := initiator.SendMessageVia(ctx, tun.ID, destC, o.Msg)
		fmt.Printf("[menu %d] killed=%s(%x) old_tun=%x new_tun=%x status=%s recovered=%v switched=%v direct_fallback=%v detect=%.2fms recovery=%.2fms total=%dms err=%v\n",
			o.CaseNum, killRole, killID[:4], tun.ID[:4], rec.TunnelID[:4], rec.Status, rec.Recovered, rec.Switched, rec.DirectFallback, rec.DetectMs, rec.RecoveryMs, time.Since(t0).Milliseconds(), sendErr)
		return nil

	case 11:
		_, clients, cleanup, err := startCustomCluster(o.Nodes, o.K, o.Alpha, o.MinRelays, o.MaxHops, o.TTLSec, o.PingTimeoutMs, o.ReadTimeoutMs)
		if err != nil {
			return err
		}
		defer cleanup()
		initiator := clients[0]
		destC, _ := clients[len(clients)-1].SelfContact()
		t0 := time.Now()
		tun, _, err := initiator.BuildTunnel(ctx, destC, false, true)
		if err != nil {
			return err
		}
		rec, err := initiator.SendMessageVia(ctx, tun.ID, destC, o.Msg)
		fmt.Printf("[menu 11] min_relays=%d max_hops=%d actual_relays=%d hops=%d status=%s direct_fallback=%v dur=%dms err=%v\n",
			o.MinRelays, o.MaxHops, len(tun.Route.Relays()), len(tun.Route.Path), rec.Status, rec.DirectFallback, time.Since(t0).Milliseconds(), err)
		return nil

	case 15:
		_, clients, cleanup, err := startCustomCluster(o.Nodes-1, o.K, o.Alpha, o.MinRelays, o.MaxHops, o.TTLSec, o.PingTimeoutMs, o.ReadTimeoutMs)
		if err != nil {
			return err
		}
		defer cleanup()
		owner := clients[0]
		reader := clients[len(clients)-1]
		rec, err := owner.BuildSelfRecord()
		if err != nil {
			return err
		}
		if _, err := owner.Put(ctx, rec); err != nil {
			return err
		}
		key, _ := rec.Key()
		_, okBefore, _ := reader.Get(ctx, key)
		owner.Stop()
		wait := time.Duration(o.TTLSec+2) * time.Second
		fmt.Printf("[menu 15] ttl=%ds before_expiry_found=%v waiting=%v...\n", o.TTLSec, okBefore, wait)
		time.Sleep(wait)
		_, okAfter, _ := reader.Get(ctx, key)
		_ = store.ErrRecordExpired
		fmt.Printf("[menu 15] after_expiry_found=%v (expected false)\n", okAfter)
		return nil

	case 16:
		seed, clients, cleanup, err := startCustomCluster(o.Nodes-1, o.K, o.Alpha, o.MinRelays, o.MaxHops, o.TTLSec, o.PingTimeoutMs, o.ReadTimeoutMs)
		if err != nil {
			return err
		}
		defer cleanup()
		_ = clients
		tmpDir, err := os.MkdirTemp("", "seti-new-join-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmpDir)
		p, _ := allocFreePort()
		seedC, _ := seed.SelfContact()
		c := config.Default()
		c.StateDir = tmpDir
		c.ListenHost = "127.0.0.1"
		c.ListenPort = p
		c.KBucketSize = o.K
		c.Alpha = o.Alpha
		c.BootstrapPeers = []config.Contact{{NodeID: hex.EncodeToString(seed.NodeID()), Host: seedC.Host, Port: seedC.Port}}
		newNode, err := node.New(c)
		if err != nil {
			return err
		}
		if err := newNode.Start(ctx); err != nil {
			return err
		}
		defer newNode.Stop()
		t0 := time.Now()
		if err := newNode.Bootstrap(ctx); err != nil {
			return err
		}
		fmt.Printf("[menu 16] new_node=%x joined via pinned seed=%x table_contacts=%d dur=%dms\n",
			newNode.NodeID()[:4], seed.NodeID()[:4], newNode.TableSize(), time.Since(t0).Milliseconds())
		return nil

	default:
		return fmt.Errorf("unsupported perturb case %d", o.CaseNum)
	}
}
