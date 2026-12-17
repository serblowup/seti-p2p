package node

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/security"
	"seti-p2p/internal/tunnel"
)

var (
	ErrFileTransferDisabled = errors.New("file: transfer disabled by config")
	ErrFileBadName          = errors.New("file: unsafe file name")
	ErrFileTooLarge         = errors.New("file: size exceeds limit")
	ErrFileBadChunk         = errors.New("file: invalid or corrupted chunk")
	ErrFileHashMismatch     = errors.New("file: sha256 mismatch")
)

// FileTransferResult summarizes a completed or failed E2E file transfer.
type FileTransferResult struct {
	TransferID    [16]byte `json:"transfer_id"`
	TunnelID      [16]byte `json:"tunnel_id"`
	FileName      string   `json:"file_name"`
	FileSize      int64    `json:"file_size"`
	Chunks        int      `json:"chunks"`
	WireBytes     int64    `json:"wire_bytes"`
	DurationMs    int64    `json:"duration_ms"`
	GoodputKBps   float64  `json:"goodput_kbps"`
	OverheadRatio float64  `json:"overhead_ratio"`
	SHA256Hex     string   `json:"sha256"`
	SHA256OK      bool     `json:"sha256_ok"`
	Status        string   `json:"status"`
	Error         string   `json:"error,omitempty"`
}

type incomingFileTransfer struct {
	id          [16]byte
	fileName    string
	partPath    string
	finalPath   string
	fileSize    int64
	chunkSize   int
	totalChunks int
	wantSHA256  []byte
	received    []bool
	recvCount   int
	file        *os.File
	updatedAt   time.Time
}

type FileState struct {
	mu       sync.Mutex
	incoming map[[16]byte]*incomingFileTransfer
	pending  map[[16]byte]chan protocol.FileAckPayload
}

func (n *Node) initFile() {
	n.fileState = &FileState{
		incoming: make(map[[16]byte]*incomingFileTransfer),
		pending:  make(map[[16]byte]chan protocol.FileAckPayload),
	}
}

// FileReceiveDir returns the isolated directory where received files are stored.
func (n *Node) FileReceiveDir() string {
	if n.cfg.FileDir != "" {
		return n.cfg.FileDir
	}
	if n.cfg.StateDir != "" {
		return filepath.Join(n.cfg.StateDir, "files")
	}
	return "files"
}

// SanitizeFileName rejects path traversal, separators, empty names, and control chars.
func SanitizeFileName(raw string) (string, error) {
	if raw == "" || len(raw) > 128 {
		return "", fmt.Errorf("%w: empty or too long", ErrFileBadName)
	}
	if strings.ContainsAny(raw, `/\`) || strings.Contains(raw, "..") {
		return "", fmt.Errorf("%w: path separator or traversal in %q", ErrFileBadName, raw)
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: control char in %q", ErrFileBadName, raw)
		}
	}
	base := filepath.Base(raw)
	if base != raw || base == "." || base == ".." {
		return "", fmt.Errorf("%w: invalid base name %q", ErrFileBadName, raw)
	}
	return base, nil
}

// SendFile reads a local file and sends it over an E2E tunnel to the destination.
func (n *Node) SendFile(ctx context.Context, to routing.Contact, path string, requireE2E bool) (FileTransferResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return FileTransferResult{Status: "failed", Error: err.Error()}, err
	}
	return n.SendFileBytes(ctx, to, filepath.Base(path), data, requireE2E)
}

// SendFileBytes builds a tunnel and transfers in-memory file bytes over E2E encryption.
func (n *Node) SendFileBytes(ctx context.Context, to routing.Contact, fileName string, data []byte, requireE2E bool) (FileTransferResult, error) {
	if !n.cfg.FileTransferEnabled {
		return FileTransferResult{Status: "failed", Error: ErrFileTransferDisabled.Error()}, ErrFileTransferDisabled
	}
	t, _, err := n.BuildTunnel(ctx, to, n.cfg.TunnelRelayRatingEnabled, requireE2E)
	if err != nil {
		return FileTransferResult{FileName: fileName, Status: "failed", Error: err.Error()}, err
	}
	return n.SendFileVia(ctx, t.ID, fileName, data)
}

// SendFileVia transfers file bytes over an existing tunnel using chunked E2E frames.
func (n *Node) SendFileVia(ctx context.Context, tunnelID [16]byte, fileName string, data []byte) (FileTransferResult, error) {
	start := time.Now()
	res := FileTransferResult{
		TunnelID: tunnelID,
		FileName: fileName,
		FileSize: int64(len(data)),
		Status:   "failed",
	}
	if !n.cfg.FileTransferEnabled {
		res.Error = ErrFileTransferDisabled.Error()
		return res, ErrFileTransferDisabled
	}
	safeName, err := SanitizeFileName(fileName)
	if err != nil {
		res.Error = err.Error()
		return res, err
	}
	res.FileName = safeName
	if int64(len(data)) > n.cfg.FileMaxBytes {
		res.Error = ErrFileTooLarge.Error()
		return res, fmt.Errorf("%w: %d > %d", ErrFileTooLarge, len(data), n.cfg.FileMaxBytes)
	}
	t, ok := n.tunnelMgr.Get(tunnelID)
	if !ok {
		res.Error = "tunnel not found"
		return res, errors.New("send_file: tunnel not found")
	}

	var tid [16]byte
	if _, err := rand.Read(tid[:]); err != nil {
		res.Error = err.Error()
		return res, err
	}
	res.TransferID = tid

	sum := sha256.Sum256(data)
	res.SHA256Hex = hex.EncodeToString(sum[:])

	chunkSize := n.cfg.FileChunkBytes
	totalChunks := (len(data) + chunkSize - 1) / chunkSize
	if totalChunks == 0 {
		totalChunks = 1
	}
	res.Chunks = totalChunks

	ackCh := make(chan protocol.FileAckPayload, 8)
	n.fileState.mu.Lock()
	n.fileState.pending[tid] = ackCh
	n.fileState.mu.Unlock()
	defer func() {
		n.fileState.mu.Lock()
		delete(n.fileState.pending, tid)
		n.fileState.mu.Unlock()
	}()

	metaEnv := protocol.FileEnvelope{
		Subtype: protocol.TypeAppFileMeta,
		Meta: &protocol.FileMetaPayload{
			TransferID:  tid,
			FileName:    safeName,
			FileSize:    int64(len(data)),
			ChunkSize:   chunkSize,
			TotalChunks: totalChunks,
			SHA256:      sum[:],
			SentAtMs:    uint64(start.UnixMilli()),
		},
	}
	wireBytes, ack, err := n.sendFileEnvelopeAndWaitAck(ctx, t, metaEnv, ackCh, -1)
	res.WireBytes += int64(wireBytes)
	if err != nil {
		res.Error = err.Error()
		return res, err
	}
	if !ack.OK {
		res.Error = ack.Error
		return res, fmt.Errorf("file meta rejected: %s", ack.Error)
	}

	for idx := 0; idx < totalChunks; idx++ {
		off := idx * chunkSize
		end := off + chunkSize
		if end > len(data) {
			end = len(data)
		}
		var chunkData []byte
		if off < len(data) {
			chunkData = data[off:end]
		}
		cSum := sha256.Sum256(chunkData)
		chunkEnv := protocol.FileEnvelope{
			Subtype: protocol.TypeAppFileChunk,
			Chunk: &protocol.FileChunkPayload{
				TransferID:  tid,
				ChunkIndex:  idx,
				Data:        chunkData,
				ChunkSHA256: cSum[:],
			},
		}
		wb, cAck, err := n.sendFileEnvelopeAndWaitAck(ctx, t, chunkEnv, ackCh, idx)
		res.WireBytes += int64(wb)
		if err != nil {
			res.Error = err.Error()
			return res, err
		}
		if !cAck.OK {
			res.Error = cAck.Error
			return res, fmt.Errorf("file chunk %d rejected: %s", idx, cAck.Error)
		}
		if idx == totalChunks-1 && cAck.Complete {
			res.SHA256OK = true
		}
	}

	res.DurationMs = time.Since(start).Milliseconds()
	if res.DurationMs <= 0 {
		res.DurationMs = 1
	}
	res.GoodputKBps = (float64(res.FileSize) / 1024.0) / (float64(res.DurationMs) / 1000.0)
	if res.FileSize > 0 {
		res.OverheadRatio = float64(res.WireBytes-res.FileSize) / float64(res.FileSize)
	}
	res.Status = "delivered"
	return res, nil
}

func (n *Node) sendFileEnvelopeAndWaitAck(
	ctx context.Context,
	t *tunnel.Tunnel,
	env protocol.FileEnvelope,
	ackCh <-chan protocol.FileAckPayload,
	wantIdx int,
) (int, protocol.FileAckPayload, error) {
	raw, err := protocol.EncodePayload(env)
	if err != nil {
		return 0, protocol.FileAckPayload{}, err
	}
	wire := raw
	if sess := t.E2ESession(); sess != nil {
		ct, err := sess.Seal(security.DirectionI2R, raw, nil)
		if err != nil {
			return 0, protocol.FileAckPayload{}, fmt.Errorf("file seal: %w", err)
		}
		wire = ct
	}
	if err := n.tunnelMgr.SendTunnelData(ctx, t.ID, tunnel.TunnelKindFile, protocol.TunnelDirForward, wire); err != nil {
		return len(wire), protocol.FileAckPayload{}, err
	}
	timeout := time.Duration(n.cfg.TunnelAckTimeoutMs) * time.Millisecond
	if timeout < 2*time.Second {
		timeout = 2 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ack := <-ackCh:
			if ack.ChunkIndex == wantIdx || !ack.OK {
				return len(wire), ack, nil
			}
		case <-ctx.Done():
			return len(wire), protocol.FileAckPayload{}, ctx.Err()
		case <-timer.C:
			return len(wire), protocol.FileAckPayload{}, fmt.Errorf("file ack timeout (chunk=%d)", wantIdx)
		}
	}
}

func (n *Node) deliverFilePayload(tunnelID [16]byte, dir uint8, payload []byte) error {
	t, ok := n.tunnelMgr.Get(tunnelID)
	if !ok {
		return fmt.Errorf("deliver file: tunnel not found")
	}
	if dir == protocol.TunnelDirBackward {
		body := payload
		if sess := t.E2ESession(); sess != nil {
			pt, err := sess.Open(security.DirectionR2I, payload, nil)
			if err != nil {
				return fmt.Errorf("deliver file ack: open: %w", err)
			}
			body = pt
		}
		env, err := protocol.DecodeFileEnvelope(body)
		if err != nil || env.Ack == nil {
			return fmt.Errorf("deliver file ack: decode: %v", err)
		}
		n.fileState.mu.Lock()
		ch := n.fileState.pending[env.Ack.TransferID]
		n.fileState.mu.Unlock()
		if ch != nil {
			select {
			case ch <- *env.Ack:
			default:
			}
		}
		return nil
	}

	body := payload
	if sess := t.E2ESession(); sess != nil {
		pt, err := sess.Open(security.DirectionI2R, payload, nil)
		if err != nil {
			return fmt.Errorf("deliver file: open: %w", err)
		}
		body = pt
	}
	env, err := protocol.DecodeFileEnvelope(body)
	if err != nil {
		return fmt.Errorf("deliver file: decode: %w", err)
	}

	switch env.Subtype {
	case protocol.TypeAppFileMeta:
		if env.Meta == nil {
			return fmt.Errorf("deliver file: missing meta")
		}
		ack := n.handleFileMeta(*env.Meta)
		return n.sendFileAck(t, ack)
	case protocol.TypeAppFileChunk:
		if env.Chunk == nil {
			return fmt.Errorf("deliver file: missing chunk")
		}
		ack := n.handleFileChunk(*env.Chunk)
		return n.sendFileAck(t, ack)
	default:
		return fmt.Errorf("deliver file: unsupported subtype %#x", env.Subtype)
	}
}

func (n *Node) sendFileAck(t *tunnel.Tunnel, ack protocol.FileAckPayload) error {
	env := protocol.FileEnvelope{
		Subtype: protocol.TypeAppFileAck,
		Ack:     &ack,
	}
	raw, err := protocol.EncodePayload(env)
	if err != nil {
		return err
	}
	wire := raw
	if sess := t.E2ESession(); sess != nil {
		ct, err := sess.Seal(security.DirectionR2I, raw, nil)
		if err != nil {
			return err
		}
		wire = ct
	}
	ctx, cancel := context.WithTimeout(n.baseContext(), time.Duration(n.cfg.TunnelAckTimeoutMs)*time.Millisecond)
	defer cancel()
	return n.tunnelMgr.SendTunnelData(ctx, t.ID, tunnel.TunnelKindFile, protocol.TunnelDirBackward, wire)
}

func (n *Node) handleFileMeta(m protocol.FileMetaPayload) protocol.FileAckPayload {
	ack := protocol.FileAckPayload{TransferID: m.TransferID, ChunkIndex: -1}
	if !n.cfg.FileTransferEnabled {
		ack.Error = ErrFileTransferDisabled.Error()
		return ack
	}
	safeName, err := SanitizeFileName(m.FileName)
	if err != nil {
		ack.Error = err.Error()
		return ack
	}
	if m.FileSize < 0 || m.FileSize > n.cfg.FileMaxBytes {
		ack.Error = ErrFileTooLarge.Error()
		return ack
	}
	if m.ChunkSize < 1024 || m.ChunkSize > 49152 || m.TotalChunks < 1 {
		ack.Error = ErrFileBadChunk.Error()
		return ack
	}
	if len(m.SHA256) != 32 {
		ack.Error = ErrFileHashMismatch.Error()
		return ack
	}

	dir := n.FileReceiveDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		ack.Error = err.Error()
		return ack
	}
	partPath := filepath.Join(dir, fmt.Sprintf("%x.part", m.TransferID[:8]))
	finalPath := filepath.Join(dir, safeName)

	// Verify that resolved finalPath stays strictly inside FileReceiveDir.
	absDir, err1 := filepath.Abs(dir)
	absFinal, err2 := filepath.Abs(finalPath)
	if err1 != nil || err2 != nil || !strings.HasPrefix(absFinal, absDir+string(os.PathSeparator)) {
		ack.Error = ErrFileBadName.Error()
		return ack
	}

	f, err := os.Create(partPath)
	if err != nil {
		ack.Error = err.Error()
		return ack
	}

	n.fileState.mu.Lock()
	if old, exists := n.fileState.incoming[m.TransferID]; exists {
		_ = old.file.Close()
		_ = os.Remove(old.partPath)
	}
	n.fileState.incoming[m.TransferID] = &incomingFileTransfer{
		id:          m.TransferID,
		fileName:    safeName,
		partPath:    partPath,
		finalPath:   finalPath,
		fileSize:    m.FileSize,
		chunkSize:   m.ChunkSize,
		totalChunks: m.TotalChunks,
		wantSHA256:  append([]byte(nil), m.SHA256...),
		received:    make([]bool, m.TotalChunks),
		file:        f,
		updatedAt:   time.Now(),
	}
	n.fileState.mu.Unlock()

	ack.OK = true
	return ack
}

func (n *Node) handleFileChunk(c protocol.FileChunkPayload) protocol.FileAckPayload {
	ack := protocol.FileAckPayload{TransferID: c.TransferID, ChunkIndex: c.ChunkIndex}

	n.fileState.mu.Lock()
	tr, ok := n.fileState.incoming[c.TransferID]
	if !ok {
		n.fileState.mu.Unlock()
		ack.Error = "unknown transfer_id"
		return ack
	}
	if c.ChunkIndex < 0 || c.ChunkIndex >= tr.totalChunks || len(c.Data) > tr.chunkSize {
		n.abortTransferLocked(tr)
		n.fileState.mu.Unlock()
		ack.Error = ErrFileBadChunk.Error()
		return ack
	}

	// Verify per-chunk SHA-256 before writing to disk.
	cSum := sha256.Sum256(c.Data)
	if !bytes.Equal(cSum[:], c.ChunkSHA256) {
		n.abortTransferLocked(tr)
		n.fileState.mu.Unlock()
		ack.Error = ErrFileHashMismatch.Error()
		return ack
	}

	// Deduplicate repeated chunks idempotently.
	if tr.received[c.ChunkIndex] {
		tr.updatedAt = time.Now()
		n.fileState.mu.Unlock()
		ack.OK = true
		return ack
	}

	offset := int64(c.ChunkIndex) * int64(tr.chunkSize)
	if _, err := tr.file.WriteAt(c.Data, offset); err != nil {
		n.abortTransferLocked(tr)
		n.fileState.mu.Unlock()
		ack.Error = err.Error()
		return ack
	}
	tr.received[c.ChunkIndex] = true
	tr.recvCount++
	tr.updatedAt = time.Now()

	if tr.recvCount < tr.totalChunks {
		n.fileState.mu.Unlock()
		ack.OK = true
		return ack
	}

	// All chunks arrived: verify full-file SHA-256 and finalize atomically.
	if _, err := tr.file.Seek(0, io.SeekStart); err != nil {
		n.abortTransferLocked(tr)
		n.fileState.mu.Unlock()
		ack.Error = err.Error()
		return ack
	}
	h := sha256.New()
	if _, err := io.Copy(h, tr.file); err != nil {
		n.abortTransferLocked(tr)
		n.fileState.mu.Unlock()
		ack.Error = err.Error()
		return ack
	}
	gotSum := h.Sum(nil)
	if !bytes.Equal(gotSum, tr.wantSHA256) {
		n.abortTransferLocked(tr)
		n.fileState.mu.Unlock()
		ack.Error = ErrFileHashMismatch.Error()
		return ack
	}

	_ = tr.file.Close()
	if err := os.Rename(tr.partPath, tr.finalPath); err != nil {
		_ = os.Remove(tr.partPath)
		delete(n.fileState.incoming, tr.id)
		n.fileState.mu.Unlock()
		ack.Error = err.Error()
		return ack
	}
	delete(n.fileState.incoming, tr.id)
	n.fileState.mu.Unlock()

	log.Printf("file %x: received %q (%d bytes, %d chunks, sha256=ok)",
		tr.id[:4], tr.fileName, tr.fileSize, tr.totalChunks)
	ack.OK = true
	ack.Complete = true
	return ack
}

func (n *Node) abortTransferLocked(tr *incomingFileTransfer) {
	if tr.file != nil {
		_ = tr.file.Close()
	}
	_ = os.Remove(tr.partPath)
	delete(n.fileState.incoming, tr.id)
}

// CleanupExpiredFileTransfers closes and deletes incomplete .part files past FileTimeoutMs.
func (n *Node) CleanupExpiredFileTransfers(now time.Time) int {
	if n.fileState == nil {
		return 0
	}
	ttl := time.Duration(n.cfg.FileTimeoutMs) * time.Millisecond
	n.fileState.mu.Lock()
	defer n.fileState.mu.Unlock()
	removed := 0
	for _, tr := range n.fileState.incoming {
		if now.Sub(tr.updatedAt) >= ttl {
			n.abortTransferLocked(tr)
			removed++
		}
	}
	return removed
}

// ProcessIncomingFileEnvelope exposes file handler for deterministic unit/negative tests.
func (n *Node) ProcessIncomingFileEnvelope(env protocol.FileEnvelope) protocol.FileAckPayload {
	switch env.Subtype {
	case protocol.TypeAppFileMeta:
		if env.Meta == nil {
			return protocol.FileAckPayload{ChunkIndex: -1, Error: "missing meta"}
		}
		return n.handleFileMeta(*env.Meta)
	case protocol.TypeAppFileChunk:
		if env.Chunk == nil {
			return protocol.FileAckPayload{Error: "missing chunk"}
		}
		return n.handleFileChunk(*env.Chunk)
	default:
		return protocol.FileAckPayload{Error: "unsupported subtype"}
	}
}
