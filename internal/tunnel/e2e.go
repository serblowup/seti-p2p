package tunnel

import (
	"context"
	"crypto/ed25519"
	"errors"
	"seti-p2p/internal/protocol"
	"seti-p2p/internal/security"
	"time"
)

const (
	TunnelKindApp       uint8 = 0x01
	TunnelKindHandshake uint8 = 0x02
	TunnelKindRaw       uint8 = 0x03
	TunnelKindFile      uint8 = 0x04
)

func BuildE2EClient(ctx context.Context, tunnelID [16]byte, sender TunnelDataSender, selfPriv ed25519.PrivateKey, expectedPeerID []byte, conn *TunnelConn) (*security.Session, error) {
	done := make(chan struct{})
	var (
		hs  *security.HandshakeResult
		err error
	)
	go func() {
		defer close(done)
		hs, err = security.ClientHandshake(conn, selfPriv, expectedPeerID)
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(10 * time.Second):
		return nil, errors.New("tunnel e2e: handshake timeout")
	case <-done:
		if err != nil {
			return nil, err
		}
		_ = conn.Close()
		return hs.Session, nil
	}
}

func BuildE2EServer(ctx context.Context, tunnelID [16]byte, sender TunnelDataSender, selfPriv ed25519.PrivateKey) (*security.Session, error) {
	conn := NewTunnelConn(ctx, tunnelID, sender, TunnelKindHandshake, protocol.TunnelDirBackward)
	done := make(chan struct{})
	var (
		hs  *security.HandshakeResult
		err error
	)
	go func() {
		defer close(done)
		hs, err = security.ServerHandshake(conn, selfPriv, nil)
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(10 * time.Second):
		return nil, errors.New("tunnel e2e: server handshake timeout")
	case <-done:
		if err != nil {
			return nil, err
		}
		_ = conn.Close()
		return hs.Session, nil
	}
}
