package security

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"seti-p2p/internal/identity"
)

func mkTestIdentity(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, []byte) {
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

func mkTestSession(t *testing.T) *Session {
	t.Helper()
	_, cliPriv, _ := mkTestIdentity(t)
	_, srvPriv, srvID := mkTestIdentity(t)

	ephI, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ephR, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ss, err := ephI.ECDH(ephR.PublicKey())
	if err != nil {
		t.Fatal(err)
	}

	cliPub := cliPriv.Public().(ed25519.PublicKey)
	cliNID, err := identity.NodeIDFromPublicKey(cliPub)
	if err != nil {
		t.Fatal(err)
	}
	srvPub := srvPriv.Public().(ed25519.PublicKey)
	cliDER, err := identity.CanonicalPublicKey(cliPub)
	if err != nil {
		t.Fatal(err)
	}
	srvDER, err := identity.CanonicalPublicKey(srvPub)
	if err != nil {
		t.Fatal(err)
	}

	sessionID := make([]byte, SessionIDSize)
	if _, err := rand.Read(sessionID); err != nil {
		t.Fatal(err)
	}

	tr := &Transcript{
		InitiatorNodeID:         cliNID,
		InitiatorIdentityPubDER: cliDER,
		InitiatorEphemeralPub:   ephI.PublicKey().Bytes(),
		ResponderNodeID:         srvID,
		ResponderIdentityPubDER: srvDER,
		ResponderEphemeralPub:   ephR.PublicKey().Bytes(),
		InitiatorNonce:          bytes.Repeat([]byte{0x01}, NonceSize),
		ResponderNonce:          bytes.Repeat([]byte{0x02}, NonceSize),
		SessionID:               sessionID,
	}
	s, err := deriveSession(ss, tr)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSessionCounterExhausted(t *testing.T) {
	s := mkTestSession(t)

	s.i2rSend = ^uint64(0)
	if _, err := s.Seal(DirectionI2R, []byte("x"), nil); err == nil {
		t.Fatal("seal must fail on exhausted send counter (i2r)")
	}

	s.i2rRecv = ^uint64(0)
	if _, err := s.Open(DirectionI2R, []byte{0x00}, nil); err == nil {
		t.Fatal("open must fail on exhausted recv counter (i2r)")
	}

	s.r2iSend = ^uint64(0)
	if _, err := s.Seal(DirectionR2I, []byte("x"), nil); err == nil {
		t.Fatal("seal must fail on exhausted send counter (r2i)")
	}

	s.r2iRecv = ^uint64(0)
	if _, err := s.Open(DirectionR2I, []byte{0x00}, nil); err == nil {
		t.Fatal("open must fail on exhausted recv counter (r2i)")
	}
}
