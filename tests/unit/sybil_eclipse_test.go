package unit

import (
	"crypto/rand"
	"errors"
	"fmt"
	"testing"

	"seti-p2p/internal/routing"
)

func idInSameBucket(local []byte, bitIdx int) []byte {
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	copy(id, local)
	bytePos := bitIdx / 8
	bitPos := 7 - (bitIdx % 8)
	// Flip target bit so LeadingBitIndex(XOR(local, id)) == bitIdx.
	id[bytePos] ^= 1 << bitPos
	// Randomize lower bits to ensure unique IDs within the same bucket.
	for i := bytePos + 1; i < 32; i++ {
		var b [1]byte
		_, _ = rand.Read(b[:])
		id[i] = b[0]
	}
	return id
}

// TestSybilSubnetQuotaLimitsBucketCapture verifies E7-8:
// without subnet quota, 20 Sybil nodes from one /24 capture 100% of a k=4 bucket;
// with MaxPerSubnet=1, the attacker is capped at 1/4 slots and honest subnets fill the rest.
func TestSybilSubnetQuotaLimitsBucketCapture(t *testing.T) {
	local := make([]byte, 32)
	local[0] = 0x10

	// 1. Defense OFF: attacker from 10.10.1.0/24 fills all 4 slots.
	rtOff := routing.NewRoutingTable(local, 4)
	for i := 1; i <= 20; i++ {
		_, _, _, _, _ = rtOff.Observe(routing.Contact{
			NodeID: idInSameBucket(local, 8),
			Host:   fmt.Sprintf("10.10.1.%d", i),
			Port:   uint16(9000 + i),
		})
	}
	snapsOff := rtOff.Snapshot()
	if len(snapsOff) != 1 || len(snapsOff[0].Contacts) != 4 {
		t.Fatalf("expected attacker to fill 4/4 slots without quota, got %+v", snapsOff)
	}

	// 2. Defense ON (MaxPerSubnet=1): attacker capped at 1 slot; 3 honest subnets take remaining slots.
	rtOn := routing.NewRoutingTable(local, 4)
	rtOn.SetMaxPerSubnet(1)
	quotaErrors := 0
	for i := 1; i <= 20; i++ {
		_, _, _, _, err := rtOn.Observe(routing.Contact{
			NodeID: idInSameBucket(local, 8),
			Host:   fmt.Sprintf("10.10.1.%d", i),
			Port:   uint16(9000 + i),
		})
		if errors.Is(err, routing.ErrSubnetQuotaExceeded) {
			quotaErrors++
		}
	}
	if quotaErrors != 19 {
		t.Fatalf("expected 19 ErrSubnetQuotaExceeded errors, got %d", quotaErrors)
	}

	for i := 1; i <= 3; i++ {
		_, _, _, _, err := rtOn.Observe(routing.Contact{
			NodeID: idInSameBucket(local, 8),
			Host:   fmt.Sprintf("10.20.%d.1", i),
			Port:   uint16(9100 + i),
		})
		if err != nil {
			t.Fatalf("honest subnet %d rejected: %v", i, err)
		}
	}

	attackerSlots := 0
	for _, b := range rtOn.Snapshot() {
		for _, c := range b.Contacts {
			if routing.SubnetOfHost(c.Host) == "10.10.1.0/24" {
				attackerSlots++
			}
		}
	}
	if attackerSlots != 1 {
		t.Fatalf("expected attacker to hold at most 1 slot with MaxPerSubnet=1, got %d", attackerSlots)
	}
	if rtOn.TotalContacts() != 4 {
		t.Fatalf("expected total 4 contacts (1 attacker + 3 honest), got %d", rtOn.TotalContacts())
	}
}
