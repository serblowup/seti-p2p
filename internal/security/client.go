package security

import (
	"context"
	"crypto/ed25519"
	"net"
)

type Client struct {
	priv ed25519.PrivateKey
}

func NewClient(priv ed25519.PrivateKey) *Client {
	return &Client{priv: priv}
}

func (c *Client) Handshake(ctx context.Context, conn net.Conn, expectedPeerID []byte) (*HandshakeResult, error) {
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	return ClientHandshake(conn, c.priv, expectedPeerID)
}
