package node

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/identity"
	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/security"
	"seti-p2p/internal/store"
	"seti-p2p/internal/transport"
	"seti-p2p/internal/tunnel"
)

const MaxBackgroundLRUChecks = 4

type Node struct {
	cfg    config.Config
	id     *identity.Identity
	nodeID []byte
	table  *routing.RoutingTable
	store  *store.Store
	ln     net.Listener

	ownMu      sync.RWMutex
	ownRecords map[string]*store.NodeRecord

	rpcClient transport.RPCClient

	secServer ed25519.PrivateKey
	secClient *security.Client
	replay    *security.SessionReplayCache

	mu       sync.Mutex
	started  bool
	stopOnce sync.Once

	baseCtx context.Context
	cancel  context.CancelFunc

	connsMu sync.Mutex
	conns   map[net.Conn]struct{}
	connWG  sync.WaitGroup
	bgWG    sync.WaitGroup

	lruCheckSem       chan struct{}
	lruChecksInFlight int32

	tunnelMgr        *tunnel.Manager
	tunnelProfiles   *tunnel.ProfileStore
	tunnelDedup      *tunnel.DedupCache
	tunnelIncoming   map[[16]byte]*tunnel.TunnelConn
	tunnelIncomingHS map[[16]byte]*tunnel.TunnelConn

	appState  *AppState
	fileState *FileState
}

func New(cfg config.Config) (*Node, error) {
	id, err := identity.LoadOrCreate(cfg.StateDir)
	if err != nil {
		return nil, fmt.Errorf("identity: %w", err)
	}
	nid, err := identity.NodeIDFromPublicKey(id.Pub)
	if err != nil {
		return nil, fmt.Errorf("node id: %w", err)
	}

	storePath := ""
	if cfg.StateDir != "" {
		storePath = filepath.Join(cfg.StateDir, "dht-store.json")
	}

	secClient := security.NewClient(id.Priv)
	replay := security.NewSessionReplayCache(cfg.SecuritySessionReplay)

	table := routing.NewRoutingTable(nid, cfg.KBucketSize)
	table.SetMaxPerSubnet(cfg.SybilMaxPerSubnet)

	n := &Node{
		cfg:         cfg,
		id:          id,
		nodeID:      nid,
		table:       table,
		store:       store.New(storePath),
		ownRecords:  make(map[string]*store.NodeRecord),
		conns:       make(map[net.Conn]struct{}),
		lruCheckSem: make(chan struct{}, MaxBackgroundLRUChecks),
		secServer:   id.Priv,
		secClient:   secClient,
		replay:      replay,
		rpcClient: transport.RPCClient{
			ProtoVersion: cfg.ProtocolVersion,
			MaxPayload:   cfg.MaxFramePayload,
			ConnectTO:    time.Duration(cfg.ConnectTimeoutMs) * time.Millisecond,
			ReadTO:       time.Duration(cfg.ReadTimeoutMs) * time.Millisecond,
			WriteTO:      time.Duration(cfg.WriteTimeoutMs) * time.Millisecond,
			Sec:          secClient,
		},
		tunnelIncoming:   make(map[[16]byte]*tunnel.TunnelConn),
		tunnelIncomingHS: make(map[[16]byte]*tunnel.TunnelConn),
	}
	n.initTunnel()
	n.initApp()
	n.initFile()
	return n, nil
}

func (n *Node) NodeID() []byte { return n.nodeID }

func (n *Node) TableSize() int { return n.table.TotalContacts() }

func (n *Node) TableNearest(target []byte, k int) []routing.Contact {
	return n.table.Nearest(target, k)
}

func (n *Node) TableSnapshot() []routing.BucketSnapshot {
	return n.table.Snapshot()
}

func (n *Node) StoreSize() int { return n.store.Size() }

func (n *Node) StoreGet(key []byte) (*store.NodeRecord, bool) {
	return n.store.Get(key)
}

func (n *Node) LRUChecksInFlight() int32 {
	return atomic.LoadInt32(&n.lruChecksInFlight)
}

func (n *Node) SelfContact() (routing.Contact, error) {
	pubDER, err := identity.CanonicalPublicKey(n.id.Pub)
	if err != nil {
		return routing.Contact{}, err
	}
	// Prefer explicit AdvertiseHost (e.g. Docker service DNS name) over ListenHost.
	host := n.cfg.AdvertiseHost
	if host == "" {
		host = n.cfg.ListenHost
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return routing.Contact{
		NodeID:            n.nodeID,
		IdentityAlgorithm: "ed25519",
		IdentityPublicKey: pubDER,
		Host:              host,
		Port:              n.cfg.ListenPort,
	}, nil
}

func (n *Node) Start(ctx context.Context) error {
	n.mu.Lock()
	if n.started {
		n.mu.Unlock()
		return errors.New("node already started")
	}

	if err := n.store.LoadFromDisk(); err != nil {
		n.mu.Unlock()
		return fmt.Errorf("load dht-store: %w", err)
	}
	for _, rec := range n.store.OwnRecords(n.nodeID) {
		n.trackOwnRecord(rec)
	}

	addr := net.JoinHostPort(n.cfg.ListenHost, itoa(n.cfg.ListenPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		n.mu.Unlock()
		return err
	}
	n.ln = ln
	n.started = true
	n.baseCtx, n.cancel = context.WithCancel(ctx)
	n.mu.Unlock()

	log.Printf("node %s listening on %s (contacts=%d, records=%d)",
		shortID(n.nodeID), addr, n.table.TotalContacts(), n.store.Size())

	go n.acceptLoop(n.baseCtx)
	go n.runMaintenance(n.baseCtx)
	go n.watchCtx(n.baseCtx, ln)
	return nil
}

func (n *Node) watchCtx(ctx context.Context, ln net.Listener) {
	<-ctx.Done()
	_ = ln.Close()
	n.closeConns()
}

func (n *Node) Stop() {
	n.stopOnce.Do(func() {
		n.mu.Lock()
		cancel := n.cancel
		ln := n.ln
		n.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if ln != nil {
			_ = ln.Close()
		}
		n.bgWG.Wait()
		n.closeConns()
		n.connWG.Wait()
		if err := n.store.SaveToDisk(); err != nil {
			log.Printf("node %s: save dht-store: %v", shortID(n.nodeID), err)
		}
	})
}

func (n *Node) acceptLoop(ctx context.Context) {
	for {
		conn, err := n.ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			log.Printf("node %s: accept error: %v", shortID(n.nodeID), err)
			continue
		}
		n.connWG.Add(1)
		go n.handleConn(conn)
	}
}

func (n *Node) handleConn(conn net.Conn) {
	defer n.connWG.Done()
	defer n.unregisterConn(conn)
	defer conn.Close()
	n.registerConn(conn)

	akeDeadline := time.Duration(n.cfg.ConnectTimeoutMs) * time.Millisecond
	if akeDeadline <= 0 {
		akeDeadline = 5 * time.Second
	}
	if err := conn.SetDeadline(time.Now().Add(akeDeadline)); err != nil {
		return
	}

	hs, err := security.ServerHandshake(conn, n.secServer, n.replay)
	if err != nil {
		return
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return
	}
	sc := security.NewSecureConn(conn, hs.Session, false)
	defer sc.Close()

	for {
		frame, err := sc.ReadFrame(time.Duration(n.cfg.ReadTimeoutMs) * time.Millisecond)
		if err != nil {
			return
		}
		resp, err := n.dispatch(frame)
		if err != nil {
			ep, _ := protocol.EncodePayload(protocol.ErrorPayload{
				Code:    "handler_error",
				Message: sanitizeErr(err),
			})
			_ = sc.WriteFrame(&protocol.Frame{
				Version:   n.cfg.ProtocolVersion,
				Type:      protocol.TypeError,
				RequestID: frame.RequestID,
				Payload:   ep,
			}, n.writeTimeout())
			return
		}
		if resp == nil {
			continue
		}
		if err := sc.WriteFrame(resp, n.writeTimeout()); err != nil {
			return
		}
	}
}

func (n *Node) writeTimeout() time.Duration {
	return time.Duration(n.cfg.WriteTimeoutMs) * time.Millisecond
}

func (n *Node) registerConn(conn net.Conn) {
	n.connsMu.Lock()
	n.conns[conn] = struct{}{}
	n.connsMu.Unlock()
}

func (n *Node) unregisterConn(conn net.Conn) {
	n.connsMu.Lock()
	delete(n.conns, conn)
	n.connsMu.Unlock()
}

func (n *Node) closeConns() {
	n.connsMu.Lock()
	conns := make([]net.Conn, 0, len(n.conns))
	for c := range n.conns {
		conns = append(conns, c)
	}
	n.connsMu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (n *Node) dispatch(f *protocol.Frame) (*protocol.Frame, error) {
	switch f.Type {
	case protocol.TypePing:
		return n.handlePing(f)
	case protocol.TypeFindNodeRequest:
		return n.handleFindNode(f)
	case protocol.TypeStoreRequest:
		return n.handleStore(f)
	case protocol.TypeFindValueRequest:
		return n.handleFindValue(f)
	case protocol.TypeTunnelBuild:
		return n.handleTunnelBuild(f)
	case protocol.TypeTunnelBuildOK:
		return n.handleTunnelBuildOK(f)
	case protocol.TypeTunnelBuildFail:
		return n.handleTunnelBuildFail(f)
	case protocol.TypeTunnelData:
		return n.handleTunnelData(f)
	case protocol.TypeTunnelAck:
		return n.handleTunnelAck(f)
	case protocol.TypeTunnelClose:
		return n.handleTunnelClose(f)
	case protocol.TypeAppMessage:
		return n.handleAppMessage(f)
	case protocol.TypeAppAck:
		return n.handleAppAck(f)
	default:
		return nil, fmt.Errorf("unsupported message type 0x%02x", f.Type)
	}
}

func (n *Node) handlePing(f *protocol.Frame) (*protocol.Frame, error) {
	p, err := protocol.DecodePing(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode PING: %w", err)
	}
	sender, err := routing.FromWire(p.Sender)
	if err != nil {
		return nil, fmt.Errorf("bad sender contact: %w", err)
	}
	n.observeAsync(sender)

	self, err := n.SelfContact()
	if err != nil {
		return nil, err
	}
	payload, err := protocol.EncodePayload(protocol.PongPayload{
		Responder:            self.ToWire(),
		PingTimestampMs:      p.TimestampMs,
		ResponderTimestampMs: nowMs(),
	})
	if err != nil {
		return nil, err
	}
	return &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypePong,
		RequestID: f.RequestID,
		Payload:   payload,
	}, nil
}

func (n *Node) handleFindNode(f *protocol.Frame) (*protocol.Frame, error) {
	req, err := protocol.DecodeFindNodeRequest(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode FIND_NODE_REQUEST: %w", err)
	}
	if len(req.TargetNodeID) != 32 {
		return nil, errors.New("target_node_id must be 32 bytes")
	}
	sender, err := routing.FromWire(req.Sender)
	if err != nil {
		return nil, fmt.Errorf("bad sender contact: %w", err)
	}
	n.observeAsync(sender)

	nearest := n.table.Nearest(req.TargetNodeID, n.cfg.KBucketSize)
	contacts := make([]protocol.ContactWire, 0, len(nearest))
	for _, c := range nearest {
		if bytesEqual(c.NodeID, sender.NodeID) {
			continue
		}
		if bytesEqual(c.NodeID, n.nodeID) {
			continue
		}
		contacts = append(contacts, c.ToWire())
	}

	self, err := n.SelfContact()
	if err != nil {
		return nil, err
	}
	payload, err := protocol.EncodePayload(protocol.FindNodeResponsePayload{
		Responder:    self.ToWire(),
		TargetNodeID: req.TargetNodeID,
		Contacts:     contacts,
	})
	if err != nil {
		return nil, err
	}
	return &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypeFindNodeResponse,
		RequestID: f.RequestID,
		Payload:   payload,
	}, nil
}

func (n *Node) observeAsync(c routing.Contact) {
	checkLRU, lru, addressChanged, oldContact, err := n.table.Observe(c)
	if err != nil {
		return
	}
	if !checkLRU && !addressChanged {
		return
	}
	select {
	case n.lruCheckSem <- struct{}{}:
	default:
		return
	}
	atomic.AddInt32(&n.lruChecksInFlight, 1)
	go func() {
		defer func() { <-n.lruCheckSem }()
		defer atomic.AddInt32(&n.lruChecksInFlight, -1)
		n.doMaintain(checkLRU, c, lru, addressChanged, oldContact)
	}()
}

func (n *Node) observeSync(c routing.Contact) {
	checkLRU, lru, addressChanged, oldContact, err := n.table.Observe(c)
	if err != nil {
		return
	}
	if !checkLRU && !addressChanged {
		return
	}
	atomic.AddInt32(&n.lruChecksInFlight, 1)
	defer atomic.AddInt32(&n.lruChecksInFlight, -1)
	n.doMaintain(checkLRU, c, lru, addressChanged, oldContact)
}

func (n *Node) ObserveContact(c routing.Contact) error {
	if c.Host == "" || c.Port == 0 || len(c.NodeID) != 32 {
		return errors.New("observe: invalid contact")
	}
	n.observeSync(c)
	return nil
}

func (n *Node) doMaintain(checkLRU bool, c, lru routing.Contact, addressChanged bool, oldContact routing.Contact) {
	if addressChanged {
		if n.pingContact(c) {
			n.table.TouchVerified(c.NodeID, c.LastVerifiedMs)
		} else {
			n.table.ReplaceIfDead(c.NodeID, oldContact)
			log.Printf("observe: reverting address for %s to %s:%d",
				shortID(c.NodeID), oldContact.Host, oldContact.Port)
		}
		return
	}
	if !checkLRU {
		return
	}
	if n.pingContact(lru) {
		n.table.Promote(lru.NodeID)
	} else {
		n.table.ReplaceIfDead(lru.NodeID, c)
	}
}

func (n *Node) pingContact(c routing.Contact) bool {
	n.mu.Lock()
	baseCtx := n.baseCtx
	n.mu.Unlock()
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	self, err := n.SelfContact()
	if err != nil {
		return false
	}
	pingTS := nowMs()
	payload, err := protocol.EncodePayload(protocol.PingPayload{
		Sender:      self.ToWire(),
		TimestampMs: pingTS,
	})
	if err != nil {
		return false
	}
	req := &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypePing,
		RequestID: protocol.NewRequestID(),
		Payload:   payload,
	}
	ctx, cancel := context.WithTimeout(baseCtx,
		time.Duration(n.cfg.PingTimeoutMs)*time.Millisecond)
	defer cancel()

	resp, err := n.rpcClient.Call(ctx, c, req, protocol.TypePong)
	if err != nil {
		return false
	}
	p, err := protocol.DecodePong(resp.Payload)
	if err != nil {
		return false
	}
	responder, err := routing.FromWire(p.Responder)
	if err != nil {
		log.Printf("ping: bad responder contact from %s: %v", shortID(c.NodeID), err)
		return false
	}
	if !bytesEqual(responder.NodeID, c.NodeID) {
		log.Printf("ping: responder node_id mismatch expected=%s got=%s",
			shortID(c.NodeID), shortID(responder.NodeID))
		return false
	}
	if p.PingTimestampMs != pingTS {
		log.Printf("ping: timestamp echo mismatch from %s", shortID(c.NodeID))
		return false
	}
	c.MarkVerified()
	n.table.TouchVerified(c.NodeID, c.LastVerifiedMs)
	return true
}

func (n *Node) Ping(peer routing.Contact) (routing.Contact, error) {
	self, err := n.SelfContact()
	if err != nil {
		return routing.Contact{}, err
	}
	pingTS := nowMs()
	payload, err := protocol.EncodePayload(protocol.PingPayload{
		Sender:      self.ToWire(),
		TimestampMs: pingTS,
	})
	if err != nil {
		return routing.Contact{}, err
	}
	req := &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypePing,
		RequestID: protocol.NewRequestID(),
		Payload:   payload,
	}

	n.mu.Lock()
	baseCtx := n.baseCtx
	n.mu.Unlock()
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	ctx, cancel := context.WithTimeout(baseCtx,
		time.Duration(n.cfg.PingTimeoutMs)*time.Millisecond)
	defer cancel()

	resp, err := n.rpcClient.Call(ctx, peer, req, protocol.TypePong)
	if err != nil {
		return routing.Contact{}, err
	}
	p, err := protocol.DecodePong(resp.Payload)
	if err != nil {
		return routing.Contact{}, err
	}
	responder, err := routing.FromWire(p.Responder)
	if err != nil {
		return routing.Contact{}, fmt.Errorf("ping: bad responder contact: %w", err)
	}
	if !bytesEqual(responder.NodeID, peer.NodeID) {
		return routing.Contact{}, fmt.Errorf("ping: responder node_id mismatch expected=%s got=%s",
			shortID(peer.NodeID), shortID(responder.NodeID))
	}
	if p.PingTimestampMs != pingTS {
		return routing.Contact{}, errors.New("ping: timestamp echo mismatch")
	}
	return responder, nil
}

func (n *Node) Bootstrap(ctx context.Context) error {
	if len(n.cfg.BootstrapPeers) == 0 {
		log.Printf("node %s: no bootstrap peers (seed mode)", shortID(n.nodeID))
		return nil
	}
	any := false
	for _, bp := range n.cfg.BootstrapPeers {
		if err := n.bootstrapPing(ctx, bp); err != nil {
			log.Printf("node %s: bootstrap %s:%d failed: %v",
				shortID(n.nodeID), bp.Host, bp.Port, err)
			continue
		}
		any = true
	}
	if !any {
		return errors.New("all bootstrap peers failed")
	}
	res, err := n.Lookup(ctx, n.nodeID)
	if err != nil {
		return fmt.Errorf("self-lookup: %w", err)
	}
	log.Printf("node %s: bootstrap done, table=%d, self-lookup rpcs=%d iters=%d",
		shortID(n.nodeID), n.table.TotalContacts(), res.RPCs, res.Iterations)
	return nil
}

func (n *Node) bootstrapPing(ctx context.Context, bp config.Contact) error {
	self, err := n.SelfContact()
	if err != nil {
		return err
	}
	var expectedID []byte
	if bp.NodeID != "" {
		dec, err := hex.DecodeString(bp.NodeID)
		if err != nil || len(dec) != 32 {
			return fmt.Errorf("bootstrap: invalid pinned node_id %q", bp.NodeID)
		}
		expectedID = dec
	}
	pingTS := nowMs()
	payload, err := protocol.EncodePayload(protocol.PingPayload{
		Sender:      self.ToWire(),
		TimestampMs: pingTS,
	})
	if err != nil {
		return err
	}
	req := &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypePing,
		RequestID: protocol.NewRequestID(),
		Payload:   payload,
	}
	peer := routing.Contact{NodeID: expectedID, Host: bp.Host, Port: bp.Port}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(n.cfg.PingTimeoutMs)*time.Millisecond)
	defer cancel()
	resp, err := n.rpcClient.Call(cctx, peer, req, protocol.TypePong)
	if err != nil {
		return err
	}
	p, err := protocol.DecodePong(resp.Payload)
	if err != nil {
		return err
	}
	c, err := routing.FromWire(p.Responder)
	if err != nil {
		return fmt.Errorf("bad responder contact: %w", err)
	}
	if len(expectedID) == 32 && !bytesEqual(c.NodeID, expectedID) {
		return errors.New("bootstrap: responder node_id does not match pinned node_id")
	}
	if bytesEqual(c.NodeID, n.nodeID) {
		return errors.New("bootstrap: responder node_id matches self")
	}
	if p.PingTimestampMs != pingTS {
		return errors.New("bootstrap: timestamp echo mismatch")
	}
	n.observeAsync(c)
	log.Printf("node %s: bootstrapped via %s", shortID(n.nodeID), shortID(c.NodeID))
	return nil
}

func (n *Node) BuildSelfRecordWithSeq(seq uint64) (*store.NodeRecord, error) {
	rec, err := n.BuildSelfRecord()
	if err != nil {
		return nil, err
	}
	rec.SequenceNumber = seq
	if err := rec.Sign(n.id.Priv); err != nil {
		return nil, err
	}
	return rec, nil
}

type RoutingTableDump struct {
	NodeID   string                   `json:"node_id"`
	KBucket  int                      `json:"k_bucket_size"`
	Contacts int                      `json:"total_contacts"`
	Buckets  []routing.BucketSnapshot `json:"buckets"`
}

func (n *Node) DumpRoutingTable(path string) error {
	dump := RoutingTableDump{
		NodeID:   fmt.Sprintf("%x", n.nodeID),
		KBucket:  n.cfg.KBucketSize,
		Contacts: n.table.TotalContacts(),
		Buckets:  n.table.Snapshot(),
	}
	b, err := json.MarshalIndent(dump, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func nowMs() uint64 { return uint64(time.Now().UnixMilli()) }

func itoa(p uint16) string {
	if p == 0 {
		return "0"
	}
	var b [6]byte
	i := len(b)
	for p > 0 {
		i--
		b[i] = byte('0' + p%10)
		p /= 10
	}
	return string(b[i:])
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func shortID(id []byte) string {
	if len(id) < 4 {
		return fmt.Sprintf("%x", id)
	}
	return fmt.Sprintf("%x", id[:4])
}

func sanitizeErr(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	return msg
}
