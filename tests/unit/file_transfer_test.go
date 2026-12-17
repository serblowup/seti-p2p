package unit

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/node"
	"seti-p2p/internal/protocol"
)

// TestSanitizeFileName verifies E7-4 safe file name validation.
func TestSanitizeFileName(t *testing.T) {
	good := []string{"report.pdf", "data_1.bin", "archive.tar.gz"}
	for _, g := range good {
		got, err := node.SanitizeFileName(g)
		if err != nil || got != g {
			t.Fatalf("SanitizeFileName(%q) = (%q, %v), want (%q, nil)", g, got, err, g)
		}
	}
	bad := []string{"", ".", "..", "../etc/passwd", `a\b.txt`, "dir/file.txt", "bad\x00name"}
	for _, b := range bad {
		if _, err := node.SanitizeFileName(b); err == nil {
			t.Fatalf("expected error for unsafe file name %q", b)
		}
	}
}

// TestFileTransferNegativeAndDedup verifies chunk corruption, deduplication,
// max size limit, and incomplete .part timeout cleanup.
func TestFileTransferNegativeAndDedup(t *testing.T) {
	cfg := config.Default()
	cfg.StateDir = t.TempDir()
	cfg.FileDir = filepath.Join(cfg.StateDir, "recv")
	cfg.FileMaxBytes = 4096
	cfg.FileChunkBytes = 1024
	cfg.FileTimeoutMs = 100

	nd, err := node.New(cfg)
	if err != nil {
		t.Fatalf("node.New: %v", err)
	}

	// 1. Oversized file must be rejected at metadata stage.
	var tidBig [16]byte
	tidBig[0] = 0x01
	sumZero := sha256.Sum256(nil)
	ackBig := nd.ProcessIncomingFileEnvelope(protocol.FileEnvelope{
		Subtype: protocol.TypeAppFileMeta,
		Meta: &protocol.FileMetaPayload{
			TransferID:  tidBig,
			FileName:    "huge.bin",
			FileSize:    cfg.FileMaxBytes + 1,
			ChunkSize:   1024,
			TotalChunks: 5,
			SHA256:      sumZero[:],
		},
	})
	if ackBig.OK {
		t.Fatal("expected oversized file meta to be rejected")
	}

	// 2. Corrupted chunk must be rejected and remove the .part file.
	payload := bytes.Repeat([]byte("A"), 2048)
	sumAll := sha256.Sum256(payload)
	var tidBad [16]byte
	tidBad[0] = 0x02
	ackMeta := nd.ProcessIncomingFileEnvelope(protocol.FileEnvelope{
		Subtype: protocol.TypeAppFileMeta,
		Meta: &protocol.FileMetaPayload{
			TransferID:  tidBad,
			FileName:    "corrupt.bin",
			FileSize:    int64(len(payload)),
			ChunkSize:   1024,
			TotalChunks: 2,
			SHA256:      sumAll[:],
		},
	})
	if !ackMeta.OK {
		t.Fatalf("valid meta rejected: %s", ackMeta.Error)
	}
	chunk0 := append([]byte(nil), payload[:1024]...)
	cSum := sha256.Sum256(chunk0)
	chunk0[0] ^= 0xFF // corrupt one byte after computing chunk hash
	ackCorrupt := nd.ProcessIncomingFileEnvelope(protocol.FileEnvelope{
		Subtype: protocol.TypeAppFileChunk,
		Chunk: &protocol.FileChunkPayload{
			TransferID:  tidBad,
			ChunkIndex:  0,
			Data:        chunk0,
			ChunkSHA256: cSum[:],
		},
	})
	if ackCorrupt.OK {
		t.Fatal("expected corrupted chunk to be rejected")
	}
	if _, err := os.Stat(filepath.Join(cfg.FileDir, "corrupt.bin")); err == nil {
		t.Fatal("corrupted file must not exist in FileDir")
	}

	// 3. Duplicate chunk must be deduplicated and file assembled cleanly.
	var tidDup [16]byte
	tidDup[0] = 0x03
	ackMeta = nd.ProcessIncomingFileEnvelope(protocol.FileEnvelope{
		Subtype: protocol.TypeAppFileMeta,
		Meta: &protocol.FileMetaPayload{
			TransferID:  tidDup,
			FileName:    "dedup.bin",
			FileSize:    int64(len(payload)),
			ChunkSize:   1024,
			TotalChunks: 2,
			SHA256:      sumAll[:],
		},
	})
	if !ackMeta.OK {
		t.Fatalf("meta rejected: %s", ackMeta.Error)
	}
	c0Sum := sha256.Sum256(payload[:1024])
	c1Sum := sha256.Sum256(payload[1024:])
	for attempt := 0; attempt < 2; attempt++ {
		a0 := nd.ProcessIncomingFileEnvelope(protocol.FileEnvelope{
			Subtype: protocol.TypeAppFileChunk,
			Chunk: &protocol.FileChunkPayload{
				TransferID:  tidDup,
				ChunkIndex:  0,
				Data:        payload[:1024],
				ChunkSHA256: c0Sum[:],
			},
		})
		if !a0.OK {
			t.Fatalf("chunk 0 attempt %d failed: %s", attempt, a0.Error)
		}
	}
	a1 := nd.ProcessIncomingFileEnvelope(protocol.FileEnvelope{
		Subtype: protocol.TypeAppFileChunk,
		Chunk: &protocol.FileChunkPayload{
			TransferID:  tidDup,
			ChunkIndex:  1,
			Data:        payload[1024:],
			ChunkSHA256: c1Sum[:],
		},
	})
	if !a1.OK || !a1.Complete {
		t.Fatalf("chunk 1 failed or not complete: %+v", a1)
	}
	saved, err := os.ReadFile(filepath.Join(cfg.FileDir, "dedup.bin"))
	if err != nil || !bytes.Equal(saved, payload) {
		t.Fatalf("assembled file mismatch: err=%v len=%d", err, len(saved))
	}

	// 4. Incomplete transfer must be cleaned up after FileTimeoutMs.
	var tidTO [16]byte
	tidTO[0] = 0x04
	ackMeta = nd.ProcessIncomingFileEnvelope(protocol.FileEnvelope{
		Subtype: protocol.TypeAppFileMeta,
		Meta: &protocol.FileMetaPayload{
			TransferID:  tidTO,
			FileName:    "stale.bin",
			FileSize:    int64(len(payload)),
			ChunkSize:   1024,
			TotalChunks: 2,
			SHA256:      sumAll[:],
		},
	})
	if !ackMeta.OK {
		t.Fatalf("stale meta rejected: %s", ackMeta.Error)
	}
	removed := nd.CleanupExpiredFileTransfers(time.Now().Add(time.Second))
	if removed != 1 {
		t.Fatalf("CleanupExpiredFileTransfers=%d, want 1", removed)
	}
	matches, _ := filepath.Glob(filepath.Join(cfg.FileDir, "*.part"))
	if len(matches) != 0 {
		t.Fatalf("expected 0 .part files after timeout cleanup, found %v", matches)
	}
}
