package tunnel

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

type TunnelDataSender interface {
	SendTunnelData(ctx context.Context, tunnelID [16]byte, kind uint8, dir uint8, payload []byte) error
}

type TunnelConn struct {
	ctx      context.Context
	tunnelID [16]byte
	sender   TunnelDataSender
	kind     uint8
	dir      uint8
	mu       sync.Mutex
	rbuf     bytes.Buffer
	closed   bool
	notify   chan struct{}
}

func NewTunnelConn(ctx context.Context, tunnelID [16]byte, sender TunnelDataSender, kind uint8, dir uint8) *TunnelConn {
	return &TunnelConn{
		ctx:      ctx,
		tunnelID: tunnelID,
		sender:   sender,
		kind:     kind,
		dir:      dir,
		notify:   make(chan struct{}, 1),
	}
}

func (c *TunnelConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	cp := append([]byte(nil), p...)
	if err := c.sender.SendTunnelData(c.ctx, c.tunnelID, c.kind, c.dir, cp); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *TunnelConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		c.mu.Lock()
		if c.closed && c.rbuf.Len() == 0 {
			c.mu.Unlock()
			return 0, io.EOF
		}
		if c.rbuf.Len() > 0 {
			n, err := c.rbuf.Read(p)
			c.mu.Unlock()
			return n, err
		}
		c.mu.Unlock()
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-c.ctx.Done():
			timer.Stop()
			return 0, c.ctx.Err()
		case <-c.notify:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (c *TunnelConn) Deliver(kind uint8, payload []byte) error {
	if kind != c.kind {
		return errors.New("tunnel_conn: unexpected kind")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return errors.New("tunnel_conn: closed")
	}
	c.rbuf.Write(payload)
	c.mu.Unlock()
	select {
	case c.notify <- struct{}{}:
	default:
	}
	return nil
}

func (c *TunnelConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	select {
	case c.notify <- struct{}{}:
	default:
	}
	return nil
}
