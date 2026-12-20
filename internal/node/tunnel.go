package node

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/security"
	"seti-p2p/internal/transport"
	"seti-p2p/internal/tunnel"
	"sync"
	"time"
)

type NodeTunnelState struct {
	mu       sync.RWMutex
	manager  *tunnel.Manager
	profiles *tunnel.ProfileStore
	dedup    *tunnel.DedupCache
}

func (n *Node) initTunnel() {
	profiles := tunnel.NewProfileStore()
	cfg := tunnel.BuildConstraints{
		MinRelays:     n.cfg.TunnelMinRelays,
		MaxHops:       uint8(n.cfg.TunnelMaxHops),
		TTL:           time.Duration(n.cfg.TunnelTTLSeconds) * time.Second,
		AckTimeout:    time.Duration(n.cfg.TunnelAckTimeoutMs) * time.Millisecond,
		RatingEnabled: n.cfg.TunnelRelayRatingEnabled,
		SubnetDiverse: n.cfg.TunnelSubnetDiversity,
	}
	mgr := tunnel.NewManager(n.nodeID, n.rpcClient, profiles, cfg)
	mgr.SetLookup(func(ctx context.Context, target []byte) (tunnel.LookupResult, error) {
		res, err := n.Lookup(ctx, target)
		if err != nil {
			return tunnel.LookupResult{}, err
		}
		k := n.cfg.KBucketSize * 4
		extraTarget := n.table.Nearest(target, k)
		extraSelf := n.table.Nearest(n.nodeID, k)
		extra := mergeRoutingContacts(extraTarget, extraSelf)
		return tunnel.LookupResult{
			Closest:    res.Closest,
			Discovered: res.Discovered,
			Extra:      extra,
		}, nil
	})
	n.tunnelMgr = mgr
	n.tunnelProfiles = profiles
	n.tunnelDedup = tunnel.NewDedupCache(4096)
	n.tunnelIncoming = make(map[[16]byte]*tunnel.TunnelConn)
	n.tunnelIncomingHS = make(map[[16]byte]*tunnel.TunnelConn)
}

func mergeRoutingContacts(groups ...[]routing.Contact) []routing.Contact {
	seen := make(map[string]struct{})
	var out []routing.Contact
	for _, g := range groups {
		for _, c := range g {
			if len(c.NodeID) != 32 {
				continue
			}
			k := string(c.NodeID)
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, c)
		}
	}
	return out
}

func (n *Node) baseContext() context.Context {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.baseCtx == nil {
		return context.Background()
	}
	return n.baseCtx
}

func (n *Node) tunnelManager() *tunnel.Manager { return n.tunnelMgr }

func (n *Node) BuildTunnel(ctx context.Context, destination routing.Contact, useRating bool, requireE2E bool) (*tunnel.Tunnel, tunnel.SelectorLog, error) {
	return n.BuildTunnelExcluding(ctx, destination, useRating, requireE2E, nil)
}

func (n *Node) BuildTunnelExcluding(ctx context.Context, destination routing.Contact, useRating bool, requireE2E bool, exclude []byte) (*tunnel.Tunnel, tunnel.SelectorLog, error) {
	self, err := n.SelfContact()
	if err != nil {
		return nil, tunnel.SelectorLog{}, err
	}
	var sel tunnel.Selector
	if useRating {
		sel = &tunnel.RatingSelector{SubnetDiversity: n.cfg.TunnelSubnetDiversity, MinScore: 0.0}
	} else {
		sel = &tunnel.RandomSelector{SubnetDiversity: n.cfg.TunnelSubnetDiversity}
	}
	var slog tunnel.SelectorLog
	t, err := n.tunnelMgr.Build(ctx, self, destination, sel, &slog, exclude)
	if err != nil {
		return nil, slog, err
	}
	buildStart := time.Now()
	if err := n.sendTunnelBuild(ctx, self, t, destination); err != nil {
		// Record relay failure in ProfileStore so RatingSelector penalizes failing hops.
		now := time.Now()
		var he *transport.HopError
		if errors.As(err, &he) && len(he.NodeID) == 32 {
			n.tunnelProfiles.Update(he.NodeID, func(p *tunnel.RelayProfile) {
				p.OnFailure(now)
			})
		} else {
			for _, relay := range t.Route.Relays() {
				n.tunnelProfiles.Update(relay.NodeID, func(p *tunnel.RelayProfile) {
					p.Subnet = tunnel.SubnetOf(relay.Host)
					p.OnFailure(now)
				})
			}
		}
		_, _ = t.ApplyEvent(tunnel.EventBuildFail)
		return nil, slog, err
	}
	buildLatMs := float64(time.Since(buildStart).Milliseconds())
	now := time.Now()
	for _, relay := range t.Route.Relays() {
		n.tunnelProfiles.Update(relay.NodeID, func(p *tunnel.RelayProfile) {
			p.Subnet = tunnel.SubnetOf(relay.Host)
			p.OnSuccess(buildLatMs, now)
		})
	}
	if requireE2E {
		conn := tunnel.NewTunnelConn(n.baseCtx, t.ID, n.tunnelMgr, tunnel.TunnelKindHandshake, protocol.TunnelDirForward)
		n.mu.Lock()
		n.tunnelIncomingHS[t.ID] = conn
		n.mu.Unlock()

		sess, err := tunnel.BuildE2EClient(ctx, t.ID, n.tunnelMgr, n.id.Priv, destination.NodeID, conn)
		if err != nil {
			n.mu.Lock()
			delete(n.tunnelIncomingHS, t.ID)
			n.mu.Unlock()
			_, _ = t.ApplyEvent(tunnel.EventBuildFail)
			return nil, slog, fmt.Errorf("tunnel e2e: %w", err)
		}
		n.mu.Lock()
		delete(n.tunnelIncomingHS, t.ID)
		n.mu.Unlock()
		t.SetE2ESession(sess)
	}
	n.tunnelMgr.AddToPool(t)
	n.recordSelectorLog(t.ID, slog)
	log.Printf("tunnel %x: built hops=%d relays=%d mode=%s e2e=%v exclude=%x",
		t.ID[:4], len(t.Route.Path), len(t.Route.Path)-1, slog.Mode, requireE2E, shortID(exclude))
	return t, slog, nil
}

func (n *Node) EnsurePool(ctx context.Context, destination routing.Contact, useRating bool, requireE2E bool, size int) ([]*tunnel.Tunnel, error) {
	if size < 1 {
		size = 1
	}
	current := n.tunnelMgr.PoolSize()
	out := make([]*tunnel.Tunnel, 0, size)
	for i := current; i < size; i++ {
		t, _, err := n.BuildTunnelExcluding(ctx, destination, useRating, requireE2E, nil)
		if err != nil {
			if len(out) == 0 {
				return out, err
			}
			break
		}
		out = append(out, t)
	}
	return out, nil
}

func (n *Node) ActiveTunnelFromPool() (*tunnel.Tunnel, bool) {
	return n.tunnelMgr.ActiveFromPool()
}

func (n *Node) StandbyTunnels() []*tunnel.Tunnel {
	return n.tunnelMgr.StandbyFromPool()
}

type selectorLogRecord struct {
	TunnelID   string              `json:"tunnel_id"`
	Mode       string              `json:"mode"`
	Candidates int                 `json:"candidates"`
	Accepted   []string            `json:"accepted"`
	Rejected   []selectorLogReject `json:"rejected"`
	N          int                 `json:"n"`
	K          int                 `json:"k"`
	Alpha      int                 `json:"alpha"`
	RecordedAt int64               `json:"recorded_at_ms"`
}

type selectorLogReject struct {
	NodeID string `json:"node_id"`
	Reason string `json:"reason"`
}

func (n *Node) recordSelectorLog(tunnelID [16]byte, slog tunnel.SelectorLog) {
	if !n.cfg.TunnelExperiment {
		return
	}
	dir := filepath.Join(n.cfg.ResultsDir, "5")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("selector-log: mkdir: %v", err)
		return
	}
	accepted := make([]string, 0, len(slog.Accepted))
	for _, id := range slog.Accepted {
		accepted = append(accepted, hex.EncodeToString(id))
	}
	rejected := make([]selectorLogReject, 0, len(slog.Rejected))
	for _, r := range slog.Rejected {
		rejected = append(rejected, selectorLogReject{
			NodeID: hex.EncodeToString(r.NodeID),
			Reason: string(r.Reason),
		})
	}
	netSize := n.cfg.NetworkSize
	if netSize <= 0 {
		netSize = n.TableSize() + 1
	}
	rec := selectorLogRecord{
		TunnelID:   hex.EncodeToString(tunnelID[:]),
		Mode:       slog.Mode,
		Candidates: slog.Candidates,
		Accepted:   accepted,
		Rejected:   rejected,
		N:          netSize,
		K:          n.cfg.KBucketSize,
		Alpha:      n.cfg.Alpha,
		RecordedAt: time.Now().UnixMilli(),
	}
	f, err := os.OpenFile(filepath.Join(dir, "selector-log.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		log.Printf("selector-log: open: %v", err)
		return
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	if err := enc.Encode(rec); err != nil {
		log.Printf("selector-log: encode: %v", err)
	}
}

func (n *Node) sendTunnelBuild(ctx context.Context, self routing.Contact, t *tunnel.Tunnel, destination routing.Contact) error {
	path := make([]protocol.ContactWire, 0, len(t.Route.Path))
	for _, c := range t.Route.Path {
		path = append(path, c.ToWire())
	}
	e2ePub := make([]byte, 32)
	e2eNonce := make([]byte, 32)
	for i := range e2ePub {
		e2ePub[i] = byte(i * 7)
		e2eNonce[i] = byte(i * 11)
	}
	payload, err := protocol.EncodePayload(protocol.TunnelBuildPayload{
		TunnelID:      t.ID,
		Path:          path,
		HopIndex:      0,
		MaxHops:       uint8(len(t.Route.Path)),
		ExpiresAtUnix: t.Route.ExpiresAt.Unix(),
		InitNodeID:    append([]byte(nil), self.NodeID...),
		InitContact:   self.ToWire(),
		E2EPub:        e2ePub,
		E2ENonce:      e2eNonce,
	})
	if err != nil {
		return err
	}
	frame := &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypeTunnelBuild,
		RequestID: protocol.NewRequestID(),
		Payload:   payload,
	}
	firstHop := t.Route.Path[0]
	cctx, cancel := context.WithTimeout(ctx, time.Duration(n.cfg.ReadTimeoutMs)*time.Millisecond*5)
	defer cancel()
	conn, err := transport.Dial(cctx, firstHop.Host, firstHop.Port, time.Duration(n.cfg.ConnectTimeoutMs)*time.Millisecond)
	if err != nil {
		return fmt.Errorf("tunnel build: dial %s:%d: %w", firstHop.Host, firstHop.Port, err)
	}
	defer conn.Close()
	hs, err := n.secClient.Handshake(cctx, conn, firstHop.NodeID)
	if err != nil {
		return fmt.Errorf("tunnel build: handshake %s: %w", shortID(firstHop.NodeID), err)
	}
	sc := security.NewSecureConn(conn, hs.Session, true)
	defer sc.Close()
	if err := sc.WriteFrame(frame, n.writeTimeout()); err != nil {
		return fmt.Errorf("tunnel build: write: %w", err)
	}
	resp, err := sc.ReadFrame(time.Duration(n.cfg.ReadTimeoutMs) * time.Millisecond)
	if err != nil {
		return fmt.Errorf("tunnel build: read: %w", err)
	}
	if resp.Type == protocol.TypeError {
		ep, _ := protocol.DecodeError(resp.Payload)
		return fmt.Errorf("tunnel build: peer error: %s: %s", ep.Code, ep.Message)
	}
	if resp.Type == protocol.TypeTunnelBuildFail {
		p, _ := protocol.DecodeTunnelBuildFail(resp.Payload)
		return fmt.Errorf("tunnel build: rejected at hop=%d reason=%q", p.HopIndex, p.Reason)
	}
	if resp.Type != protocol.TypeTunnelBuildOK {
		return fmt.Errorf("tunnel build: unexpected response type 0x%02x", resp.Type)
	}
	_ = destination
	return nil
}

func (n *Node) SendViaTunnel(ctx context.Context, tunnelID [16]byte, payload []byte) error {
	t, ok := n.tunnelMgr.Get(tunnelID)
	if !ok {
		return fmt.Errorf("send: tunnel not found")
	}
	if sess := t.E2ESession(); sess != nil {
		ct, err := sess.Seal(security.DirectionI2R, payload, nil)
		if err != nil {
			return fmt.Errorf("send: seal: %w", err)
		}
		payload = ct
	}
	return n.tunnelMgr.SendTunnelData(ctx, tunnelID, tunnel.TunnelKindRaw, protocol.TunnelDirForward, payload)
}

func (n *Node) CloseTunnel(ctx context.Context, tunnelID [16]byte) error {
	t, ok := n.tunnelMgr.Get(tunnelID)
	if !ok {
		return fmt.Errorf("close: tunnel not found")
	}
	first, ok := t.FirstRelay()
	if !ok {
		n.tunnelMgr.Remove(tunnelID)
		return nil
	}
	payload, err := protocol.EncodePayload(protocol.TunnelClosePayload{TunnelID: tunnelID, Reason: "client_close"})
	if err != nil {
		return err
	}
	frame := &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypeTunnelClose,
		RequestID: protocol.NewRequestID(),
		Payload:   payload,
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(n.cfg.ReadTimeoutMs)*time.Millisecond)
	defer cancel()
	_, _ = n.rpcClient.Call(cctx, first, frame, protocol.TypeTunnelAck)
	n.tunnelMgr.Remove(tunnelID)
	return nil
}

func (n *Node) TunnelSnapshots() []tunnel.TunnelSnapshot {
	return n.tunnelMgr.Snapshot()
}

func (n *Node) TunnelPoolSize() int {
	return n.tunnelMgr.PoolSize()
}

func (n *Node) TunnelProfileSnapshot() []tunnel.RelayProfile {
	return n.tunnelProfiles.Snapshot()
}

func (n *Node) DeliverIncoming(tunnelID [16]byte, kind uint8, dir uint8, payload []byte) error {
	switch kind {
	case tunnel.TunnelKindHandshake:
		n.mu.Lock()
		conn, ok := n.tunnelIncomingHS[tunnelID]
		if !ok {
			if dir != protocol.TunnelDirForward {
				n.mu.Unlock()
				return nil
			}
			conn = tunnel.NewTunnelConn(n.baseCtx, tunnelID, n.tunnelMgr, tunnel.TunnelKindHandshake, protocol.TunnelDirBackward)
			n.tunnelIncomingHS[tunnelID] = conn
			go n.runIncomingHandshake(tunnelID, conn)
		}
		n.mu.Unlock()
		return conn.Deliver(tunnel.TunnelKindHandshake, payload)
	case tunnel.TunnelKindApp:
		return n.deliverAppPayload(tunnelID, dir, payload)
	case tunnel.TunnelKindFile:
		return n.deliverFilePayload(tunnelID, dir, payload)
	case tunnel.TunnelKindRaw:
		t, ok := n.tunnelMgr.Get(tunnelID)
		if !ok {
			return fmt.Errorf("deliver: tunnel not found")
		}
		body := payload
		if sess := t.E2ESession(); sess != nil {
			pt, err := sess.Open(security.DirectionI2R, payload, nil)
			if err != nil {
				return fmt.Errorf("deliver: open: %w", err)
			}
			body = pt
		}
		n.mu.Lock()
		conn, ok := n.tunnelIncoming[tunnelID]
		if !ok {
			conn = tunnel.NewTunnelConn(n.baseCtx, tunnelID, n.tunnelMgr, tunnel.TunnelKindRaw, protocol.TunnelDirBackward)
			n.tunnelIncoming[tunnelID] = conn
		}
		n.mu.Unlock()
		return conn.Deliver(tunnel.TunnelKindRaw, body)
	default:
		return fmt.Errorf("deliver: unsupported kind %d", kind)
	}
}

func (n *Node) deliverAppPayload(tunnelID [16]byte, dir uint8, payload []byte) error {
	t, ok := n.tunnelMgr.Get(tunnelID)
	if !ok {
		return fmt.Errorf("deliver: tunnel not found")
	}
	if dir == protocol.TunnelDirBackward {
		ack, err := protocol.DecodeAppAck(payload)
		if err != nil {
			return fmt.Errorf("deliver: decode app_ack: %w", err)
		}
		n.deliverAppAck(ack)
		return nil
	}
	body := payload
	if sess := t.E2ESession(); sess != nil {
		pt, err := sess.Open(security.DirectionI2R, payload, nil)
		if err != nil {
			return fmt.Errorf("deliver: open: %w", err)
		}
		body = pt
	}
	msg, err := protocol.DecodeAppMessage(body)
	if err != nil {
		return fmt.Errorf("deliver: decode app_message: %w", err)
	}
	if !bytesEqual(msg.ToNodeID, n.nodeID) {
		return fmt.Errorf("deliver: destination mismatch")
	}
	if !n.tunnelDedup.Seen(msg.MessageID) {
		n.tunnelDedup.Mark(msg.MessageID)
		log.Printf("app_message %x: received from %x len=%d",
			msg.MessageID[:4], msg.FromNodeID[:4], len(msg.Ciphertext))
	}
	ack := protocol.AppAckPayload{
		MessageID:     msg.MessageID,
		DeliveredAtMs: uint64(time.Now().UnixMilli()),
	}
	rawAck, err := protocol.EncodePayload(ack)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(n.baseContext(), time.Duration(n.cfg.TunnelAckTimeoutMs)*time.Millisecond)
	defer cancel()
	if err := n.tunnelMgr.SendTunnelData(ctx, tunnelID, tunnel.TunnelKindApp, protocol.TunnelDirBackward, rawAck); err != nil {
		return fmt.Errorf("deliver: send app_ack: %w", err)
	}
	return nil
}

func (n *Node) runIncomingHandshake(tunnelID [16]byte, conn *tunnel.TunnelConn) {
	hs, err := security.ServerHandshake(conn, n.id.Priv, n.replay)
	if err != nil {
		log.Printf("tunnel %x: incoming handshake failed: %v", tunnelID[:4], err)
		n.mu.Lock()
		delete(n.tunnelIncomingHS, tunnelID)
		n.mu.Unlock()
		_ = conn.Close()
		return
	}
	_ = conn.Close()
	t, ok := n.tunnelMgr.Get(tunnelID)
	if !ok {
		return
	}
	t.SetE2ESession(hs.Session)
	log.Printf("tunnel %x: e2e session established (responder)", tunnelID[:4])
}

var _ = errors.As
