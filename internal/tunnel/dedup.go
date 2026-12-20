package tunnel

import "sync"

type DedupCache struct {
	mu    sync.Mutex
	limit int
	seen  map[[16]byte]struct{}
	order [][16]byte
}

func NewDedupCache(limit int) *DedupCache {
	if limit <= 0 {
		limit = 1024
	}
	return &DedupCache{limit: limit, seen: make(map[[16]byte]struct{})}
}

func (d *DedupCache) Seen(id [16]byte) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.seen[id]
	return ok
}

func (d *DedupCache) Mark(id [16]byte) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.seen[id]; ok {
		return
	}
	d.seen[id] = struct{}{}
	d.order = append(d.order, id)
	if len(d.order) > d.limit {
		old := d.order[0]
		d.order = d.order[1:]
		delete(d.seen, old)
	}
}

func (d *DedupCache) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.seen)
}
