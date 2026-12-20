package integration

import (
	"context"
	"testing"
	"time"

	"seti-p2p/internal/node"
)

func TestSecurityNegative_DHTRecordRollback(t *testing.T) {
	_, clients := newSecureCluster(t, 26201, 5)
	c1 := clients[0]
	c2 := clients[1]

	ctx := context.Background()
	rec, err := c1.BuildSelfRecord()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c1.Put(ctx, rec); err != nil {
		t.Fatal(err)
	}
	key, _ := rec.Key()

	if rec.SequenceNumber == 0 {
		t.Skip("sequence number is zero, cannot build older version")
	}
	older, err := c1.BuildSelfRecordWithSeq(rec.SequenceNumber - 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c1.Put(ctx, older); err == nil {
		if got, ok, _ := c2.Get(ctx, key); ok && got.SequenceNumber < rec.SequenceNumber {
			t.Fatalf("rollback was applied: seq=%d < %d", got.SequenceNumber, rec.SequenceNumber)
		}
	}
}

func TestSecurityNegative_ExpiredRecord(t *testing.T) {
	_, clients := newSecureCluster(t, 26301, 5)
	c1 := clients[0]
	c2 := clients[1]

	ctx := context.Background()
	rec, err := c1.BuildSelfRecord()
	if err != nil {
		t.Fatal(err)
	}
	rec.ExpiresAt = time.Now().Unix() - 1
	c1.PutLocalUnchecked(rec)
	key, _ := rec.Key()
	if _, ok, _ := c2.Get(ctx, key); ok {
		t.Fatal("expired record must not be returned")
	}
}

func TestSecurityNegative_RecordTampered(t *testing.T) {
	_, clients := newSecureCluster(t, 26401, 5)
	c1 := clients[0]

	ctx := context.Background()
	rec, err := c1.BuildSelfRecord()
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Signature) == 0 {
		t.Fatal("empty signature")
	}
	rec.Signature[0] ^= 0xff
	if _, err := c1.Put(ctx, rec); err == nil {
		key, _ := rec.Key()
		if _, ok := c1.StoreGet(key); ok {
			t.Fatal("tampered record must not be stored")
		}
	}
}

var _ = node.ReplicationFactor
