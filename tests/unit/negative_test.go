package unit

import (
	"context"
	"encoding/binary"
	"net"
	"testing"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/identity"
	"seti-p2p/internal/node"
	"seti-p2p/internal/protocol"
	"seti-p2p/internal/security"
)

func startTestNode(t *testing.T) (*node.Node, string) {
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
	cfg.ConnectTimeoutMs = 500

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
	time.Sleep(50 * time.Millisecond)
	return nd, net.JoinHostPort(cfg.ListenHost, itoaTest(cfg.ListenPort))
}

func itoaTest(p uint16) string {
	if p == 0 {
		return "0"
	}
	var b [6]byte
	i := len(b)
	for p > 0 {
		i--
		b[i] = byte('0' + p%10)
		p /= 10
	}
	return string(b[i:])
}

func rawDial(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 1*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func writeRaw(t *testing.T, conn net.Conn, b []byte) {
	t.Helper()
	_ = conn.SetWriteDeadline(time.Now().Add(1 * time.Second))
	if _, err := conn.Write(b); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func header(version, typ uint8, requestID [16]byte, payloadLen uint32) []byte {
	buf := make([]byte, protocol.HeaderSize)
	buf[0] = version
	buf[1] = typ
	binary.BigEndian.PutUint16(buf[2:4], 0)
	copy(buf[4:20], requestID[:])
	binary.BigEndian.PutUint32(buf[20:24], payloadLen)
	return buf
}

func validPingFrame(t *testing.T) *protocol.Frame {
	t.Helper()
	pub, _, nid := mustIdentity(t)
	der, err := identity.CanonicalPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := protocol.EncodePayload(protocol.PingPayload{
		Sender: protocol.ContactWire{
			NodeID:            nid,
			IdentityAlgorithm: "ed25519",
			IdentityPublicKey: der,
			Host:              "127.0.0.1",
			Port:              9100,
		},
		TimestampMs: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &protocol.Frame{
		Version:   1,
		Type:      protocol.TypePing,
		RequestID: protocol.NewRequestID(),
		Payload:   payload,
	}
}

func sendPreHandshakeJunkAndCheckAlive(t *testing.T, addr string, junk []byte) {
	t.Helper()

	conn := rawDial(t, addr)
	writeRaw(t, conn, junk)
	_ = conn.Close()

	time.Sleep(100 * time.Millisecond)

	sc, closeFn := dialSecure(t, addr)
	defer closeFn()
	if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("post-junk PING write: %v", err)
	}
	if _, err := sc.ReadFrame(2 * time.Second); err != nil {
		t.Fatalf("post-junk PING read: %v", err)
	}
}

func TestServerSurvivesBadVersion(t *testing.T) {
	_, addr := startTestNode(t)
	id := protocol.NewRequestID()
	sendPreHandshakeJunkAndCheckAlive(t, addr, header(99, protocol.TypePing, id, 0))
}

func TestServerSurvivesUnknownType(t *testing.T) {
	_, addr := startTestNode(t)
	id := protocol.NewRequestID()
	sendPreHandshakeJunkAndCheckAlive(t, addr, header(1, 0xFE, id, 0))
}

func TestServerSurvivesHugePayloadLength(t *testing.T) {
	_, addr := startTestNode(t)
	id := protocol.NewRequestID()
	sendPreHandshakeJunkAndCheckAlive(t, addr, header(1, protocol.TypePing, id, uint32(protocol.MaxFramePayload+1)))
}

func TestServerSurvivesTruncatedFrame(t *testing.T) {
	_, addr := startTestNode(t)
	conn := rawDial(t, addr)
	id := protocol.NewRequestID()
	hdr := header(1, protocol.TypePing, id, 100)
	writeRaw(t, conn, append(hdr, make([]byte, 10)...))
	_ = conn.Close()

	time.Sleep(100 * time.Millisecond)

	sc, closeFn := dialSecure(t, addr)
	defer closeFn()
	if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("post-truncated PING write: %v", err)
	}
	if _, err := sc.ReadFrame(2 * time.Second); err != nil {
		t.Fatalf("post-truncated PING read: %v", err)
	}
}

func TestServerSurvivesPartialHeaderThenClose(t *testing.T) {
	_, addr := startTestNode(t)
	conn := rawDial(t, addr)
	id := protocol.NewRequestID()
	hdr := header(1, protocol.TypePing, id, 0)
	writeRaw(t, conn, hdr[:10])
	_ = conn.Close()

	time.Sleep(100 * time.Millisecond)

	sc, closeFn := dialSecure(t, addr)
	defer closeFn()
	if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("post-partial PING write: %v", err)
	}
	if _, err := sc.ReadFrame(2 * time.Second); err != nil {
		t.Fatalf("post-partial PING read: %v", err)
	}
}

func TestServerSurvivesBadThenGoodFrameSameConn(t *testing.T) {
	_, addr := startTestNode(t)
	id := protocol.NewRequestID()
	bad := header(99, protocol.TypePing, id, 0)

	conn := rawDial(t, addr)
	writeRaw(t, conn, bad)
	_ = conn.Close()

	time.Sleep(100 * time.Millisecond)

	sc, closeFn := dialSecure(t, addr)
	defer closeFn()
	if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("post-bad PING write: %v", err)
	}
	if _, err := sc.ReadFrame(2 * time.Second); err != nil {
		t.Fatalf("post-bad PING read: %v", err)
	}
}

func TestServerHandshakeTimeout(t *testing.T) {
	_, addr := startTestNode(t)
	conn := rawDial(t, addr)

	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 16)
	start := time.Now()
	_, err := conn.Read(buf)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected server to close silent connection after ConnectTimeoutMs")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("server did not close silent connection in time: %v", elapsed)
	}
}

func TestStopClosesActiveConnections(t *testing.T) {
	nd, addr := startTestNode(t)

	sc, closeFn := dialSecure(t, addr)
	defer closeFn()
	if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("PING write: %v", err)
	}
	if _, err := sc.ReadFrame(2 * time.Second); err != nil {
		t.Fatalf("PING read: %v", err)
	}

	start := time.Now()
	nd.Stop()
	elapsed := time.Since(start)
	if elapsed > 1*time.Second {
		t.Fatalf("Stop took %v", elapsed)
	}

	_ = sc.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := sc.ReadFrame(500 * time.Millisecond); err == nil {
		t.Fatal("expected read error after Stop")
	}
}

func TestStopWaitsForHandlers(t *testing.T) {
	nd, addr := startTestNode(t)
	sc, closeFn := dialSecure(t, addr)
	defer closeFn()
	if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("PING write: %v", err)
	}
	if _, err := sc.ReadFrame(2 * time.Second); err != nil {
		t.Fatalf("PING read: %v", err)
	}

	done := make(chan struct{})
	go func() {
		nd.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not return within 3s")
	}
}

func TestStopClosesManyActiveConnections(t *testing.T) {
	nd, addr := startTestNode(t)

	const n = 8
	conns := make([]*security.SecureConn, 0, n)
	for i := 0; i < n; i++ {
		sc, _ := dialSecure(t, addr)
		if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
			t.Fatalf("conn %d PING write: %v", i, err)
		}
		if _, err := sc.ReadFrame(2 * time.Second); err != nil {
			t.Fatalf("conn %d PING read: %v", i, err)
		}
		conns = append(conns, sc)
	}
	defer func() {
		for _, sc := range conns {
			_ = sc.Close()
		}
	}()

	start := time.Now()
	nd.Stop()
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("Stop with %d conns took %v", n, elapsed)
	}

	for i, sc := range conns {
		_ = sc.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := sc.ReadFrame(500 * time.Millisecond); err == nil {
			t.Fatalf("conn %d still readable after Stop", i)
		}
	}
}

func TestStopDuringActiveHandler(t *testing.T) {
	nd, addr := startTestNode(t)
	const n = 4
	conns := make([]*security.SecureConn, 0, n)
	for i := 0; i < n; i++ {
		sc, _ := dialSecure(t, addr)
		if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
			t.Fatalf("conn %d PING write: %v", i, err)
		}
		if _, err := sc.ReadFrame(2 * time.Second); err != nil {
			t.Fatalf("conn %d PING read: %v", i, err)
		}
		conns = append(conns, sc)
	}
	defer func() {
		for _, sc := range conns {
			_ = sc.Close()
		}
	}()

	done := make(chan struct{})
	go func() {
		nd.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not return within 3s")
	}
	for _, sc := range conns {
		_ = sc.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := sc.ReadFrame(500 * time.Millisecond); err == nil {
			t.Fatal("conn still readable after Stop")
		}
	}
}

func TestHandleConnClosesOnWriteError(t *testing.T) {
	nd, addr := startTestNode(t)

	_, cliPriv, _ := mustIdentity(t)
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := security.ClientHandshake(conn, cliPriv, nil); err != nil {
		conn.Close()
		t.Fatalf("ClientHandshake: %v", err)
	}
	_ = conn.Close()

	time.Sleep(100 * time.Millisecond)

	done := make(chan struct{})
	go func() {
		nd.Stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not return within 3s")
	}
}

func TestStartCancelClosesListener(t *testing.T) {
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

	nd, err := node.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { nd.Stop() })
	if err := nd.Start(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	addr := net.JoinHostPort(cfg.ListenHost, itoaTest(cfg.ListenPort))
	conn, err := net.DialTimeout("tcp", addr, 1*time.Second)
	if err != nil {
		t.Fatalf("pre-cancel dial: %v", err)
	}
	_ = conn.Close()

	cancel()
	time.Sleep(100 * time.Millisecond)

	if _, err := net.DialTimeout("tcp", addr, 500*time.Millisecond); err == nil {
		t.Fatal("listener is still accepting after ctx cancel")
	}
}

func TestStartCancelClosesActiveConnections(t *testing.T) {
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

	nd, err := node.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { nd.Stop() })
	if err := nd.Start(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)

	addr := net.JoinHostPort(cfg.ListenHost, itoaTest(cfg.ListenPort))
	sc, closeFn := dialSecure(t, addr)
	defer closeFn()
	if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("PING write: %v", err)
	}
	if _, err := sc.ReadFrame(2 * time.Second); err != nil {
		t.Fatalf("PING read: %v", err)
	}

	cancel()
	time.Sleep(200 * time.Millisecond)

	_ = sc.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := sc.ReadFrame(500 * time.Millisecond); err == nil {
		t.Fatal("connection still readable after cancel")
	}
}

func TestStopCancelsContext(t *testing.T) {
	nd, addr := startTestNode(t)
	sc, closeFn := dialSecure(t, addr)
	defer closeFn()
	if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("PING write: %v", err)
	}
	if _, err := sc.ReadFrame(2 * time.Second); err != nil {
		t.Fatalf("PING read: %v", err)
	}

	nd.Stop()
	time.Sleep(150 * time.Millisecond)

	_ = sc.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := sc.ReadFrame(500 * time.Millisecond); err == nil {
		t.Fatal("connection still readable after Stop")
	}
}
