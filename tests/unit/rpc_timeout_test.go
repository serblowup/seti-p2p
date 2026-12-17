package unit

import (
	"context"
	"net"
	"testing"
	"time"

	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/security"
	"seti-p2p/internal/transport"
)

func TestRPCCallRespectsShortContextDeadline(t *testing.T) {
	_, srvPriv, srvID := mustIdentity(t)
	_, cliPriv, _ := mustIdentity(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		hs, err := security.ServerHandshake(conn, srvPriv, nil)
		if err != nil {
			return
		}
		sc := security.NewSecureConn(conn, hs.Session, false)
		defer sc.Close()
		_, _ = sc.ReadFrame(2 * time.Second)
		time.Sleep(2 * time.Second)
	}()

	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	cli := &transport.RPCClient{
		ProtoVersion: 1,
		MaxPayload:   protocol.MaxFramePayload,
		ConnectTO:    3 * time.Second,
		ReadTO:       5 * time.Second,
		WriteTO:      5 * time.Second,
		Sec:          security.NewClient(cliPriv),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err = cli.Call(ctx, routing.Contact{NodeID: srvID, Host: "127.0.0.1", Port: port}, validPingFrame(t), protocol.TypePong)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
	if elapsed > 1200*time.Millisecond {
		t.Fatalf("Call took %v; expected it to be bounded by 200ms context deadline, not 5s ReadTO", elapsed)
	}
}
