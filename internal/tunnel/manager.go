package tunnel

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/transport"
	"sync"
	"time"
)

var (
	ErrTunnelNotFound      = errors.New("tunnel: not found")
	ErrTunnelNotActive     = errors.New("tunnel: not active")
	ErrTunnelNoCandidates  = errors.New("tunnel: no candidates")
	ErrTunnelBuildRejected = errors.New("tunnel: build rejected")
)

type BuildConstraints struct {
	MinRelays     int
	MaxHops       uint8
	TTL           time.Duration
	AckTimeout    time.Duration
	RatingEnabled bool
	SubnetDiverse bool
}

type LookupResult struct {
	Closest    []routing.Contact
	Discovered []routing.Contact
	Extra      []routing.Contact
}

type Manager struct {
	mu          sync.RWMutex
	selfID      []byte
	nodeID      []byte
	rpc         transport.RPCClient
	profiles    *ProfileStore
	tunnels     map[[16]byte]*Tunnel
	pool        [][16]byte
	cfg         BuildConstraints
	selfContact func() (routing.Contact, error)
	lookupFn    func(ctx context.Context, target []byte) (LookupResult, error)
}

func NewManager(selfID []byte, rpc transport.RPCClient, profiles *ProfileStore, cfg BuildConstraints) *Manager {
	return &Manager{
		selfID:   append([]byte(nil), selfID...),
		nodeID:   append([]byte(nil), selfID...),
		rpc:      rpc,
		profiles: profiles,
		tunnels:  make(map[[16]byte]*Tunnel),
		cfg:      cfg,
	}
}

func (m *Manager) SetMinRelays(n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.MinRelays = n
}

func (m *Manager) SelfContactProvider(fn func() (routing.Contact, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.selfContact = fn
}

func (m *Manager) Profiles() *ProfileStore { return m.profiles }

func (m *Manager) Snapshot() []TunnelSnapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]TunnelSnapshot, 0, len(m.tunnels))
	for _, t := range m.tunnels {
		out = append(out, t.Snapshot())
	}
	return out
}

func (m *Manager) Get(id [16]byte) (*Tunnel, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.tunnels[id]
	return t, ok
}

func (m *Manager) AddIncoming(t *Tunnel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tunnels[t.ID] = t
}

func (m *Manager) Remove(id [16]byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.tunnels, id)
	for i, pid := range m.pool {
		if pid == id {
			m.pool = append(m.pool[:i], m.pool[i+1:]...)
			break
		}
	}
}

func (m *Manager) NextTunnelID() ([16]byte, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return id, err
	}
	return id, nil
}

func (m *Manager) Build(ctx context.Context, self routing.Contact, destination routing.Contact, selector Selector, log *SelectorLog, exclude []byte) (*Tunnel, error) {
	m.mu.RLock()
	cfg := m.cfg
	m.mu.RUnlock()
	need := cfg.MinRelays
	if need < 1 {
		return nil, fmt.Errorf("tunnel: min_relays must be >= 1")
	}

	lookupRes, err := m.lookup(ctx, destination.NodeID)
	if err != nil {
		return nil, fmt.Errorf("tunnel: lookup: %w", err)
	}
	pool := mergeCandidates(lookupRes.Closest, lookupRes.Discovered, lookupRes.Extra, []routing.Contact{destination})
	pool = excludeContact(pool, exclude)
	selected, slog, selErr := selector.Select(pool, self.NodeID, destination.NodeID, need, m.profiles, time.Now())

	if selErr != nil {
		selfRes, selfErr := m.lookup(ctx, self.NodeID)
		if selfErr == nil {
			pool = mergeCandidates(pool, selfRes.Closest, selfRes.Discovered, selfRes.Extra)
			pool = excludeContact(pool, exclude)
			selected, slog, selErr = selector.Select(pool, self.NodeID, destination.NodeID, need, m.profiles, time.Now())
		}
	}
	if log != nil {
		*log = slog
	}
	if selErr != nil {
		return nil, selErr
	}

	path := make([]routing.Contact, 0, len(selected)+1)
	path = append(path, selected...)
	path = append(path, destination)
	tid, err := m.NextTunnelID()
	if err != nil {
		return nil, err
	}
	route := Route{
		TunnelID:         tid,
		Path:             path,
		MaxHops:          cfg.MaxHops,
		ExpiresAt:        time.Now().Add(cfg.TTL),
		InitiatorID:      append([]byte(nil), self.NodeID...),
		InitiatorContact: self,
		DestinationID:    append([]byte(nil), destination.NodeID...),
	}
	if err := route.Validate(need, time.Now()); err != nil {
		return nil, err
	}
	t := NewTunnel(tid, route)
	if _, err := t.ApplyEvent(EventBuildOK); err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.tunnels[tid] = t
	m.mu.Unlock()
	return t, nil
}

func mergeCandidates(groups ...[]routing.Contact) []routing.Contact {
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

func excludeContact(cs []routing.Contact, exclude []byte) []routing.Contact {
	if len(exclude) == 0 {
		return cs
	}
	out := make([]routing.Contact, 0, len(cs))
	for _, c := range cs {
		if bytes.Equal(c.NodeID, exclude) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (m *Manager) lookup(ctx context.Context, target []byte) (LookupResult, error) {
	m.mu.RLock()
	fn := m.lookupFn
	m.mu.RUnlock()
	if fn == nil {
		return LookupResult{}, errors.New("tunnel: lookup function not configured")
	}
	return fn(ctx, target)
}

func (m *Manager) SetLookup(fn func(ctx context.Context, target []byte) (LookupResult, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lookupFn = fn
}

func (m *Manager) SendTunnelData(ctx context.Context, tunnelID [16]byte, kind uint8, dir uint8, payload []byte) error {
	m.mu.RLock()
	t, ok := m.tunnels[tunnelID]
	m.mu.RUnlock()
	if !ok {
		return ErrTunnelNotFound
	}
	if t.GetState() != StateActive && t.GetState() != StateDegraded {
		return ErrTunnelNotActive
	}
	seq := t.NextSequence()
	p := protocol.TunnelDataPayload{
		TunnelID:   tunnelID,
		Seq:        seq,
		Kind:       kind,
		Dir:        dir,
		Ciphertext: payload,
	}

	var startHopIndex int
	if dir == protocol.TunnelDirForward {
		startHopIndex = 0
	} else {
		startHopIndex = len(t.Route.Path) - 2
		if startHopIndex < 0 {
			startHopIndex = 0
		}
	}

	return m.forwardToHop(ctx, t, startHopIndex, protocol.TypeTunnelData, p, seq)
}

func (m *Manager) forwardToHop(ctx context.Context, t *Tunnel, hopIndex int, msgType uint8, payload any, seq uint64) error {
	next, ok := t.RelayAt(hopIndex)
	if !ok {
		return ErrTunnelNotFound
	}
	raw, err := protocol.EncodePayload(payload)
	if err != nil {
		return err
	}
	req := &protocol.Frame{
		Version:   1,
		Type:      msgType,
		RequestID: protocol.NewRequestID(),
		Payload:   raw,
	}
	expected := expectedResponseFor(msgType)
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	resp, err := m.rpc.Call(cctx, next, req, expected)
	if err != nil {
		if m.profiles != nil {
			m.profiles.Update(next.NodeID, func(p *RelayProfile) { p.OnFailure(time.Now()) })
		}
		var he *transport.HopError
		if !errors.As(err, &he) {
			he = &transport.HopError{NodeID: append([]byte(nil), next.NodeID...), Err: err}
			m.OnHopFailure(t, next.NodeID)
			return he
		}
		m.OnHopFailure(t, he.NodeID)
		return he
	}
	if m.profiles != nil {
		lat := float64(time.Since(start).Milliseconds())
		m.profiles.Update(next.NodeID, func(p *RelayProfile) { p.OnSuccess(lat, time.Now()) })
	}
	if seq > 0 {
		t.RecordAck(seq)
	}
	_ = resp
	return nil
}

func expectedResponseFor(msgType uint8) uint8 {
	switch msgType {
	case protocol.TypeTunnelData:
		return protocol.TypeTunnelAck
	case protocol.TypeTunnelBuild:
		return protocol.TypeTunnelBuildOK
	case protocol.TypeTunnelClose:
		return protocol.TypeTunnelAck
	default:
		return protocol.TypeTunnelAck
	}
}

func (m *Manager) OnHopFailure(t *Tunnel, failedHopID []byte) {
	if _, err := t.ApplyEvent(EventHopFailed); err != nil {
		log.Printf("tunnel %x: hop failure transition: %v", t.ID[:4], err)
	}
	if len(failedHopID) >= 4 {
		log.Printf("tunnel %x: hop %x marked failed", t.ID[:4], failedHopID[:4])
	}
	m.mu.Lock()
	for i, pid := range m.pool {
		if pid == t.ID {
			m.pool = append(m.pool[:i], m.pool[i+1:]...)
			break
		}
	}
	m.mu.Unlock()
}

func (m *Manager) AddToPool(t *Tunnel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.pool {
		if id == t.ID {
			return
		}
	}
	m.pool = append(m.pool, t.ID)
}

func (m *Manager) PoolSize() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.pool)
}

func (m *Manager) PoolIDs() [][16]byte {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([][16]byte, len(m.pool))
	copy(out, m.pool)
	return out
}

func (m *Manager) ActiveFromPool() (*Tunnel, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, id := range m.pool {
		t, ok := m.tunnels[id]
		if !ok {
			continue
		}
		if t.GetState() == StateActive {
			return t, true
		}
	}
	return nil, false
}

func (m *Manager) StandbyFromPool() []*Tunnel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Tunnel, 0, len(m.pool))
	for _, id := range m.pool {
		t, ok := m.tunnels[id]
		if !ok {
			continue
		}
		if t.GetState() == StateActive {
			out = append(out, t)
		}
	}
	return out
}

func containsContact(cs []routing.Contact, id []byte) bool {
	for _, c := range cs {
		if bytes.Equal(c.NodeID, id) {
			return true
		}
	}
	return false
}
