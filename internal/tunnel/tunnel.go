package tunnel

import (
	"sync"
	"time"

	"seti-p2p/internal/routing"
	"seti-p2p/internal/security"
)

type Tunnel struct {
	mu         sync.Mutex
	ID         [16]byte
	Route      Route
	State      State
	CreatedAt  time.Time
	LastAckSeq uint64
	NextSeq    uint64
	E2E        *security.Session
	AckPending map[uint64]time.Time
}

func NewTunnel(id [16]byte, route Route) *Tunnel {
	return &Tunnel{
		ID:         id,
		Route:      route,
		State:      StateBuilding,
		CreatedAt:  time.Now(),
		AckPending: make(map[uint64]time.Time),
	}
}

func (t *Tunnel) Snapshot() TunnelSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	relays := t.Route.Relays()
	relayIDs := make([][]byte, 0, len(relays))
	for _, c := range relays {
		relayIDs = append(relayIDs, append([]byte(nil), c.NodeID...))
	}
	return TunnelSnapshot{
		TunnelID:    t.ID,
		State:       t.State.String(),
		Hops:        len(t.Route.Path),
		Relays:      relayIDs,
		CreatedAt:   t.CreatedAt.UnixMilli(),
		LastAckSeq:  t.LastAckSeq,
		NextSeq:     t.NextSeq,
		Destination: append([]byte(nil), t.Route.DestinationID...),
	}
}

type TunnelSnapshot struct {
	TunnelID    [16]byte `json:"tunnel_id"`
	State       string   `json:"state"`
	Hops        int      `json:"hops"`
	Relays      [][]byte `json:"relays"`
	CreatedAt   int64    `json:"created_at_ms"`
	LastAckSeq  uint64   `json:"last_ack_seq"`
	NextSeq     uint64   `json:"next_seq"`
	Destination []byte   `json:"destination"`
}

func (t *Tunnel) ApplyEvent(e Event) (State, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	next, err := Transition(t.State, e)
	if err != nil {
		return t.State, err
	}
	t.State = next
	return t.State, nil
}

func (t *Tunnel) SetState(s State) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.State = s
}

func (t *Tunnel) GetState() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.State
}

func (t *Tunnel) NextSequence() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.NextSeq++
	return t.NextSeq
}

func (t *Tunnel) RecordAck(seq uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if seq > t.LastAckSeq {
		t.LastAckSeq = seq
	}
	delete(t.AckPending, seq)
}

func (t *Tunnel) RecordPending(seq uint64, at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.AckPending[seq] = at
}

func (t *Tunnel) PendingOlderThan(cutoff time.Time) []uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []uint64
	for seq, at := range t.AckPending {
		if at.Before(cutoff) {
			out = append(out, seq)
		}
	}
	return out
}

func (t *Tunnel) SetE2ESession(s *security.Session) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.E2E = s
}

func (t *Tunnel) E2ESession() *security.Session {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.E2E
}

func (t *Tunnel) FirstRelay() (routing.Contact, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.Route.Path) == 0 {
		return routing.Contact{}, false
	}
	return t.Route.Path[0], true
}

func (t *Tunnel) RelayAt(i int) (routing.Contact, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if i < 0 || i >= len(t.Route.Path) {
		return routing.Contact{}, false
	}
	return t.Route.Path[i], true
}
