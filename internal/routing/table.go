package routing

import (
	"errors"
	"net"
	"sort"
	"strings"
	"sync"
)

// ErrSubnetQuotaExceeded is returned when a bucket already holds MaxPerSubnet contacts from the same subnet (E7-8).
var ErrSubnetQuotaExceeded = errors.New("subnet quota exceeded")

type RoutingTable struct {
	LocalID      []byte
	KBucket      int
	MaxPerSubnet int

	mu      sync.Mutex
	buckets [256]*Bucket
}

// SetMaxPerSubnet configures the per-bucket Sybil subnet quota (0 disables the limit).
func (rt *RoutingTable) SetMaxPerSubnet(limit int) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if limit < 0 {
		limit = 0
	}
	rt.MaxPerSubnet = limit
}

// SubnetOfHost maps an IPv4 address to /24, IPv6 to /48, or hostname to host:<lower>.
func SubnetOfHost(host string) string {
	if host == "" {
		return ""
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return "host:" + strings.ToLower(host)
	}
	if v4 := ip.To4(); v4 != nil {
		base := []byte{v4[0], v4[1], v4[2], 0}
		return net.IP(base).String() + "/24"
	}
	v6 := ip.To16()
	if v6 == nil {
		return "host:" + strings.ToLower(host)
	}
	base := make([]byte, 16)
	copy(base, v6[:6])
	return net.IP(base).String() + "/48"
}

func NewRoutingTable(localID []byte, k int) *RoutingTable {
	rt := &RoutingTable{LocalID: append([]byte(nil), localID...), KBucket: k}
	for i := range rt.buckets {
		rt.buckets[i] = NewBucket(k)
	}
	return rt
}

func (rt *RoutingTable) bucketIndexLocked(nodeID []byte) int {
	idx := LeadingBitIndex(XorDistance(rt.LocalID, nodeID))
	if idx < 0 {
		return -1
	}
	return idx
}

func (rt *RoutingTable) observeLocked(c Contact) (checkLRU bool, lru Contact, addressChanged bool, oldContact Contact, err error) {
	if bytesEqual(rt.LocalID, c.NodeID) {
		return false, Contact{}, false, Contact{}, errors.New("self contact")
	}
	idx := rt.bucketIndexLocked(c.NodeID)
	if idx < 0 {
		return false, Contact{}, false, Contact{}, errors.New("invalid contact")
	}
	b := rt.buckets[idx]
	updated, old, found := b.TouchOrUpdate(c)
	if found {
		return false, Contact{}, updated, old, nil
	}
	if rt.MaxPerSubnet > 0 {
		sub := SubnetOfHost(c.Host)
		if sub != "" && rt.countSubnetInBucketLocked(b, sub, nil) >= rt.MaxPerSubnet {
			return false, Contact{}, false, Contact{}, ErrSubnetQuotaExceeded
		}
	}
	if b.Len() < rt.KBucket {
		return false, Contact{}, false, Contact{}, b.Add(c)
	}
	lru, _ = b.LRU()
	return true, lru, false, Contact{}, nil
}

func (rt *RoutingTable) countSubnetInBucketLocked(b *Bucket, subnet string, excludeID []byte) int {
	cnt := 0
	for _, existing := range b.contacts {
		if len(excludeID) > 0 && bytesEqual(existing.NodeID, excludeID) {
			continue
		}
		if SubnetOfHost(existing.Host) == subnet {
			cnt++
		}
	}
	return cnt
}

func (rt *RoutingTable) Observe(c Contact) (checkLRU bool, lru Contact, addressChanged bool, oldContact Contact, err error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.observeLocked(c)
}

func (rt *RoutingTable) Promote(nodeID []byte) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	idx := rt.bucketIndexLocked(nodeID)
	if idx < 0 {
		return
	}
	rt.buckets[idx].Touch(nodeID)
}

func (rt *RoutingTable) ReplaceIfDead(nodeID []byte, fresh Contact) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	idx := rt.bucketIndexLocked(nodeID)
	if idx < 0 {
		return
	}
	b := rt.buckets[idx]
	if rt.MaxPerSubnet > 0 {
		sub := SubnetOfHost(fresh.Host)
		if sub != "" && rt.countSubnetInBucketLocked(b, sub, nodeID) >= rt.MaxPerSubnet {
			return
		}
	}
	b.ReplaceByID(nodeID, fresh)
}

func (rt *RoutingTable) TouchVerified(nodeID []byte, verifiedMs uint64) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	idx := rt.bucketIndexLocked(nodeID)
	if idx < 0 {
		return
	}
	b := rt.buckets[idx]
	i := b.IndexOf(nodeID)
	if i < 0 {
		return
	}
	b.contacts[i].LastVerifiedMs = verifiedMs
	b.Touch(nodeID)
}

func (rt *RoutingTable) Nearest(target []byte, count int) []Contact {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	var all []Contact
	for _, b := range rt.buckets {
		all = append(all, b.Contacts()...)
	}
	sort.SliceStable(all, func(i, j int) bool {
		di := XorDistance(all[i].NodeID, target)
		dj := XorDistance(all[j].NodeID, target)
		return di.Cmp(dj) < 0
	})
	if len(all) > count {
		all = all[:count]
	}
	return all
}

type BucketSnapshot struct {
	Index    int       `json:"index"`
	Contacts []Contact `json:"contacts"`
}

func (rt *RoutingTable) Snapshot() []BucketSnapshot {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	out := make([]BucketSnapshot, 0)
	for i, b := range rt.buckets {
		if b.Len() == 0 {
			continue
		}
		out = append(out, BucketSnapshot{Index: i, Contacts: b.Contacts()})
	}
	return out
}

func (rt *RoutingTable) TotalContacts() int {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	n := 0
	for _, b := range rt.buckets {
		n += b.Len()
	}
	return n
}
