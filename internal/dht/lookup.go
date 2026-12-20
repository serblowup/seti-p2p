package dht

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"seti-p2p/internal/config"
	"seti-p2p/internal/protocol"
	"seti-p2p/internal/routing"
	"seti-p2p/internal/transport"
)

type LookupResult struct {
	Target     []byte            `json:"target"`
	Success    bool              `json:"success"`
	Closest    []routing.Contact `json:"closest"`
	RPCs       int               `json:"rpcs"`
	Iterations int               `json:"iterations"`
	Timeouts   int               `json:"timeouts"`
	Responded  int               `json:"responded"`
	DurationMs int64             `json:"duration_ms"`
	Trace      []IterationTrace  `json:"trace"`

	Discovered []routing.Contact `json:"-"`
}

type IterationTrace struct {
	Iteration  int      `json:"iteration"`
	Queried    [][]byte `json:"queried"`
	Discovered [][]byte `json:"discovered"`
	Responded  [][]byte `json:"responded"`
}

type Lookup struct {
	Cfg      config.Config
	RPC      transport.RPCClient
	SelfWire protocol.ContactWire
	LocalID  []byte

	InitialCandidates []routing.Contact
}

func (l *Lookup) Run(ctx context.Context, target []byte) LookupResult {
	paths := l.Cfg.LookupDisjointPaths
	if paths <= 1 || len(l.InitialCandidates) < 2 {
		return l.runSinglePath(ctx, target, l.InitialCandidates)
	}
	if paths > len(l.InitialCandidates) {
		paths = len(l.InitialCandidates)
	}

	// Partition initial candidates into disjoint subsets to resist Eclipse isolation (E7-8).
	start := time.Now()
	subsets := make([][]routing.Contact, paths)
	for i, c := range l.InitialCandidates {
		subsets[i%paths] = append(subsets[i%paths], c)
	}

	subResults := make([]LookupResult, paths)
	var wg sync.WaitGroup
	for p := 0; p < paths; p++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			subResults[idx] = l.runSinglePath(ctx, target, subsets[idx])
		}(p)
	}
	wg.Wait()

	merged := LookupResult{Target: target}
	seenClosest := make(map[string]routing.Contact)
	seenDisc := make(map[string]struct{})
	for _, sr := range subResults {
		if sr.Success {
			merged.Success = true
		}
		merged.RPCs += sr.RPCs
		merged.Timeouts += sr.Timeouts
		merged.Responded += sr.Responded
		if sr.Iterations > merged.Iterations {
			merged.Iterations = sr.Iterations
		}
		merged.Trace = append(merged.Trace, sr.Trace...)
		for _, c := range sr.Closest {
			seenClosest[key(c.NodeID)] = c
		}
		for _, c := range sr.Discovered {
			k := key(c.NodeID)
			if _, ok := seenDisc[k]; !ok {
				seenDisc[k] = struct{}{}
				merged.Discovered = append(merged.Discovered, c)
			}
		}
	}
	closest := make([]routing.Contact, 0, len(seenClosest))
	for _, c := range seenClosest {
		closest = append(closest, c)
	}
	sort.SliceStable(closest, func(i, j int) bool {
		return routing.XorDistance(closest[i].NodeID, target).Cmp(
			routing.XorDistance(closest[j].NodeID, target)) < 0
	})
	if len(closest) > l.Cfg.KBucketSize {
		closest = closest[:l.Cfg.KBucketSize]
	}
	merged.Closest = closest
	merged.DurationMs = time.Since(start).Milliseconds()
	return merged
}

func (l *Lookup) runSinglePath(ctx context.Context, target []byte, initial []routing.Contact) LookupResult {
	start := time.Now()
	res := LookupResult{Target: target}

	if len(initial) == 0 {
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}

	queried := map[string]bool{}
	failed := map[string]bool{}
	all := newCandidateSet(initial)

	var iteration int
	for {
		toQuery := all.unqueried(target, queried, failed, l.Cfg.Alpha)
		if len(toQuery) == 0 {
			break
		}
		iteration++
		trace := IterationTrace{Iteration: iteration}

		type result struct {
			peer routing.Contact
			resp []routing.Contact
			err  error
		}
		results := make(chan result, len(toQuery))
		var wg sync.WaitGroup
		for _, peer := range toQuery {
			queried[key(peer.NodeID)] = true
			trace.Queried = append(trace.Queried, peer.NodeID)
			wg.Add(1)
			go func(peer routing.Contact) {
				defer wg.Done()
				contacts, err := l.findNodeOnce(ctx, peer, target)
				results <- result{peer: peer, resp: contacts, err: err}
			}(peer)
		}
		wg.Wait()
		close(results)

		for r := range results {
			res.RPCs++
			if r.err != nil {
				res.Timeouts++
				failed[key(r.peer.NodeID)] = true
				continue
			}
			all.markResponded(r.peer)
			trace.Responded = append(trace.Responded, r.peer.NodeID)
			res.Responded++
			for _, c := range r.resp {
				if bytesEqual(c.NodeID, l.LocalID) {
					continue
				}
				if all.add(c) {
					trace.Discovered = append(trace.Discovered, c.NodeID)
					res.Discovered = append(res.Discovered, c)
				}
			}
		}
		res.Trace = append(res.Trace, trace)

		respondedClosest := all.respondedClosest(target, l.Cfg.KBucketSize)
		if !all.hasUnqueriedCloserThan(target, queried, failed, respondedClosest, l.Cfg.KBucketSize) {
			break
		}
	}

	res.Iterations = iteration
	res.Closest = all.respondedClosest(target, l.Cfg.KBucketSize)
	for _, c := range res.Closest {
		if bytesEqual(c.NodeID, target) {
			res.Success = true
		}
	}
	res.DurationMs = time.Since(start).Milliseconds()
	return res
}

func (l *Lookup) findNodeOnce(ctx context.Context, peer routing.Contact, target []byte) ([]routing.Contact, error) {
	payload, _ := protocol.EncodePayload(protocol.FindNodeRequestPayload{
		Sender:       l.SelfWire,
		TargetNodeID: target,
	})
	req := &protocol.Frame{
		Version:   l.Cfg.ProtocolVersion,
		Type:      protocol.TypeFindNodeRequest,
		RequestID: protocol.NewRequestID(),
		Payload:   payload,
	}
	cctx, cancel := context.WithTimeout(ctx, time.Duration(l.Cfg.ReadTimeoutMs)*time.Millisecond)
	defer cancel()
	resp, err := l.RPC.Call(cctx, peer, req, protocol.TypeFindNodeResponse)
	if err != nil {
		return nil, err
	}
	p, err := protocol.DecodeFindNodeResponse(resp.Payload)
	if err != nil {
		return nil, err
	}
	if !bytesEqual(p.TargetNodeID, target) {
		return nil, errors.New("target mismatch in FIND_NODE_RESPONSE")
	}
	out := make([]routing.Contact, 0, len(p.Contacts)+1)
	if responder, err := routing.FromWire(p.Responder); err == nil {
		out = append(out, responder)
	}
	for _, cw := range p.Contacts {
		c, err := routing.FromWire(cw)
		if err != nil {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

type candidateSet struct {
	byID      map[string]routing.Contact
	responded map[string]routing.Contact
}

func newCandidateSet(cs []routing.Contact) *candidateSet {
	s := &candidateSet{
		byID:      map[string]routing.Contact{},
		responded: map[string]routing.Contact{},
	}
	for _, c := range cs {
		s.add(c)
	}
	return s
}

func (s *candidateSet) add(c routing.Contact) bool {
	k := key(c.NodeID)
	if _, ok := s.byID[k]; ok {
		return false
	}
	s.byID[k] = c
	return true
}

func (s *candidateSet) markResponded(c routing.Contact) {
	s.responded[key(c.NodeID)] = c
}

func (s *candidateSet) closest(target []byte, n int) []routing.Contact {
	out := make([]routing.Contact, 0, len(s.byID))
	for _, c := range s.byID {
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return routing.XorDistance(out[i].NodeID, target).Cmp(
			routing.XorDistance(out[j].NodeID, target)) < 0
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func (s *candidateSet) respondedClosest(target []byte, n int) []routing.Contact {
	out := make([]routing.Contact, 0, len(s.responded))
	for _, c := range s.responded {
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return routing.XorDistance(out[i].NodeID, target).Cmp(
			routing.XorDistance(out[j].NodeID, target)) < 0
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

func (s *candidateSet) unqueried(target []byte, queried, failed map[string]bool, alpha int) []routing.Contact {
	all := make([]routing.Contact, 0, len(s.byID))
	for k, c := range s.byID {
		if queried[k] || failed[k] {
			continue
		}
		all = append(all, c)
	}
	sort.SliceStable(all, func(i, j int) bool {
		return routing.XorDistance(all[i].NodeID, target).Cmp(
			routing.XorDistance(all[j].NodeID, target)) < 0
	})
	if len(all) > alpha {
		all = all[:alpha]
	}
	return all
}

func (s *candidateSet) hasUnqueriedCloserThan(target []byte, queried, failed map[string]bool, respondedClosest []routing.Contact, k int) bool {
	if len(respondedClosest) < k {
		for id := range s.byID {
			if !queried[id] && !failed[id] {
				return true
			}
		}
		return false
	}
	worst := routing.XorDistance(respondedClosest[len(respondedClosest)-1].NodeID, target)
	for id, c := range s.byID {
		if queried[id] || failed[id] {
			continue
		}
		if routing.XorDistance(c.NodeID, target).Cmp(worst) < 0 {
			return true
		}
	}
	return false
}

func key(id []byte) string { return string(id) }

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
