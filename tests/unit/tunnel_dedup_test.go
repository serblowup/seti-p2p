package unit

import (
	"testing"

	"seti-p2p/internal/tunnel"
)

func TestDedupMarkSeen(t *testing.T) {
	d := tunnel.NewDedupCache(4)
	id := [16]byte{1, 2, 3}
	if d.Seen(id) {
		t.Fatal("fresh cache must not contain id")
	}
	d.Mark(id)
	if !d.Seen(id) {
		t.Fatal("cache must remember marked id")
	}
	d.Mark(id)
	if d.Len() != 1 {
		t.Fatalf("Len=%d, want 1 after duplicate Mark", d.Len())
	}
}

func TestDedupEvictsOldest(t *testing.T) {
	d := tunnel.NewDedupCache(2)
	id1 := [16]byte{1}
	id2 := [16]byte{2}
	id3 := [16]byte{3}
	d.Mark(id1)
	d.Mark(id2)
	d.Mark(id3)
	if d.Seen(id1) {
		t.Fatal("id1 must be evicted")
	}
	if !d.Seen(id2) || !d.Seen(id3) {
		t.Fatal("id2 and id3 must be retained")
	}
}
