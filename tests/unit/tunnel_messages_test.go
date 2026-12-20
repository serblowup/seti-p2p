package unit

import (
	"bytes"
	"testing"

	"seti-p2p/internal/protocol"
)

func sampleContactForTunnel(id byte) protocol.ContactWire {
	nid := make([]byte, 32)
	nid[31] = id
	return protocol.ContactWire{
		NodeID:            nid,
		IdentityAlgorithm: "ed25519",
		IdentityPublicKey: []byte{0x30, 0x2a},
		Host:              "127.0.0.1",
		Port:              9100 + uint16(id),
	}
}

func TestTunnelBuildPayloadRoundTrip(t *testing.T) {
	p := protocol.TunnelBuildPayload{
		TunnelID:      [16]byte{1, 2, 3, 4},
		Path:          []protocol.ContactWire{sampleContactForTunnel(1), sampleContactForTunnel(2), sampleContactForTunnel(3)},
		HopIndex:      0,
		MaxHops:       5,
		ExpiresAtUnix: 1730000000,
		InitNodeID:    make([]byte, 32),
		InitContact:   sampleContactForTunnel(9),
		E2EPub:        bytes.Repeat([]byte{0xaa}, 32),
		E2ENonce:      bytes.Repeat([]byte{0xbb}, 32),
	}
	raw, err := protocol.EncodePayload(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := protocol.DecodeTunnelBuild(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.TunnelID != p.TunnelID || got.HopIndex != p.HopIndex || got.MaxHops != p.MaxHops {
		t.Fatalf("header fields mismatch")
	}
	if len(got.Path) != 3 {
		t.Fatalf("path len=%d, want 3", len(got.Path))
	}
	if !bytes.Equal(got.InitContact.NodeID, p.InitContact.NodeID) {
		t.Fatal("InitContact node_id mismatch")
	}
	if got.InitContact.Host != p.InitContact.Host || got.InitContact.Port != p.InitContact.Port {
		t.Fatal("InitContact address mismatch")
	}
	if !bytes.Equal(got.E2EPub, p.E2EPub) {
		t.Fatal("E2EPub mismatch")
	}
}

func TestTunnelBuildOKPayloadRoundTrip(t *testing.T) {
	p := protocol.TunnelBuildOKPayload{
		TunnelID:       [16]byte{9},
		HopIndex:       2,
		Relay:          sampleContactForTunnel(7),
		AcceptedAtUnix: 1730000000,
	}
	raw, _ := protocol.EncodePayload(p)
	got, err := protocol.DecodeTunnelBuildOK(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.HopIndex != 2 || got.TunnelID != p.TunnelID {
		t.Fatal("round trip mismatch")
	}
}

func TestTunnelBuildFailPayloadRoundTrip(t *testing.T) {
	p := protocol.TunnelBuildFailPayload{TunnelID: [16]byte{1}, HopIndex: 1, Reason: "unreachable"}
	raw, _ := protocol.EncodePayload(p)
	got, err := protocol.DecodeTunnelBuildFail(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Reason != "unreachable" {
		t.Fatal("reason mismatch")
	}
}

func TestTunnelDataPayloadRoundTrip(t *testing.T) {
	p := protocol.TunnelDataPayload{
		TunnelID:   [16]byte{2},
		Seq:        42,
		Kind:       1,
		Ciphertext: []byte{0xde, 0xad},
		Nonce:      bytes.Repeat([]byte{0xcc}, 12),
	}
	raw, _ := protocol.EncodePayload(p)
	got, err := protocol.DecodeTunnelData(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Seq != 42 || got.Kind != 1 {
		t.Fatal("seq/kind mismatch")
	}
	if !bytes.Equal(got.Ciphertext, p.Ciphertext) {
		t.Fatal("ciphertext mismatch")
	}
}

func TestTunnelAckPayloadRoundTrip(t *testing.T) {
	p := protocol.TunnelAckPayload{TunnelID: [16]byte{3}, Seq: 7}
	raw, _ := protocol.EncodePayload(p)
	got, err := protocol.DecodeTunnelAck(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Seq != 7 {
		t.Fatal("seq mismatch")
	}
}

func TestTunnelClosePayloadRoundTrip(t *testing.T) {
	p := protocol.TunnelClosePayload{TunnelID: [16]byte{4}, Reason: "ttl"}
	raw, _ := protocol.EncodePayload(p)
	got, err := protocol.DecodeTunnelClose(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Reason != "ttl" {
		t.Fatal("reason mismatch")
	}
}

func TestAppMessagePayloadRoundTrip(t *testing.T) {
	p := protocol.AppMessagePayload{
		MessageID:  [16]byte{5},
		FromNodeID: make([]byte, 32),
		ToNodeID:   make([]byte, 32),
		TunnelID:   [16]byte{6},
		Seq:        9,
		Ciphertext: []byte{0x01, 0x02, 0x03},
		Nonce:      bytes.Repeat([]byte{0xdd}, 12),
		SentAtMs:   1730000000000,
	}
	raw, _ := protocol.EncodePayload(p)
	got, err := protocol.DecodeAppMessage(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Seq != 9 || got.MessageID != p.MessageID {
		t.Fatal("fields mismatch")
	}
}

func TestAppAckPayloadRoundTrip(t *testing.T) {
	p := protocol.AppAckPayload{MessageID: [16]byte{7}, DeliveredAtMs: 1730000000123}
	raw, _ := protocol.EncodePayload(p)
	got, err := protocol.DecodeAppAck(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.DeliveredAtMs != p.DeliveredAtMs {
		t.Fatal("delivered_at mismatch")
	}
}

func TestTunnelDecodeRejectsUnknownField(t *testing.T) {
	raw := []byte(`{"tunnel_id":[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"seq":1,"kind":1,"ciphertext":"","nonce":"","extra":42}`)
	if _, err := protocol.DecodeTunnelData(raw); err == nil {
		t.Fatal("unknown field must be rejected")
	}
}

func TestTunnelDecodeRejectsTrailing(t *testing.T) {
	raw := []byte(`{"tunnel_id":[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"seq":1} trailing`)
	if _, err := protocol.DecodeTunnelAck(raw); err == nil {
		t.Fatal("trailing data must be rejected")
	}
}
