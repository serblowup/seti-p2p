package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"seti-p2p/internal/store"
)

type ContactWire struct {
	NodeID            []byte `json:"node_id"`
	IdentityAlgorithm string `json:"identity_algorithm"`
	IdentityPublicKey []byte `json:"identity_public_key"`
	Host              string `json:"host"`
	Port              uint16 `json:"port"`
}

type PingPayload struct {
	Sender      ContactWire `json:"sender"`
	TimestampMs uint64      `json:"timestamp_ms"`
}

type PongPayload struct {
	Responder            ContactWire `json:"responder"`
	PingTimestampMs      uint64      `json:"ping_timestamp_ms"`
	ResponderTimestampMs uint64      `json:"responder_timestamp_ms"`
}

type FindNodeRequestPayload struct {
	Sender       ContactWire `json:"sender"`
	TargetNodeID []byte      `json:"target_node_id"`
}

type FindNodeResponsePayload struct {
	Responder    ContactWire   `json:"responder"`
	TargetNodeID []byte        `json:"target_node_id"`
	Contacts     []ContactWire `json:"contacts"`
}

type ErrorPayload struct {
	Code         string `json:"code"`
	Message      string `json:"message"`
	FailedNodeID []byte `json:"failed_node_id,omitempty"`
}

type StoreRequestPayload struct {
	Sender ContactWire      `json:"sender"`
	Record store.NodeRecord `json:"record"`
}

type StoreResponsePayload struct {
	Stored bool   `json:"stored"`
	Error  string `json:"error,omitempty"`
}

type FindValueRequestPayload struct {
	Sender ContactWire `json:"sender"`
	Key    []byte      `json:"key"`
}

type FindValueResponsePayload struct {
	Responder ContactWire       `json:"responder"`
	Key       []byte            `json:"key"`
	Record    *store.NodeRecord `json:"record,omitempty"`
	Contacts  []ContactWire     `json:"contacts,omitempty"`
}

type AKEInitPayload struct {
	InitiatorNodeID         []byte `json:"initiator_node_id"`
	InitiatorIdentityPubDER []byte `json:"initiator_identity_pub"`
	InitiatorEphemeralPub   []byte `json:"initiator_ephemeral_pub"`
	InitiatorNonce          []byte `json:"initiator_nonce"`
	SessionID               []byte `json:"session_id"`
}

type AKERespPayload struct {
	ResponderNodeID         []byte `json:"responder_node_id"`
	ResponderIdentityPubDER []byte `json:"responder_identity_pub"`
	ResponderEphemeralPub   []byte `json:"responder_ephemeral_pub"`
	ResponderNonce          []byte `json:"responder_nonce"`
	SessionID               []byte `json:"session_id"`
	Signature               []byte `json:"signature"`
}

type AKEFinPayload struct {
	Signature []byte `json:"signature"`
}

type TunnelBuildPayload struct {
	TunnelID      [16]byte      `json:"tunnel_id"`
	Path          []ContactWire `json:"path"`
	HopIndex      uint8         `json:"hop_index"`
	MaxHops       uint8         `json:"max_hops"`
	ExpiresAtUnix int64         `json:"expires_at_unix"`
	InitNodeID    []byte        `json:"init_node_id"`
	InitContact   ContactWire   `json:"init_contact"`
	E2EPub        []byte        `json:"e2e_pub"`
	E2ENonce      []byte        `json:"e2e_nonce"`
}

type TunnelBuildOKPayload struct {
	TunnelID       [16]byte    `json:"tunnel_id"`
	HopIndex       uint8       `json:"hop_index"`
	Relay          ContactWire `json:"relay"`
	AcceptedAtUnix int64       `json:"accepted_at_unix"`
}

type TunnelBuildFailPayload struct {
	TunnelID [16]byte `json:"tunnel_id"`
	HopIndex uint8    `json:"hop_index"`
	Reason   string   `json:"reason"`
}

const (
	TunnelDirForward  uint8 = 0x01
	TunnelDirBackward uint8 = 0x02
)

type TunnelDataPayload struct {
	TunnelID   [16]byte `json:"tunnel_id"`
	Seq        uint64   `json:"seq"`
	Kind       uint8    `json:"kind"`
	Dir        uint8    `json:"dir"`
	Ciphertext []byte   `json:"ciphertext"`
	Nonce      []byte   `json:"nonce"`
}

type TunnelAckPayload struct {
	TunnelID [16]byte `json:"tunnel_id"`
	Seq      uint64   `json:"seq"`
}

type TunnelClosePayload struct {
	TunnelID [16]byte `json:"tunnel_id"`
	Reason   string   `json:"reason"`
}

type AppMessagePayload struct {
	MessageID  [16]byte `json:"message_id"`
	FromNodeID []byte   `json:"from_node_id"`
	ToNodeID   []byte   `json:"to_node_id"`
	TunnelID   [16]byte `json:"tunnel_id"`
	Seq        uint64   `json:"seq"`
	Ciphertext []byte   `json:"ciphertext"`
	Nonce      []byte   `json:"nonce"`
	SentAtMs   uint64   `json:"sent_at_ms"`
}

type AppAckPayload struct {
	MessageID     [16]byte `json:"message_id"`
	DeliveredAtMs uint64   `json:"delivered_at_ms"`
}

// FileMetaPayload carries validated metadata initiating an E2E file transfer (E7-4).
type FileMetaPayload struct {
	TransferID  [16]byte `json:"transfer_id"`
	FileName    string   `json:"file_name"`
	FileSize    int64    `json:"file_size"`
	ChunkSize   int      `json:"chunk_size"`
	TotalChunks int      `json:"total_chunks"`
	SHA256      []byte   `json:"sha256"`
	SentAtMs    uint64   `json:"sent_at_ms"`
}

// FileChunkPayload carries one numbered chunk and its per-chunk SHA-256 digest.
type FileChunkPayload struct {
	TransferID  [16]byte `json:"transfer_id"`
	ChunkIndex  int      `json:"chunk_index"`
	Data        []byte   `json:"data"`
	ChunkSHA256 []byte   `json:"chunk_sha256"`
}

// FileAckPayload confirms receipt of metadata (ChunkIndex == -1) or a chunk.
type FileAckPayload struct {
	TransferID [16]byte `json:"transfer_id"`
	ChunkIndex int      `json:"chunk_index"`
	OK         bool     `json:"ok"`
	Complete   bool     `json:"complete,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// FileEnvelope multiplexes file transfer messages inside TunnelKindFile frames.
type FileEnvelope struct {
	Subtype uint8             `json:"subtype"`
	Meta    *FileMetaPayload  `json:"meta,omitempty"`
	Chunk   *FileChunkPayload `json:"chunk,omitempty"`
	Ack     *FileAckPayload   `json:"ack,omitempty"`
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data in payload")
	}
	return nil
}

func EncodePayload(v any) ([]byte, error) { return json.Marshal(v) }

func DecodePing(b []byte) (PingPayload, error) {
	var p PingPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodePong(b []byte) (PongPayload, error) {
	var p PongPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeFindNodeRequest(b []byte) (FindNodeRequestPayload, error) {
	var p FindNodeRequestPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeFindNodeResponse(b []byte) (FindNodeResponsePayload, error) {
	var p FindNodeResponsePayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeError(b []byte) (ErrorPayload, error) {
	var p ErrorPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeStoreRequest(b []byte) (StoreRequestPayload, error) {
	var p StoreRequestPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeStoreResponse(b []byte) (StoreResponsePayload, error) {
	var p StoreResponsePayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeFindValueRequest(b []byte) (FindValueRequestPayload, error) {
	var p FindValueRequestPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeFindValueResponse(b []byte) (FindValueResponsePayload, error) {
	var p FindValueResponsePayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeAKEInit(b []byte) (AKEInitPayload, error) {
	var p AKEInitPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeAKEResp(b []byte) (AKERespPayload, error) {
	var p AKERespPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeAKEFin(b []byte) (AKEFinPayload, error) {
	var p AKEFinPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeTunnelBuild(b []byte) (TunnelBuildPayload, error) {
	var p TunnelBuildPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeTunnelBuildOK(b []byte) (TunnelBuildOKPayload, error) {
	var p TunnelBuildOKPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeTunnelBuildFail(b []byte) (TunnelBuildFailPayload, error) {
	var p TunnelBuildFailPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeTunnelData(b []byte) (TunnelDataPayload, error) {
	var p TunnelDataPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeTunnelAck(b []byte) (TunnelAckPayload, error) {
	var p TunnelAckPayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeTunnelClose(b []byte) (TunnelClosePayload, error) {
	var p TunnelClosePayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeAppMessage(b []byte) (AppMessagePayload, error) {
	var p AppMessagePayload
	err := decodeStrict(b, &p)
	return p, err
}

func DecodeAppAck(b []byte) (AppAckPayload, error) {
	var p AppAckPayload
	err := decodeStrict(b, &p)
	return p, err
}

// DecodeFileEnvelope strictly decodes a FileEnvelope payload.
func DecodeFileEnvelope(b []byte) (FileEnvelope, error) {
	var p FileEnvelope
	err := decodeStrict(b, &p)
	return p, err
}
