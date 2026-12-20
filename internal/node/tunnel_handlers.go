package node

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/tunnel"
	"time"
)

func (n *Node) handleTunnelBuild(f *protocol.Frame) (*protocol.Frame, error) {
	req, err := protocol.DecodeTunnelBuild(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode TUNNEL_BUILD: %w", err)
	}
	if len(req.Path) == 0 {
		return nil, fmt.Errorf("tunnel_build: empty path")
	}
	if int(req.HopIndex) >= len(req.Path) {
		return nil, fmt.Errorf("tunnel_build: hop_index %d out of path", req.HopIndex)
	}
	if req.ExpiresAtUnix <= time.Now().Unix() {
		return nil, fmt.Errorf("tunnel_build: expired")
	}
	if int(req.HopIndex) >= int(req.MaxHops) {
		return nil, fmt.Errorf("tunnel_build: max_hops exceeded")
	}
	if len(req.InitNodeID) != 32 {
		return nil, fmt.Errorf("tunnel_build: init_node_id length")
	}
	initContact, err := routing.FromWire(req.InitContact)
	if err != nil {
		return nil, fmt.Errorf("tunnel_build: bad init_contact: %w", err)
	}
	if !bytes.Equal(initContact.NodeID, req.InitNodeID) {
		return nil, fmt.Errorf("tunnel_build: init_contact node_id mismatch")
	}
	current := req.Path[req.HopIndex]
	if !bytes.Equal(current.NodeID, n.nodeID) {
		return nil, fmt.Errorf("tunnel_build: hop is not self")
	}
	routePath, err := contactWiresToContacts(req.Path)
	if err != nil {
		return nil, fmt.Errorf("tunnel_build: %w", err)
	}
	isDestination := int(req.HopIndex) == len(req.Path)-1
	if isDestination {
		self, err := n.SelfContact()
		if err != nil {
			return nil, err
		}
		route := tunnel.Route{
			TunnelID:         req.TunnelID,
			Path:             routePath,
			MaxHops:          req.MaxHops,
			ExpiresAt:        time.Unix(req.ExpiresAtUnix, 0),
			InitiatorID:      append([]byte(nil), req.InitNodeID...),
			InitiatorContact: initContact,
			DestinationID:    append([]byte(nil), self.NodeID...),
		}
		t := tunnel.NewTunnel(req.TunnelID, route)
		if _, err := t.ApplyEvent(tunnel.EventBuildOK); err != nil {
			return nil, err
		}
		n.tunnelMgr.AddIncoming(t)
		log.Printf("tunnel %x: destination accepted path=%d", req.TunnelID[:4], len(req.Path))
		payload, err := protocol.EncodePayload(protocol.TunnelBuildOKPayload{
			TunnelID:       req.TunnelID,
			HopIndex:       req.HopIndex,
			Relay:          self.ToWire(),
			AcceptedAtUnix: time.Now().Unix(),
		})
		if err != nil {
			return nil, err
		}
		return &protocol.Frame{
			Version:   n.cfg.ProtocolVersion,
			Type:      protocol.TypeTunnelBuildOK,
			RequestID: f.RequestID,
			Payload:   payload,
		}, nil
	}
	self, err := n.SelfContact()
	if err != nil {
		return nil, err
	}
	forwardReq := req
	forwardReq.HopIndex = req.HopIndex + 1
	raw, err := protocol.EncodePayload(forwardReq)
	if err != nil {
		return nil, err
	}
	nextHop, err := routing.FromWire(req.Path[req.HopIndex+1])
	if err != nil {
		return nil, fmt.Errorf("tunnel_build: next hop contact: %w", err)
	}
	frame := &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypeTunnelBuild,
		RequestID: protocol.NewRequestID(),
		Payload:   raw,
	}
	ctx, cancel := context.WithTimeout(n.baseContext(), time.Duration(n.cfg.ReadTimeoutMs)*time.Millisecond*5)
	defer cancel()
	resp, err := n.rpcClient.Call(ctx, nextHop, frame, protocol.TypeTunnelBuildOK)
	if err != nil {
		log.Printf("tunnel %x: relay hop=%d forward failed: %v", req.TunnelID[:4], req.HopIndex, err)
		payload, encErr := protocol.EncodePayload(protocol.TunnelBuildFailPayload{
			TunnelID: req.TunnelID,
			HopIndex: req.HopIndex,
			Reason:   sanitizeErr(err),
		})
		if encErr != nil {
			return nil, encErr
		}
		return &protocol.Frame{
			Version:   n.cfg.ProtocolVersion,
			Type:      protocol.TypeTunnelBuildFail,
			RequestID: f.RequestID,
			Payload:   payload,
		}, nil
	}
	_ = resp
	route := tunnel.Route{
		TunnelID:         req.TunnelID,
		Path:             routePath,
		MaxHops:          req.MaxHops,
		ExpiresAt:        time.Unix(req.ExpiresAtUnix, 0),
		InitiatorID:      append([]byte(nil), req.InitNodeID...),
		InitiatorContact: initContact,
		DestinationID:    append([]byte(nil), req.Path[len(req.Path)-1].NodeID...),
	}
	t := tunnel.NewTunnel(req.TunnelID, route)
	if _, err := t.ApplyEvent(tunnel.EventBuildOK); err != nil {
		return nil, err
	}
	n.tunnelMgr.AddIncoming(t)
	log.Printf("tunnel %x: relay hop=%d accepted", req.TunnelID[:4], req.HopIndex)
	payload, err := protocol.EncodePayload(protocol.TunnelBuildOKPayload{
		TunnelID:       req.TunnelID,
		HopIndex:       req.HopIndex,
		Relay:          self.ToWire(),
		AcceptedAtUnix: time.Now().Unix(),
	})
	if err != nil {
		return nil, err
	}
	return &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypeTunnelBuildOK,
		RequestID: f.RequestID,
		Payload:   payload,
	}, nil
}

func (n *Node) handleTunnelBuildOK(f *protocol.Frame) (*protocol.Frame, error) {
	p, err := protocol.DecodeTunnelBuildOK(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode TUNNEL_BUILD_OK: %w", err)
	}
	if _, err := routing.FromWire(p.Relay); err != nil {
		return nil, fmt.Errorf("tunnel_build_ok: bad relay contact: %w", err)
	}
	return nil, nil
}

func (n *Node) handleTunnelBuildFail(f *protocol.Frame) (*protocol.Frame, error) {
	p, err := protocol.DecodeTunnelBuildFail(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode TUNNEL_BUILD_FAIL: %w", err)
	}
	if t, ok := n.tunnelMgr.Get(p.TunnelID); ok {
		if _, err := t.ApplyEvent(tunnel.EventBuildFail); err != nil {
			log.Printf("tunnel %x: build_fail transition: %v", p.TunnelID[:4], err)
		}
	}
	log.Printf("tunnel %x: build failed hop=%d reason=%q", p.TunnelID[:4], p.HopIndex, p.Reason)
	return nil, nil
}

func (n *Node) handleTunnelData(f *protocol.Frame) (*protocol.Frame, error) {
	p, err := protocol.DecodeTunnelData(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode TUNNEL_DATA: %w", err)
	}
	t, ok := n.tunnelMgr.Get(p.TunnelID)
	if !ok {
		return nil, fmt.Errorf("tunnel_data: unknown tunnel")
	}

	selfIdx := -1
	for i, c := range t.Route.Path {
		if bytes.Equal(c.NodeID, n.nodeID) {
			selfIdx = i
			break
		}
	}

	if selfIdx == -1 {
		if bytes.Equal(n.nodeID, t.Route.InitiatorID) && p.Dir == protocol.TunnelDirBackward {
			if err := n.DeliverIncoming(p.TunnelID, p.Kind, p.Dir, p.Ciphertext); err != nil {
				log.Printf("tunnel %x: deliver: %v", p.TunnelID[:4], err)
			}
			payload, err := protocol.EncodePayload(protocol.TunnelAckPayload{TunnelID: p.TunnelID, Seq: p.Seq})
			if err != nil {
				return nil, err
			}
			return &protocol.Frame{
				Version:   n.cfg.ProtocolVersion,
				Type:      protocol.TypeTunnelAck,
				RequestID: f.RequestID,
				Payload:   payload,
			}, nil
		}
		return nil, fmt.Errorf("tunnel_data: self not in path")
	}

	var nextHop routing.Contact
	var hasNext bool

	if p.Dir == protocol.TunnelDirForward {
		if selfIdx+1 < len(t.Route.Path) {
			nextHop = t.Route.Path[selfIdx+1]
			hasNext = true
		}
	} else {
		if selfIdx-1 >= 0 {
			nextHop = t.Route.Path[selfIdx-1]
			hasNext = true
		} else if selfIdx == 0 {
			nextHop = t.Route.InitiatorContact
			hasNext = true
		}
	}

	if !hasNext {
		if err := n.DeliverIncoming(p.TunnelID, p.Kind, p.Dir, p.Ciphertext); err != nil {
			log.Printf("tunnel %x: deliver: %v", p.TunnelID[:4], err)
		}
	} else {
		forwardReq := p
		raw, err := protocol.EncodePayload(forwardReq)
		if err != nil {
			return nil, err
		}
		frame := &protocol.Frame{
			Version:   n.cfg.ProtocolVersion,
			Type:      protocol.TypeTunnelData,
			RequestID: protocol.NewRequestID(),
			Payload:   raw,
		}
		ctx, cancel := context.WithTimeout(n.baseContext(), time.Duration(n.cfg.ReadTimeoutMs)*time.Millisecond)
		defer cancel()
		if _, err := n.rpcClient.Call(ctx, nextHop, frame, protocol.TypeTunnelAck); err != nil {
			n.tunnelMgr.OnHopFailure(t, nextHop.NodeID)
			log.Printf("tunnel %x: forward to %x failed: %v",
				p.TunnelID[:4], nextHop.NodeID[:4], err)
			ep, encErr := protocol.EncodePayload(protocol.ErrorPayload{
				Code:         "forward_failed",
				Message:      sanitizeErr(err),
				FailedNodeID: append([]byte(nil), nextHop.NodeID...),
			})
			if encErr != nil {
				return nil, encErr
			}
			return &protocol.Frame{
				Version:   n.cfg.ProtocolVersion,
				Type:      protocol.TypeError,
				RequestID: f.RequestID,
				Payload:   ep,
			}, nil
		}
	}
	payload, err := protocol.EncodePayload(protocol.TunnelAckPayload{TunnelID: p.TunnelID, Seq: p.Seq})
	if err != nil {
		return nil, err
	}
	return &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypeTunnelAck,
		RequestID: f.RequestID,
		Payload:   payload,
	}, nil
}

func (n *Node) handleTunnelAck(f *protocol.Frame) (*protocol.Frame, error) {
	p, err := protocol.DecodeTunnelAck(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode TUNNEL_ACK: %w", err)
	}
	if t, ok := n.tunnelMgr.Get(p.TunnelID); ok {
		t.RecordAck(p.Seq)
	}
	return nil, nil
}

func (n *Node) handleTunnelClose(f *protocol.Frame) (*protocol.Frame, error) {
	p, err := protocol.DecodeTunnelClose(f.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode TUNNEL_CLOSE: %w", err)
	}
	if t, ok := n.tunnelMgr.Get(p.TunnelID); ok {
		_, _ = t.ApplyEvent(tunnel.EventClose)
	}
	n.tunnelMgr.Remove(p.TunnelID)
	log.Printf("tunnel %x: closed reason=%q", p.TunnelID[:4], p.Reason)
	payload, err := protocol.EncodePayload(protocol.TunnelAckPayload{TunnelID: p.TunnelID, Seq: 0})
	if err != nil {
		return nil, err
	}
	return &protocol.Frame{
		Version:   n.cfg.ProtocolVersion,
		Type:      protocol.TypeTunnelAck,
		RequestID: f.RequestID,
		Payload:   payload,
	}, nil
}

func contactWiresToContacts(ws []protocol.ContactWire) ([]routing.Contact, error) {
	out := make([]routing.Contact, 0, len(ws))
	for i, w := range ws {
		c, err := routing.FromWire(w)
		if err != nil {
			return nil, fmt.Errorf("path[%d]: %w", i, err)
		}
		out = append(out, c)
	}
	return out, nil
}
