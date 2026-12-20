package security

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

const Domain = "seti-p2p/ake"

const NonceSize = 32

const SessionIDSize = 16

type Transcript struct {
	InitiatorNodeID         []byte
	InitiatorIdentityPubDER []byte
	InitiatorEphemeralPub   []byte

	ResponderNodeID         []byte
	ResponderIdentityPubDER []byte
	ResponderEphemeralPub   []byte

	InitiatorNonce []byte
	ResponderNonce []byte
	SessionID      []byte
}

func (t *Transcript) Bytes() []byte {
	var b strings.Builder
	b.Grow(512)
	b.WriteString(Domain)
	b.WriteByte('\n')
	b.WriteString("initiator_node_id=")
	b.WriteString(hex.EncodeToString(t.InitiatorNodeID))
	b.WriteByte('\n')
	b.WriteString("initiator_identity_pub=")
	b.WriteString(hex.EncodeToString(t.InitiatorIdentityPubDER))
	b.WriteByte('\n')
	b.WriteString("initiator_ephemeral_pub=")
	b.WriteString(hex.EncodeToString(t.InitiatorEphemeralPub))
	b.WriteByte('\n')
	b.WriteString("responder_node_id=")
	b.WriteString(hex.EncodeToString(t.ResponderNodeID))
	b.WriteByte('\n')
	b.WriteString("responder_identity_pub=")
	b.WriteString(hex.EncodeToString(t.ResponderIdentityPubDER))
	b.WriteByte('\n')
	b.WriteString("responder_ephemeral_pub=")
	b.WriteString(hex.EncodeToString(t.ResponderEphemeralPub))
	b.WriteByte('\n')
	b.WriteString("initiator_nonce=")
	b.WriteString(hex.EncodeToString(t.InitiatorNonce))
	b.WriteByte('\n')
	b.WriteString("responder_nonce=")
	b.WriteString(hex.EncodeToString(t.ResponderNonce))
	b.WriteByte('\n')
	b.WriteString("session_id=")
	b.WriteString(hex.EncodeToString(t.SessionID))
	b.WriteByte('\n')
	return []byte(b.String())
}

func (t *Transcript) Hash() [32]byte {
	return sha256.Sum256(t.Bytes())
}
