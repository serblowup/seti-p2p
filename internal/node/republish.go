package node

import (
	"context"
	"log"
	"time"

	"seti-p2p/internal/store"
)

func (n *Node) republishInterval() time.Duration {
	return time.Duration(n.cfg.TTLSeconds) * time.Second / 2
}

const expireInterval = 30 * time.Second

func (n *Node) runMaintenance(ctx context.Context) {
	n.bgWG.Add(2)
	go n.republishLoop(ctx)
	go n.expireLoop(ctx)
}

func (n *Node) republishLoop(ctx context.Context) {
	defer n.bgWG.Done()
	t := time.NewTicker(n.republishInterval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n.republishOnce(ctx)
		}
	}
}

func (n *Node) trackOwnRecord(rec *store.NodeRecord) {
	if rec == nil || !bytesEqual(rec.NodeID, n.nodeID) {
		return
	}
	key, err := rec.Key()
	if err != nil {
		return
	}
	cp := *rec
	cp.NodeID = append([]byte(nil), rec.NodeID...)
	cp.IdentityPublicKey = append([]byte(nil), rec.IdentityPublicKey...)
	cp.Signature = append([]byte(nil), rec.Signature...)
	cp.Addresses = append([]string(nil), rec.Addresses...)

	n.ownMu.Lock()
	defer n.ownMu.Unlock()
	if n.ownRecords == nil {
		n.ownRecords = make(map[string]*store.NodeRecord)
	}
	n.ownRecords[string(key)] = &cp
}

func (n *Node) ownRecordsSnapshot() []*store.NodeRecord {
	n.ownMu.RLock()
	defer n.ownMu.RUnlock()
	out := make([]*store.NodeRecord, 0, len(n.ownRecords))
	for _, rec := range n.ownRecords {
		cp := *rec
		cp.NodeID = append([]byte(nil), rec.NodeID...)
		cp.IdentityPublicKey = append([]byte(nil), rec.IdentityPublicKey...)
		cp.Signature = append([]byte(nil), rec.Signature...)
		cp.Addresses = append([]string(nil), rec.Addresses...)
		out = append(out, &cp)
	}
	return out
}

func (n *Node) republishOnce(ctx context.Context) {
	own := n.ownRecordsSnapshot()
	if len(own) == 0 {
		own = n.store.OwnRecords(n.nodeID)
	}
	if len(own) == 0 {
		return
	}
	now := time.Now()
	for _, prev := range own {
		fresh := cloneForRepublish(prev, now, n.cfg.TTLSeconds)
		if err := fresh.Sign(n.id.Priv); err != nil {
			log.Printf("republish key=%s: sign: %v", shortID(mustKey(prev)), err)
			continue
		}
		if _, err := n.Put(ctx, fresh); err != nil {
			log.Printf("republish key=%s: %v", shortID(mustKey(prev)), err)
		}
	}
}

func (n *Node) expireLoop(ctx context.Context) {
	defer n.bgWG.Done()
	t := time.NewTicker(expireInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if removed := n.store.DeleteExpired(); removed > 0 {
				log.Printf("store expired removed=%d", removed)
			}
			if cleaned := n.CleanupExpiredFileTransfers(time.Now()); cleaned > 0 {
				log.Printf("file expired incomplete transfers removed=%d", cleaned)
			}
		}
	}
}

func cloneForRepublish(prev *store.NodeRecord, now time.Time, ttlSeconds int) *store.NodeRecord {
	nowUnix := now.Unix()
	nowMs := uint64(now.UnixMilli())

	seq := prev.SequenceNumber + 1
	if nowMs > seq {
		seq = nowMs
	}

	return &store.NodeRecord{
		NodeID:            append([]byte(nil), prev.NodeID...),
		IdentityPublicKey: append([]byte(nil), prev.IdentityPublicKey...),
		Addresses:         append([]string(nil), prev.Addresses...),
		Alias:             prev.Alias,
		IssuedAt:          nowUnix,
		ExpiresAt:         nowUnix + int64(ttlSeconds),
		SequenceNumber:    seq,
	}
}

func mustKey(rec *store.NodeRecord) []byte {
	k, _ := rec.Key()
	return k
}
