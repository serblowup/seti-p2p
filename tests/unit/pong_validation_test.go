package unit

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"net"
	"testing"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/identity"
	"seti-p2p/internal/node"
	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/security"
)

type fakePongServer struct {
	t       *testing.T
	ln      net.Listener
	priv    ed25519.PrivateKey
	respond protocol.ContactWire
}

func newFakePongServer(t *testing.T) *fakePongServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nid, err := identity.NodeIDFromPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	s := &fakePongServer{
		t:    t,
		ln:   ln,
		priv: priv,
		respond: protocol.ContactWire{
			NodeID:            nid,
			IdentityAlgorithm: "ed25519",
			IdentityPublicKey: der,
			Host:              "127.0.0.1",
			Port:              port,
		},
	}
	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *fakePongServer) contactWire() protocol.ContactWire {
	return s.respond
}

func (s *fakePongServer) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *fakePongServer) handle(conn net.Conn) {
	defer conn.Close()
	hs, err := security.ServerHandshake(conn, s.priv, security.NewSessionReplayCache(16))
	if err != nil {
		return
	}
	sc := security.NewSecureConn(conn, hs.Session, false)
	defer sc.Close()

	f, err := sc.ReadFrame(2 * time.Second)
	if err != nil {
		return
	}
	if f.Type != protocol.TypePing {
		return
	}
	p, err := protocol.DecodePing(f.Payload)
	if err != nil {
		return
	}
	payload, _ := protocol.EncodePayload(protocol.PongPayload{
		Responder:            s.respond,
		PingTimestampMs:      p.TimestampMs,
		ResponderTimestampMs: uint64(time.Now().UnixMilli()),
	})
	resp := &protocol.Frame{
		Version:   1,
		Type:      protocol.TypePong,
		RequestID: f.RequestID,
		Payload:   payload,
	}
	_ = sc.WriteFrame(resp, 2*time.Second)
}

func newPingTestNode(t *testing.T) *node.Node {
	t.Helper()
	cfg := config.Default()
	cfg.StateDir = t.TempDir()
	cfg.ListenHost = "127.0.0.1"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	cfg.ListenPort = uint16(port)
	cfg.PingTimeoutMs = 1000
	cfg.ConnectTimeoutMs = 1000
	cfg.ReadTimeoutMs = 1000
	cfg.WriteTimeoutMs = 1000

	nd, err := node.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	t.Cleanup(func() { nd.Stop() })
	if err := nd.Start(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	return nd
}

func TestPingContactAcceptsValidPong(t *testing.T) {
	srv := newFakePongServer(t)
	w := srv.contactWire()

	c, err := routing.FromWire(w)
	if err != nil {
		t.Fatalf("FromWire: %v", err)
	}
	a := newPingTestNode(t)
	got, err := a.Ping(c)
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if !bytes.Equal(got.NodeID, c.NodeID) {
		t.Fatalf("Ping returned wrong NodeID")
	}
}

func TestPingContactRejectsEmptyPongPayload(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	pub, srvPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nid, err := identity.NodeIDFromPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	w := protocol.ContactWire{
		NodeID:            nid,
		IdentityAlgorithm: "ed25519",
		IdentityPublicKey: der,
		Host:              "127.0.0.1",
		Port:              port,
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				hs, err := security.ServerHandshake(conn, srvPriv, security.NewSessionReplayCache(16))
				if err != nil {
					return
				}
				sc := security.NewSecureConn(conn, hs.Session, false)
				defer sc.Close()
				f, err := sc.ReadFrame(2 * time.Second)
				if err != nil {
					return
				}
				resp := &protocol.Frame{
					Version:   1,
					Type:      protocol.TypePong,
					RequestID: f.RequestID,
					Payload:   nil,
				}
				_ = sc.WriteFrame(resp, 2*time.Second)
			}(conn)
		}
	}()

	c, err := routing.FromWire(w)
	if err != nil {
		t.Fatalf("FromWire: %v", err)
	}
	a := newPingTestNode(t)
	if _, err := a.Ping(c); err == nil {
		t.Fatal("Ping must reject empty PONG payload")
	}
}

func TestPingRejectsMismatchedResponder(t *testing.T) {
	srv := newFakePongServer(t)
	wOther := srv.contactWire()

	wGoodPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nidGood, err := identity.NodeIDFromPublicKey(wGoodPub)
	if err != nil {
		t.Fatal(err)
	}
	derGood, err := x509.MarshalPKIXPublicKey(wGoodPub)
	if err != nil {
		t.Fatal(err)
	}
	wGood := protocol.ContactWire{
		NodeID:            nidGood,
		IdentityAlgorithm: "ed25519",
		IdentityPublicKey: derGood,
		Host:              "127.0.0.1",
		Port:              wOther.Port,
	}

	c, err := routing.FromWire(wGood)
	if err != nil {
		t.Fatalf("FromWire(wGood): %v", err)
	}

	a := newPingTestNode(t)
	if _, err := a.Ping(c); err == nil {
		t.Fatal("Ping must reject mismatched responder NodeID")
	}
}

func TestPingContactRejectsZeroResponder(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	_, srvPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nid, err := identity.NodeIDFromPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	w := protocol.ContactWire{
		NodeID:            nid,
		IdentityAlgorithm: "ed25519",
		IdentityPublicKey: der,
		Host:              "127.0.0.1",
		Port:              port,
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				hs, err := security.ServerHandshake(conn, srvPriv, security.NewSessionReplayCache(16))
				if err != nil {
					return
				}
				sc := security.NewSecureConn(conn, hs.Session, false)
				defer sc.Close()
				f, err := sc.ReadFrame(2 * time.Second)
				if err != nil {
					return
				}
				p, err := protocol.DecodePing(f.Payload)
				if err != nil {
					return
				}
				payload, _ := protocol.EncodePayload(protocol.PongPayload{
					Responder:            protocol.ContactWire{},
					PingTimestampMs:      p.TimestampMs,
					ResponderTimestampMs: uint64(time.Now().UnixMilli()),
				})
				resp := &protocol.Frame{
					Version:   1,
					Type:      protocol.TypePong,
					RequestID: f.RequestID,
					Payload:   payload,
				}
				_ = sc.WriteFrame(resp, 2*time.Second)
			}(conn)
		}
	}()

	c, err := routing.FromWire(w)
	if err != nil {
		t.Fatalf("FromWire: %v", err)
	}
	a := newPingTestNode(t)
	if _, err := a.Ping(c); err == nil {
		t.Fatal("Ping must reject zero responder")
	}
}
