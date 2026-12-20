package node

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/security"
	"seti-p2p/internal/transport"
	"seti-p2p/internal/tunnel"
)

type MessageRecord struct {
	MessageID      [16]byte `json:"message_id"`
	FromNodeID     []byte   `json:"from_node_id"`
	ToNodeID       []byte   `json:"to_node_id"`
	TunnelID       [16]byte `json:"tunnel_id"`
	Status         string   `json:"status"`
	SentAtMs       int64    `json:"sent_at_ms"`
	DeliveredAtMs  int64    `json:"delivered_at_ms,omitempty"`
	DirectFallback bool     `json:"direct_fallback"`
	Recovered      bool     `json:"recovered"`
	Switched       bool     `json:"switched"`
	DetectMs       float64  `json:"detect_ms,omitempty"`
	SwitchMs       float64  `json:"switch_ms,omitempty"`
	RecoveryMs     float64  `json:"recovery_ms,omitempty"`
	Error          string   `json:"error,omitempty"`
}

type AppState struct {
	mu      sync.Mutex
	history []MessageRecord
	pending map[[16]byte]chan protocol.AppAckPayload
}

func (n *Node) initApp() {
	n.appState = &AppState{pending: make(map[[16]byte]chan protocol.AppAckPayload)}
}

func (n *Node) SendMessage(ctx context.Context, to routing.Contact, text string, requireE2E bool) (MessageRecord, error) {
	t, _, err := n.BuildTunnel(ctx, to, n.cfg.TunnelRelayRatingEnabled, requireE2E)
	if err != nil {
		rec := MessageRecord{
			FromNodeID: append([]byte(nil), n.nodeID...),
			ToNodeID:   append([]byte(nil), to.NodeID...),
			Status:     "failed",
			SentAtMs:   time.Now().UnixMilli(),
			Error:      err.Error(),
		}
		n.appendHistory(rec)
		return rec, err
	}
	return n.SendMessageVia(ctx, t.ID, to, text)
}

func (n *Node) SendMessageVia(ctx context.Context, tunnelID [16]byte, to routing.Contact, text string) (MessageRecord, error) {
	var mid [16]byte
	if _, err := rand.Read(mid[:]); err != nil {
		return MessageRecord{}, err
	}
	rec := MessageRecord{
		MessageID:  mid,
		FromNodeID: append([]byte(nil), n.nodeID...),
		ToNodeID:   append([]byte(nil), to.NodeID...),
		TunnelID:   tunnelID,
		Status:     "sending",
		SentAtMs:   time.Now().UnixMilli(),
	}
	t, ok := n.tunnelMgr.Get(tunnelID)
	if !ok {
		rec.Status = "failed"
		rec.Error = "tunnel not found"
		n.appendHistory(rec)
		return rec, fmt.Errorf("send_message: tunnel not found")
	}

	appMsg := protocol.AppMessagePayload{
		MessageID:  mid,
		FromNodeID: append([]byte(nil), n.nodeID...),
		ToNodeID:   append([]byte(nil), to.NodeID...),
		TunnelID:   tunnelID,
		Seq:        0,
		Ciphertext: []byte(text),
		SentAtMs:   uint64(rec.SentAtMs),
	}
	payload, err := n.sealAppMessage(t, appMsg)
	if err != nil {
		rec.Status = "failed"
		rec.Error = err.Error()
		n.appendHistory(rec)
		return rec, err
	}

	ackCh := make(chan protocol.AppAckPayload, 1)
	n.appState.mu.Lock()
	n.appState.pending[mid] = ackCh
	n.appState.mu.Unlock()

	defer func() {
		n.appState.mu.Lock()
		delete(n.appState.pending, mid)
		n.appState.mu.Unlock()
	}()

	sendStart := time.Now()
	sendErr := n.tunnelMgr.SendTunnelData(ctx, tunnelID, tunnel.TunnelKindApp, protocol.TunnelDirForward, payload)
	if sendErr != nil {
		var he *transport.HopError
		if errors.As(sendErr, &he) {
			rec.DetectMs = float64(time.Since(sendStart).Microseconds()) / 1000.0
			log.Printf("send_message %x: hop %x failed, trying standby pool", mid[:4], he.NodeID[:4])
			switched := false
			switchStart := time.Now()
			for _, standby := range n.tunnelMgr.StandbyFromPool() {
				if standby.ID == tunnelID {
					continue
				}
				log.Printf("send_message %x: switching to standby tunnel %x", mid[:4], standby.ID[:4])
				rec.TunnelID = standby.ID
				rec.Switched = true
				appMsg.TunnelID = standby.ID
				payload2, err2 := n.sealAppMessage(standby, appMsg)
				if err2 != nil {
					sendErr = err2
					continue
				}
				sendErr = n.tunnelMgr.SendTunnelData(ctx, standby.ID, tunnel.TunnelKindApp, protocol.TunnelDirForward, payload2)
				if sendErr == nil {
					rec.SwitchMs = float64(time.Since(switchStart).Microseconds()) / 1000.0
					switched = true
					break
				}
				var he2 *transport.HopError
				if !errors.As(sendErr, &he2) {
					break
				}
			}
			if !switched && sendErr != nil {
				log.Printf("send_message %x: no standby, rebuilding tunnel with exclude=%x", mid[:4], he.NodeID[:4])
				rebuildStart := time.Now()
				t2, _, err2 := n.BuildTunnelExcluding(ctx, to, n.cfg.TunnelRelayRatingEnabled, t.E2ESession() != nil, he.NodeID)
				if err2 == nil {
					rec.TunnelID = t2.ID
					rec.Recovered = true
					appMsg.TunnelID = t2.ID
					payload2, err3 := n.sealAppMessage(t2, appMsg)
					if err3 == nil {
						sendErr = n.tunnelMgr.SendTunnelData(ctx, t2.ID, tunnel.TunnelKindApp, protocol.TunnelDirForward, payload2)
						if sendErr == nil {
							rec.RecoveryMs = float64(time.Since(rebuildStart).Microseconds()) / 1000.0
						}
					} else {
						sendErr = err3
					}
				} else {
					sendErr = err2
				}
			}
		}
		if sendErr != nil {
			rec.Status = "failed"
			rec.Error = sendErr.Error()
			n.appendHistory(rec)
			return rec, sendErr
		}
	}

	select {
	case ack := <-ackCh:
		rec.Status = "delivered"
		rec.DeliveredAtMs = int64(ack.DeliveredAtMs)
		n.appendHistory(rec)
		return rec, nil
	case <-ctx.Done():
		rec.Status = "timeout"
		rec.Error = "app_ack timeout"
		n.appendHistory(rec)
		return rec, ctx.Err()
	case <-time.After(time.Duration(n.cfg.TunnelAckTimeoutMs) * time.Millisecond):
		rec.Status = "timeout"
		rec.Error = "app_ack timeout"
		n.appendHistory(rec)
		return rec, fmt.Errorf("app_ack timeout")
	}
}

func (n *Node) sealAppMessage(t *tunnel.Tunnel, appMsg protocol.AppMessagePayload) ([]byte, error) {
	raw, err := protocol.EncodePayload(appMsg)
	if err != nil {
		return nil, err
	}
	if sess := t.E2ESession(); sess != nil {
		ct, err := sess.Seal(security.DirectionI2R, raw, nil)
		if err != nil {
			return nil, err
		}
		return ct, nil
	}
	return raw, nil
}

func (n *Node) deliverAppAck(ack protocol.AppAckPayload) {
	n.appState.mu.Lock()
	if ch, ok := n.appState.pending[ack.MessageID]; ok {
		select {
		case ch <- ack:
		default:
		}
	}
	for i := range n.appState.history {
		if n.appState.history[i].MessageID == ack.MessageID {
			n.appState.history[i].Status = "delivered"
			n.appState.history[i].DeliveredAtMs = int64(ack.DeliveredAtMs)
			break
		}
	}
	n.appState.mu.Unlock()
}

func (n *Node) handleAppMessage(f *protocol.Frame) (*protocol.Frame, error) {
	p, err := protocol.DecodeAppMessage(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode APP_MESSAGE: %w", err)
	}
	if !bytesEqual(p.ToNodeID, n.nodeID) {
		return nil, fmt.Errorf("app_message: destination mismatch")
	}
	if n.tunnelDedup.Seen(p.MessageID) {
		log.Printf("app_message %x: duplicate ignored", p.MessageID[:4])
		payload, _ := protocol.EncodePayload(protocol.AppAckPayload{
			MessageID:     p.MessageID,
			DeliveredAtMs: uint64(time.Now().UnixMilli()),
		})
		return &protocol.Frame{
			Version:   n.cfg.ProtocolVersion,
			Type:      protocol.TypeAppAck,
			RequestID: f.RequestID,
			Payload:   payload,
		}, nil
	}
	n.tunnelDedup.Mark(p.MessageID)

	body := p.Ciphertext
	if t, ok := n.tunnelMgr.Get(p.TunnelID); ok {
		if sess := t.E2ESession(); sess != nil && len(p.Ciphertext) > 0 {
			out, err := sess.Open(security.DirectionR2I, p.Ciphertext, nil)
			if err != nil {
				return nil, fmt.Errorf("app_message: decrypt: %w", err)
			}
			body = out
		}
	}
	log.Printf("app_message %x: received from %x len=%d", p.MessageID[:4], p.FromNodeID[:4], len(body))

	payload, err := protocol.EncodePayload(protocol.AppAckPayload{
		MessageID:     p.MessageID,
		DeliveredAtMs: uint64(time.Now().UnixMilli()),
	})
	if err != nil {
		return nil, err
	}
	return &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypeAppAck,
		RequestID: f.RequestID,
		Payload:   payload,
	}, nil
}

func (n *Node) handleAppAck(f *protocol.Frame) (*protocol.Frame, error) {
	p, err := protocol.DecodeAppAck(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode APP_ACK: %w", err)
	}
	n.deliverAppAck(p)
	return nil, nil
}

func (n *Node) appendHistory(rec MessageRecord) {
	n.appState.mu.Lock()
	defer n.appState.mu.Unlock()
	n.appState.history = append(n.appState.history, rec)
}

func (n *Node) MessageHistory() []MessageRecord {
	n.appState.mu.Lock()
	defer n.appState.mu.Unlock()
	out := make([]MessageRecord, len(n.appState.history))
	copy(out, n.appState.history)
	return out
}
