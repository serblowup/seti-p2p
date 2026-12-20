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

func remainingTimeout(ctx context.Context, fallback time.Duration) (time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl)
		if rem <= 0 {
			return 0, context.DeadlineExceeded
		}
		if fallback <= 0 || rem < fallback {
			return rem, nil
		}
	}
	return fallback, nil
}

func (c *RPCClient) Call(ctx context.Context, peer routing.Contact, req *protocol.Frame, expectedResponseType uint8) (*protocol.Frame, error) {
	if c.Sec == nil {
		return nil, errors.New("rpc: security client not configured")
	}
	dialTO, err := remainingTimeout(ctx, c.ConnectTO)
	if err != nil {
		return nil, err
	}
	conn, err := Dial(ctx, peer.Host, peer.Port, dialTO)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	hsTO, err := remainingTimeout(ctx, c.ConnectTO)
	if err != nil {
		return nil, err
	}
	hsCtx, hsCancel := context.WithTimeout(ctx, hsTO)
	defer hsCancel()
	hs, err := c.Sec.Handshake(hsCtx, conn, peer.NodeID)
	if err != nil {
		return nil, err
	}
	sc := security.NewSecureConn(conn, hs.Session, true)
	defer sc.Close()

	writeTO, err := remainingTimeout(ctx, c.WriteTO)
	if err != nil {
		return nil, err
	}
	if err := sc.WriteFrame(req, writeTO); err != nil {
		return nil, err
	}
	for {
		readTO, err := remainingTimeout(ctx, c.ReadTO)
		if err != nil {
			return nil, err
		}
		resp, err := sc.ReadFrame(readTO)
		if err != nil {
			return nil, err
		}
		if resp.RequestID != req.RequestID {
			return nil, errors.New("unexpected request_id in response")
		}
		if resp.Type == protocol.TypeError {
			ep, _ := protocol.DecodeError(resp.Payload)
			baseErr := errors.New("peer error: " + ep.Code + ": " + ep.Message)
			if len(ep.FailedNodeID) == 32 {
				return nil, &HopError{NodeID: append([]byte(nil), ep.FailedNodeID...), Err: baseErr}
			}
			return nil, baseErr
		}
		if resp.Type != expectedResponseType {
			return nil, errors.New("unexpected response type")
		}
		return resp, nil
	}
}
