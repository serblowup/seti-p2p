package transport

import (
	"context"
	"errors"
	"time"

	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/security"
)

type RPCClient struct {
	ProtoVersion uint8
	MaxPayload   int
	ConnectTO    time.Duration
	ReadTO       time.Duration
	WriteTO      time.Duration

	Sec *security.Client
}

func (c *RPCClient) Call(ctx context.Context, peer routing.Contact, req *protocol.Frame, expectedResponseType uint8) (*protocol.Frame, error) {
	if c.Sec == nil {
		return nil, errors.New("rpc: security client not configured")
	}
	conn, err := Dial(ctx, peer.Host, peer.Port, c.ConnectTO)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	hsCtx, hsCancel := context.WithTimeout(ctx, c.ConnectTO)
	defer hsCancel()
	hs, err := c.Sec.Handshake(hsCtx, conn, peer.NodeID)
	if err != nil {
		return nil, err
	}
	sc := security.NewSecureConn(conn, hs.Session, true)
	defer sc.Close()

	if err := sc.WriteFrame(req, c.WriteTO); err != nil {
		return nil, err
	}
	for {
		resp, err := sc.ReadFrame(c.ReadTO)
		if err != nil {
			return nil, err
		}
		if resp.RequestID != req.RequestID {
			return nil, errors.New("unexpected request_id in response")
		}
		if resp.Type == protocol.TypeError {
			ep, _ := protocol.DecodeError(resp.Payload)
			return nil, errors.New("peer error: " + ep.Code + ": " + ep.Message)
		}
		if resp.Type != expectedResponseType {
			return nil, errors.New("unexpected response type")
		}
		return resp, nil
	}
}