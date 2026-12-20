package unit

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"testing"

	"seti-p2p/internal/identity"
	"seti-p2p/internal/protocol"
	"seti-p2p/internal/security"
)

func TestAKEHandshakeSuccess(t *testing.T) {
	_, cliPriv, cliID := mustIdentity(t)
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
	if !bytes.Equal(sr.res.PeerID, cliID) {
		t.Fatal("server saw wrong peer id")
	}
	if !bytes.Equal(cr.PeerID, srvID) {
		t.Fatal("client saw wrong peer id")
	}

	plain := []byte("hello world")
	aad := []byte("hdr")
	ct, err := cr.Session.Seal(security.DirectionI2R, plain, aad)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	pt, err := sr.res.Session.Open(security.DirectionI2R, ct, aad)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !bytes.Equal(pt, plain) {
		t.Fatal("roundtrip mismatch")
	}

	ctI2R, err := cr.Session.Seal(security.DirectionI2R, plain, aad)
	if err != nil {
		t.Fatalf("seal i2r: %v", err)
	}
	if _, err := cr.Session.Open(security.DirectionR2I, ctI2R, aad); err == nil {
		t.Fatal("k_i2r must not decrypt as k_r2i")
	}
}

func TestAKEWrongPeerID(t *testing.T) {
	_, cliPriv, _ := mustIdentity(t)
	_, srvPriv, _ := mustIdentity(t)
	wrongID := make([]byte, 32)
	wrongID[0] = 0xff

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = security.ServerHandshake(c, srvPriv, security.NewSessionReplayCache(16))
	}()

	cliConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cliConn.Close()

	if _, err := security.ClientHandshake(cliConn, cliPriv, wrongID); err == nil {
		t.Fatal("expected error for wrong expected peer id")
	}
}

func TestSessionReplayCache(t *testing.T) {
	c := security.NewSessionReplayCache(2)
	id1 := []byte("id1-0123456789ab")
	id2 := []byte("id2-0123456789ab")
	id3 := []byte("id3-0123456789ab")
	if c.Seen(id1) {
		t.Fatal("fresh cache must not contain id1")
	}
	c.Mark(id1)
	c.Mark(id2)
	if !c.Seen(id1) || !c.Seen(id2) {
		t.Fatal("cache must remember id1 and id2")
	}
	c.Mark(id3)
	if !c.Seen(id3) {
		t.Fatal("cache must remember id3")
	}
	if c.Seen(id1) {
		t.Fatal("id1 must be evicted when limit=2")
	}
}

func TestTranscriptCanonical(t *testing.T) {
	t1 := &security.Transcript{
		InitiatorNodeID:         bytes.Repeat([]byte{0xaa}, 32),
		InitiatorIdentityPubDER: []byte{0x30, 0x2a},
		InitiatorEphemeralPub:   bytes.Repeat([]byte{0xbb}, 32),
		ResponderNodeID:         bytes.Repeat([]byte{0xcc}, 32),
		ResponderIdentityPubDER: []byte{0x30, 0x2a},
		ResponderEphemeralPub:   bytes.Repeat([]byte{0xdd}, 32),
		InitiatorNonce:          bytes.Repeat([]byte{0x01}, 32),
		ResponderNonce:          bytes.Repeat([]byte{0x02}, 32),
		SessionID:               bytes.Repeat([]byte{0x03}, 16),
	}
	h1 := t1.Hash()

	t2 := *t1
	t2.InitiatorNonce = append([]byte(nil), t1.InitiatorNonce...)
	if h1 != t2.Hash() {
		t.Fatal("transcript hash not deterministic")
	}

	t2.SessionID = append([]byte(nil), t1.SessionID...)
	t2.SessionID[0] ^= 0xff
	if h1 == t2.Hash() {
		t.Fatal("session_id change must change hash")
	}
}

func TestTranscriptHasDomainPrefix(t *testing.T) {
	tr := &security.Transcript{
		InitiatorNodeID:         make([]byte, 32),
		InitiatorIdentityPubDER: []byte{0x30, 0x2a},
		InitiatorEphemeralPub:   make([]byte, 32),
		ResponderNodeID:         make([]byte, 32),
		ResponderIdentityPubDER: []byte{0x30, 0x2a},
		ResponderEphemeralPub:   make([]byte, 32),
		InitiatorNonce:          make([]byte, 32),
		ResponderNonce:          make([]byte, 32),
		SessionID:               make([]byte, 16),
	}
	b := tr.Bytes()
	if !bytes.HasPrefix(b, []byte(security.Domain+"\n")) {
		t.Fatalf("transcript must start with %q", security.Domain)
	}
}

func TestTestVectors(t *testing.T) {
	seedInitiator := sha256.Sum256([]byte("seti-p2p/ake/test/initiator"))
	seedResponder := sha256.Sum256([]byte("seti-p2p/ake/test/responder"))
	cliPriv := ed25519.NewKeyFromSeed(seedInitiator[:])
	srvPriv := ed25519.NewKeyFromSeed(seedResponder[:])
	cliPub := cliPriv.Public().(ed25519.PublicKey)
	srvPub := srvPriv.Public().(ed25519.PublicKey)

	cliID, _ := identity.NodeIDFromPublicKey(cliPub)
	srvID, _ := identity.NodeIDFromPublicKey(srvPub)
	cliDER, _ := identity.CanonicalPublicKey(cliPub)
	srvDER, _ := identity.CanonicalPublicKey(srvPub)

	ephI, _ := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x11}, 32))
	ephR, _ := ecdh.X25519().NewPrivateKey(bytes.Repeat([]byte{0x22}, 32))

	tr := &security.Transcript{
		InitiatorNodeID:         cliID,
		InitiatorIdentityPubDER: cliDER,
		InitiatorEphemeralPub:   ephI.PublicKey().Bytes(),
		ResponderNodeID:         srvID,
		ResponderIdentityPubDER: srvDER,
		ResponderEphemeralPub:   ephR.PublicKey().Bytes(),
		InitiatorNonce:          bytes.Repeat([]byte{0x33}, 32),
		ResponderNonce:          bytes.Repeat([]byte{0x44}, 32),
		SessionID:               []byte("0123456789abcdef"),
	}
	h := tr.Hash()
	want := "828000a1c35af150d1003dc3e6630c8390a7c1655d5cef337694a28ffe160178"
	got := hex.EncodeToString(h[:])
	if got != want {
		t.Fatalf("transcript_hash=%s, want %s", got, want)
	}
}

func TestAKETamperedInitRejected(t *testing.T) {
	_, cliPriv, _ := mustIdentity(t)
	_, srvPriv, _ := mustIdentity(t)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = security.ServerHandshake(c, srvPriv, security.NewSessionReplayCache(16))
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, security.NonceSize)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	sessionID := make([]byte, security.SessionIDSize)
	if _, err := rand.Read(sessionID); err != nil {
		t.Fatal(err)
	}
	pub := cliPriv.Public().(ed25519.PublicKey)
	nid, err := identity.NodeIDFromPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	der, err := identity.CanonicalPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}

	init := protocol.AKEInitPayload{
		InitiatorNodeID:         nid,
		InitiatorIdentityPubDER: der,
		InitiatorEphemeralPub:   eph.PublicKey().Bytes(),
		InitiatorNonce:          nonce,
		SessionID:               sessionID,
	}
	raw, err := protocol.EncodePayload(init)
	if err != nil {
		t.Fatal(err)
	}
	f := &protocol.Frame{
		Version:   1,
		Type:      protocol.TypeAKEInit,
		RequestID: protocol.NewRequestID(),
		Payload:   raw,
	}
	if _, err := conn.Write(f.Marshal()); err != nil {
		t.Fatal(err)
	}

	respFrame, err := protocol.ReadFrame(conn, 1, protocol.MaxFramePayload)
	if err != nil {
		t.Fatalf("read AKE_RESP: %v", err)
	}
	resp, err := protocol.DecodeAKEResp(respFrame.Payload)
	if err != nil {
		t.Fatalf("decode AKE_RESP: %v", err)
	}
	peerPub, err := identity.ParsePublicKeyDER(resp.ResponderIdentityPubDER)
	if err != nil {
		t.Fatalf("parse responder pub: %v", err)
	}

	tr := &security.Transcript{
		InitiatorNodeID:         nid,
		InitiatorIdentityPubDER: der,
		InitiatorEphemeralPub:   eph.PublicKey().Bytes(),
		ResponderNodeID:         resp.ResponderNodeID,
		ResponderIdentityPubDER: resp.ResponderIdentityPubDER,
		ResponderEphemeralPub:   resp.ResponderEphemeralPub,
		InitiatorNonce:          nonce,
		ResponderNonce:          resp.ResponderNonce,
		SessionID:               sessionID,
	}
	if !ed25519.Verify(peerPub, tr.Bytes(), resp.Signature) {
		t.Fatal("honest transcript signature must verify")
	}

	tr2 := *tr
	tr2.InitiatorNonce = append([]byte(nil), nonce...)
	tr2.InitiatorNonce[0] ^= 0xff
	if ed25519.Verify(peerPub, tr2.Bytes(), resp.Signature) {
		t.Fatal("tampered nonce must invalidate signature")
	}
}

func TestAKEReplayedSessionIDRejected(t *testing.T) {
	_, cliPriv, _ := mustIdentity(t)
	_, srvPriv, srvID := mustIdentity(t)
	cache := security.NewSessionReplayCache(16)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	type srvRes struct {
		err error
	}
	srvCh := make(chan srvRes, 2)
	go func() {
		for i := 0; i < 2; i++ {
			c, err := ln.Accept()
			if err != nil {
				srvCh <- srvRes{err}
				return
			}
			_, err = security.ServerHandshake(c, srvPriv, cache)
			srvCh <- srvRes{err}
			_ = c.Close()
		}
	}()

	sessionID := make([]byte, security.SessionIDSize)
	if _, err := rand.Read(sessionID); err != nil {
		t.Fatal(err)
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, security.NonceSize)
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	pub := cliPriv.Public().(ed25519.PublicKey)
	nid, err := identity.NodeIDFromPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	der, err := identity.CanonicalPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}

	buildInit := func() []byte {
		init := protocol.AKEInitPayload{
			InitiatorNodeID:         nid,
			InitiatorIdentityPubDER: der,
			InitiatorEphemeralPub:   eph.PublicKey().Bytes(),
			InitiatorNonce:          nonce,
			SessionID:               sessionID,
		}
		raw, err := protocol.EncodePayload(init)
		if err != nil {
			t.Fatal(err)
		}
		f := &protocol.Frame{
			Version:   1,
			Type:      protocol.TypeAKEInit,
			RequestID: protocol.NewRequestID(),
			Payload:   raw,
		}
		return f.Marshal()
	}

	conn1, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn1.Write(buildInit()); err != nil {
		t.Fatal(err)
	}
	respFrame, err := protocol.ReadFrame(conn1, 1, protocol.MaxFramePayload)
	if err != nil {
		t.Fatalf("read AKE_RESP: %v", err)
	}
	resp, err := protocol.DecodeAKEResp(respFrame.Payload)
	if err != nil {
		t.Fatalf("decode AKE_RESP: %v", err)
	}
	peerPub, err := identity.ParsePublicKeyDER(resp.ResponderIdentityPubDER)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(resp.ResponderNodeID, srvID) {
		t.Fatalf("responder node_id mismatch")
	}
	tr := &security.Transcript{
		InitiatorNodeID:         nid,
		InitiatorIdentityPubDER: der,
		InitiatorEphemeralPub:   eph.PublicKey().Bytes(),
		ResponderNodeID:         resp.ResponderNodeID,
		ResponderIdentityPubDER: resp.ResponderIdentityPubDER,
		ResponderEphemeralPub:   resp.ResponderEphemeralPub,
		InitiatorNonce:          nonce,
		ResponderNonce:          resp.ResponderNonce,
		SessionID:               sessionID,
	}
	if !ed25519.Verify(peerPub, tr.Bytes(), resp.Signature) {
		t.Fatal("responder signature invalid")
	}
	sigI := ed25519.Sign(cliPriv, tr.Bytes())
	finRaw, err := protocol.EncodePayload(protocol.AKEFinPayload{Signature: sigI})
	if err != nil {
		t.Fatal(err)
	}
	fin := &protocol.Frame{
		Version:   1,
		Type:      protocol.TypeAKEFin,
		RequestID: protocol.NewRequestID(),
		Payload:   finRaw,
	}
	if _, err := conn1.Write(fin.Marshal()); err != nil {
		t.Fatal(err)
	}
	if r := <-srvCh; r.err != nil {
		t.Fatalf("first ServerHandshake: %v", r.err)
	}
	conn1.Close()

	conn2, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn2.Write(buildInit()); err != nil {
		t.Fatal(err)
	}
	conn2.Close()
	if r := <-srvCh; r.err == nil {
		t.Fatal("expected server to reject replayed session_id")
	}
}
