package security

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"sync"

	"seti-p2p/internal/identity"
	"seti-p2p/internal/protocol"
)

type HandshakeResult struct {
	Session *Session
	PeerID  []byte
}

func ClientHandshake(conn io.ReadWriter, selfPriv ed25519.PrivateKey, expectedPeerID []byte) (*HandshakeResult, error) {
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	nonceI := make([]byte, NonceSize)
	if _, err := rand.Read(nonceI); err != nil {
		return nil, err
	}
	sessionID := make([]byte, SessionIDSize)
	if _, err := rand.Read(sessionID); err != nil {
		return nil, err
	}

	selfPub := selfPriv.Public().(ed25519.PublicKey)
	selfNodeID, err := identity.NodeIDFromPublicKey(selfPub)
	if err != nil {
		return nil, err
	}
	selfDER, err := identity.CanonicalPublicKey(selfPub)
	if err != nil {
		return nil, err
	}

	init := protocol.AKEInitPayload{
		InitiatorNodeID:         selfNodeID,
		InitiatorIdentityPubDER: selfDER,
		InitiatorEphemeralPub:   eph.PublicKey().Bytes(),
		InitiatorNonce:          nonceI,
		SessionID:               sessionID,
	}
	if err := writeAKE(conn, protocol.TypeAKEInit, init); err != nil {
		return nil, err
	}

	resp, err := readAKEResp(conn)
	if err != nil {
		return nil, err
	}

	if subtle.ConstantTimeCompare(resp.SessionID, sessionID) != 1 {
		return nil, errors.New("ake: session_id mismatch")
	}
	if len(expectedPeerID) > 0 && subtle.ConstantTimeCompare(resp.ResponderNodeID, expectedPeerID) != 1 {
		return nil, errors.New("ake: responder node_id mismatch")
	}

	peerPub, err := identity.ParsePublicKeyDER(resp.ResponderIdentityPubDER)
	if err != nil {
		return nil, fmt.Errorf("ake: parse responder pub: %w", err)
	}
	if err := identity.VerifyNodeID(resp.ResponderNodeID, peerPub); err != nil {
		return nil, fmt.Errorf("ake: responder node_id mismatch: %w", err)
	}

	t := &Transcript{
		InitiatorNodeID:         selfNodeID,
		InitiatorIdentityPubDER: selfDER,
		InitiatorEphemeralPub:   eph.PublicKey().Bytes(),
		ResponderNodeID:         resp.ResponderNodeID,
		ResponderIdentityPubDER: resp.ResponderIdentityPubDER,
		ResponderEphemeralPub:   resp.ResponderEphemeralPub,
		InitiatorNonce:          nonceI,
		ResponderNonce:          resp.ResponderNonce,
		SessionID:               sessionID,
	}
	if !ed25519.Verify(peerPub, t.Bytes(), resp.Signature) {
		return nil, errors.New("ake: responder signature invalid")
	}

	peerEph, err := ecdh.X25519().NewPublicKey(resp.ResponderEphemeralPub)
	if err != nil {
		return nil, fmt.Errorf("ake: responder ephemeral: %w", err)
	}
	ss, err := eph.ECDH(peerEph)
	if err != nil {
		return nil, fmt.Errorf("ake: ecdh: %w", err)
	}

	sigI := ed25519.Sign(selfPriv, t.Bytes())
	if err := writeAKE(conn, protocol.TypeAKEFin, protocol.AKEFinPayload{Signature: sigI}); err != nil {
		return nil, err
	}

	sess, err := deriveSession(ss, t)
	if err != nil {
		return nil, err
	}
	zeroize(ss)
	return &HandshakeResult{Session: sess, PeerID: append([]byte(nil), resp.ResponderNodeID...)}, nil
}

func ServerHandshake(conn io.ReadWriter, selfPriv ed25519.PrivateKey, replay *SessionReplayCache) (*HandshakeResult, error) {
	init, err := readAKEInit(conn)
	if err != nil {
		return nil, err
	}
	if replay != nil && replay.Seen(init.SessionID) {
		return nil, errors.New("ake: replayed session_id")
	}
	if len(init.InitiatorNodeID) != 32 {
		return nil, errors.New("ake: bad initiator node_id")
	}
	if len(init.SessionID) != SessionIDSize {
		return nil, errors.New("ake: bad session_id size")
	}
	if len(init.InitiatorNonce) != NonceSize {
		return nil, errors.New("ake: bad initiator nonce")
	}
	peerPub, err := identity.ParsePublicKeyDER(init.InitiatorIdentityPubDER)
	if err != nil {
		return nil, fmt.Errorf("ake: parse initiator pub: %w", err)
	}
	if err := identity.VerifyNodeID(init.InitiatorNodeID, peerPub); err != nil {
		return nil, fmt.Errorf("ake: initiator node_id mismatch: %w", err)
	}
	peerEph, err := ecdh.X25519().NewPublicKey(init.InitiatorEphemeralPub)
	if err != nil {
		return nil, fmt.Errorf("ake: initiator ephemeral: %w", err)
	}

	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	nonceR := make([]byte, NonceSize)
	if _, err := rand.Read(nonceR); err != nil {
		return nil, err
	}

	selfPub := selfPriv.Public().(ed25519.PublicKey)
	selfNodeID, err := identity.NodeIDFromPublicKey(selfPub)
	if err != nil {
		return nil, err
	}
	selfDER, err := identity.CanonicalPublicKey(selfPub)
	if err != nil {
		return nil, err
	}

	t := &Transcript{
		InitiatorNodeID:         init.InitiatorNodeID,
		InitiatorIdentityPubDER: init.InitiatorIdentityPubDER,
		InitiatorEphemeralPub:   init.InitiatorEphemeralPub,
		ResponderNodeID:         selfNodeID,
		ResponderIdentityPubDER: selfDER,
		ResponderEphemeralPub:   eph.PublicKey().Bytes(),
		InitiatorNonce:          init.InitiatorNonce,
		ResponderNonce:          nonceR,
		SessionID:               init.SessionID,
	}
	sigR := ed25519.Sign(selfPriv, t.Bytes())

	resp := protocol.AKERespPayload{
		ResponderNodeID:         selfNodeID,
		ResponderIdentityPubDER: selfDER,
		ResponderEphemeralPub:   eph.PublicKey().Bytes(),
		ResponderNonce:          nonceR,
		SessionID:               init.SessionID,
		Signature:               sigR,
	}
	if err := writeAKE(conn, protocol.TypeAKEResp, resp); err != nil {
		return nil, err
	}

	fin, err := readAKEFin(conn)
	if err != nil {
		return nil, err
	}
	if !ed25519.Verify(peerPub, t.Bytes(), fin.Signature) {
		return nil, errors.New("ake: initiator signature invalid")
	}

	ss, err := eph.ECDH(peerEph)
	if err != nil {
		return nil, fmt.Errorf("ake: ecdh: %w", err)
	}
	sess, err := deriveSession(ss, t)
	if err != nil {
		return nil, err
	}
	zeroize(ss)
	if replay != nil {
		replay.Mark(init.SessionID)
	}
	return &HandshakeResult{Session: sess, PeerID: append([]byte(nil), init.InitiatorNodeID...)}, nil
}

type SessionReplayCache struct {
	mu    sync.Mutex
	limit int
	seen  map[string]struct{}
	order []string
}

func NewSessionReplayCache(limit int) *SessionReplayCache {
	if limit <= 0 {
		limit = 1024
	}
	return &SessionReplayCache{limit: limit, seen: map[string]struct{}{}}
}

func (c *SessionReplayCache) Seen(id []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.seen[string(id)]
	return ok
}

func (c *SessionReplayCache) Mark(id []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k := string(id)
	if _, ok := c.seen[k]; ok {
		return
	}
	c.seen[k] = struct{}{}
	c.order = append(c.order, k)
	if len(c.order) > c.limit {
		old := c.order[0]
		c.order = c.order[1:]
		delete(c.seen, old)
	}
}