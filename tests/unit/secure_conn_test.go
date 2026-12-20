package unit

import (
	"bytes"
	"log"
	"net"
	"testing"
	"time"

	"seti-p2p/internal/protocol"
	"seti-p2p/internal/security"
)

func setupSecurePair(t *testing.T) (*security.SecureConn, *security.SecureConn) {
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
	cliSC := security.NewSecureConn(cliConn, hs.Session, true)
	srvSC := sr.sc
	t.Cleanup(func() { cliSC.Close(); srvSC.Close() })
	return cliSC, srvSC
}

func TestSecureConnRoundTrip(t *testing.T) {
	cliSC, srvSC := setupSecurePair(t)

	f := &protocol.Frame{
		Version:   1,
		Type:      protocol.TypePing,
		RequestID: protocol.NewRequestID(),
		Payload:   []byte("payload"),
	}
	if err := cliSC.WriteFrame(f, time.Second); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	got, err := srvSC.ReadFrame(time.Second)
	if err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}
	if !bytes.Equal(got.Payload, f.Payload) {
		t.Fatal("payload mismatch")
	}
	if got.RequestID != f.RequestID {
		t.Fatal("request_id mismatch")
	}
}

func TestSecureConnTamperedCiphertext(t *testing.T) {
	_, cliPriv, _ := mustIdentity(t)
	_, srvPriv, srvID := mustIdentity(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	type srvRes struct {
		res *security.HandshakeResult
		err error
	}
	srvCh := make(chan srvRes, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			srvCh <- srvRes{nil, err}
			return
		}
		r, err := security.ServerHandshake(c, srvPriv, security.NewSessionReplayCache(16))
		srvCh <- srvRes{r, err}
	}()

	cliConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cliConn.Close()

	cr, err := security.ClientHandshake(cliConn, cliPriv, srvID)
	if err != nil {
		t.Fatalf("ClientHandshake: %v", err)
	}
	sr := <-srvCh
	if sr.err != nil {
		t.Fatalf("ServerHandshake: %v", sr.err)
	}

	plain := []byte("secret")
	aad := []byte("hdr")
	ct, err := cr.Session.Seal(security.DirectionI2R, plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	ct[0] ^= 0xff
	if _, err := sr.res.Session.Open(security.DirectionI2R, ct, aad); err == nil {
		t.Fatal("tampered ciphertext must fail")
	}
}

func TestSecureConnReplayRejected(t *testing.T) {
	_, cliPriv, _ := mustIdentity(t)
	_, srvPriv, srvID := mustIdentity(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	type srvRes struct {
		res *security.HandshakeResult
		err error
	}
	srvCh := make(chan srvRes, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			srvCh <- srvRes{nil, err}
			return
		}
		r, err := security.ServerHandshake(c, srvPriv, security.NewSessionReplayCache(16))
		srvCh <- srvRes{r, err}
	}()

	cliConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cliConn.Close()

	cr, err := security.ClientHandshake(cliConn, cliPriv, srvID)
	if err != nil {
		t.Fatalf("ClientHandshake: %v", err)
	}
	sr := <-srvCh
	if sr.err != nil {
		t.Fatalf("ServerHandshake: %v", sr.err)
	}

	plain := []byte("once")
	aad := []byte("hdr")
	ct, err := cr.Session.Seal(security.DirectionI2R, plain, aad)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sr.res.Session.Open(security.DirectionI2R, ct, aad); err != nil {
		t.Fatalf("first open: %v", err)
	}
	if _, err := sr.res.Session.Open(security.DirectionI2R, ct, aad); err == nil {
		t.Fatal("replay must be rejected")
	}
}

func TestSessionCloseRejectsOps(t *testing.T) {
	cliSC, _ := setupSecurePair(t)
	sess := cliSC.Session()
	sess.Close()
	if _, err := sess.Seal(security.DirectionI2R, []byte("x"), nil); err == nil {
		t.Fatal("seal after close must fail")
	}
	if _, err := sess.Open(security.DirectionI2R, []byte{0x00}, nil); err == nil {
		t.Fatal("open after close must fail")
	}
}

func TestNoPayloadInLogs(t *testing.T) {
	var buf bytes.Buffer
	prev := log.Writer()
	prevFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prev)
		log.SetFlags(prevFlags)
	})

	cliSC, srvSC := setupSecurePair(t)

	pingPayload, _ := protocol.EncodePayload(protocol.PingPayload{
		Sender: protocol.ContactWire{
			NodeID:            make([]byte, 32),
			IdentityAlgorithm: "ed25519",
			IdentityPublicKey: []byte{0x30, 0x2a},
			Host:              "127.0.0.1",
			Port:              9100,
		},
		TimestampMs: 1,
	})
	f := &protocol.Frame{
		Version:   1,
		Type:      protocol.TypePing,
		RequestID: protocol.NewRequestID(),
		Payload:   pingPayload,
	}
	if err := cliSC.WriteFrame(f, time.Second); err != nil {
		t.Fatalf("WriteFrame: %v", err)
	}
	if _, err := srvSC.ReadFrame(time.Second); err != nil {
		t.Fatalf("ReadFrame: %v", err)
	}

	logged := buf.String()
	for _, marker := range []string{
		`"sender":`,
		`"node_id":`,
		`"identity_public_key":`,
		`"timestamp_ms":`,
		`"target_node_id":`,
		`"record":`,
		`"contacts":`,
	} {
		if bytes.Contains([]byte(logged), []byte(marker)) {
			t.Fatalf("payload marker %q found in logs: %q", marker, logged)
		}
	}
}
