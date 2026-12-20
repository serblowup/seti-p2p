package unit

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"
	"time"

	"seti-p2p/internal/identity"
	"seti-p2p/internal/security"
)

func mustIdentity(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nid, err := identity.NodeIDFromPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv, nid
}

func secureConnPair(t *testing.T) (*security.SecureConn, *security.SecureConn) {
	t.Helper()
	_, cliPriv, _ := mustIdentity(t)
	_, srvPriv, srvID := mustIdentity(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	type srvRes struct {
		sc  *security.SecureConn
		err error
	}
	srvCh := make(chan srvRes, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			srvCh <- srvRes{nil, err}
			return
		}
		hs, err := security.ServerHandshake(c, srvPriv, security.NewSessionReplayCache(16))
		if err != nil {
			c.Close()
			srvCh <- srvRes{nil, err}
			return
		}
		srvCh <- srvRes{security.NewSecureConn(c, hs.Session, false), nil}
	}()

	cliConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	hs, err := security.ClientHandshake(cliConn, cliPriv, srvID)
	if err != nil {
		t.Fatalf("ClientHandshake: %v", err)
	}
	sr := <-srvCh
	if sr.err != nil {
		t.Fatalf("ServerHandshake: %v", sr.err)
	}
	client := security.NewSecureConn(cliConn, hs.Session, true)
	server := sr.sc
	t.Cleanup(func() { client.Close(); server.Close() })
	return client, server
}

func dialSecure(t *testing.T, addr string) (*security.SecureConn, func()) {
	t.Helper()
	_, cliPriv, _ := mustIdentity(t)
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	hs, err := security.ClientHandshake(conn, cliPriv, nil)
	if err != nil {
		conn.Close()
		t.Fatalf("ClientHandshake: %v", err)
	}
	sc := security.NewSecureConn(conn, hs.Session, true)
	return sc, func() { sc.Close() }
}
