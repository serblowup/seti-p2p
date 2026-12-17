package unit

import (
	"errors"
	"testing"
	"time"

	"seti-p2p/internal/identity"
	"seti-p2p/internal/store"
)

func makeSignedRecord(t *testing.T, addr string, seq uint64, alias string, ttl int64) (*store.NodeRecord, []byte) {
	t.Helper()
	pub, priv, nid := mustIdentity(t)
	der, err := identity.CanonicalPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	rec := &store.NodeRecord{
		NodeID:            nid,
		IdentityPublicKey: der,
		Addresses:         []string{addr},
		Alias:             alias,
		SequenceNumber:    seq,
		IssuedAt:          now,
		ExpiresAt:         now + ttl,
	}
	if err := rec.Sign(priv); err != nil {
		t.Fatal(err)
	}
	return rec, nid
}

func TestStoreEqualSeqDifferentContentRejected(t *testing.T) {
	st := store.New("")
	pub, priv, nid := mustIdentity(t)
	der, err := identity.CanonicalPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()

	rec1 := &store.NodeRecord{
		NodeID:            nid,
		IdentityPublicKey: der,
		Addresses:         []string{"127.0.0.1:9101"},
		SequenceNumber:    100,
		IssuedAt:          now,
		ExpiresAt:         now + 120,
	}
	if err := rec1.Sign(priv); err != nil {
		t.Fatal(err)
	}
	if err := st.Put(rec1); err != nil {
		t.Fatalf("first Put: %v", err)
	}

	if err := st.Put(rec1); err != nil {
		t.Fatalf("idempotent Put: %v", err)
	}

	rec2 := &store.NodeRecord{
		NodeID:            nid,
		IdentityPublicKey: der,
		Addresses:         []string{"127.0.0.1:9999"},
		SequenceNumber:    100,
		IssuedAt:          now,
		ExpiresAt:         now + 120,
	}
	if err := rec2.Sign(priv); err != nil {
		t.Fatal(err)
	}
	err = st.Put(rec2)
	if !errors.Is(err, store.ErrRecordRollback) {
		t.Fatalf("expected ErrRecordRollback for equal seq with different content, got %v", err)
	}
}

func TestAliasConflictTwoOwners(t *testing.T) {
	st := store.New("")
	recA, nidA := makeSignedRecord(t, "127.0.0.1:9101", 500, "alice", 120)
	recBEqual, _ := makeSignedRecord(t, "127.0.0.1:9102", 500, "alice", 120)
	recBNewer, nidBNewer := makeSignedRecord(t, "127.0.0.1:9103", 501, "alice", 120)

	if err := st.Put(recA); err != nil {
		t.Fatalf("Put recA: %v", err)
	}
	if err := st.Put(recBEqual); !errors.Is(err, store.ErrRecordRollback) {
		t.Fatalf("expected ErrRecordRollback for conflicting owner at equal seq, got %v", err)
	}
	key := store.AliasKey("alice")
	got, ok := st.Get(key)
	if !ok || string(got.NodeID) != string(nidA) {
		t.Fatalf("expected owner A to remain after equal-seq conflict")
	}

	if err := st.Put(recBNewer); err != nil {
		t.Fatalf("Put recBNewer (higher seq): %v", err)
	}
	got, ok = st.Get(key)
	if !ok || string(got.NodeID) != string(nidBNewer) {
		t.Fatalf("expected owner B with higher seq to win")
	}
}

func TestValidateRejectsOversizedRecord(t *testing.T) {
	pub, priv, nid := mustIdentity(t)
	der, err := identity.CanonicalPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	longAddr := string(make([]byte, store.MaxRecordBytes))
	rec := &store.NodeRecord{
		NodeID:            nid,
		IdentityPublicKey: der,
		Addresses:         []string{longAddr},
		SequenceNumber:    1,
		IssuedAt:          now,
		ExpiresAt:         now + 120,
	}
	if err := rec.Sign(priv); err != nil {
		t.Fatal(err)
	}
	if err := rec.Validate(time.Now(), nil); !errors.Is(err, store.ErrRecordTooLarge) {
		t.Fatalf("expected ErrRecordTooLarge, got %v", err)
	}
}
