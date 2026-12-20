package tunnel

import (
	"sync"
)

type ProfileStore struct {
	mu       sync.RWMutex
	profiles map[string]*RelayProfile
}

func NewProfileStore() *ProfileStore {
	return &ProfileStore{profiles: make(map[string]*RelayProfile)}
}

func (s *ProfileStore) Get(nodeID []byte) (RelayProfile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.profiles[string(nodeID)]
	if !ok {
		return RelayProfile{}, false
	}
	return *p, true
}

func (s *ProfileStore) Update(nodeID []byte, fn func(*RelayProfile)) {
	if len(nodeID) != 32 || fn == nil {
		return
	}
	k := string(nodeID)
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.profiles[k]
	if !ok {
		p = &RelayProfile{NodeID: append([]byte(nil), nodeID...)}
		s.profiles[k] = p
	}
	fn(p)
}

func (s *ProfileStore) Snapshot() []RelayProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RelayProfile, 0, len(s.profiles))
	for _, p := range s.profiles {
		cp := *p
		cp.NodeID = append([]byte(nil), p.NodeID...)
		out = append(out, cp)
	}
	return out
}
