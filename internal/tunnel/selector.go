package tunnel

import (
	"bytes"
	"fmt"
	"math/rand"
	"sort"
	"time"

	"seti-p2p/internal/routing"
)

type RejectReason string

const (
	RejectInitiator     RejectReason = "initiator"
	RejectDestination   RejectReason = "destination"
	RejectDuplicate     RejectReason = "duplicate"
	RejectInactive      RejectReason = "inactive"
	RejectSubnetClash   RejectReason = "subnet_clash"
	RejectLowScore      RejectReason = "low_score"
)

type CandidateRejection struct {
	NodeID []byte
	Reason RejectReason
}

type SelectorLog struct {
	Mode       string              `json:"mode"`
	Candidates int                 `json:"candidates"`
	Accepted   [][]byte            `json:"accepted"`
	Rejected   []CandidateRejection `json:"rejected"`
}

type Selector interface {
	Select(pool []routing.Contact, selfID, destinationID []byte, need int, profiles *ProfileStore, now time.Time) ([]routing.Contact, SelectorLog, error)
}

type RandomSelector struct {
	SubnetDiversity bool
	Rng             *rand.Rand
}

func (s *RandomSelector) Select(pool []routing.Contact, selfID, destinationID []byte, need int, profiles *ProfileStore, now time.Time) ([]routing.Contact, SelectorLog, error) {
	return selectCommon(s, pool, selfID, destinationID, need, profiles, now, false)
}

type RatingSelector struct {
	SubnetDiversity bool
	MinScore        float64
}

func (s *RatingSelector) Select(pool []routing.Contact, selfID, destinationID []byte, need int, profiles *ProfileStore, now time.Time) ([]routing.Contact, SelectorLog, error) {
	return selectCommon(s, pool, selfID, destinationID, need, profiles, now, true)
}

func selectCommon(s Selector, pool []routing.Contact, selfID, destinationID []byte, need int, profiles *ProfileStore, now time.Time, rating bool) ([]routing.Contact, SelectorLog, error) {
	logv := SelectorLog{Candidates: len(pool)}
	if rating {
		logv.Mode = "rating"
	} else {
		logv.Mode = "random"
	}
	if need <= 0 {
		return nil, logv, fmt.Errorf("tunnel: need > 0 required")
	}

	var rs *RandomSelector
	var rt *RatingSelector
	subnetDiv := false
	if rating {
		rt = s.(*RatingSelector)
		subnetDiv = rt.SubnetDiversity
	} else {
		rs = s.(*RandomSelector)
		subnetDiv = rs.SubnetDiversity
	}

	type cand struct {
		c     routing.Contact
		score float64
	}
	accepted := make([]cand, 0, len(pool))
	seenIDs := make(map[string]struct{}, len(pool))
	seenSubnets := make(map[string]struct{}, len(pool))

	for _, c := range pool {
		if len(c.NodeID) != 32 {
			logv.Rejected = append(logv.Rejected, CandidateRejection{NodeID: c.NodeID, Reason: RejectInactive})
			continue
		}
		if bytes.Equal(c.NodeID, selfID) {
			logv.Rejected = append(logv.Rejected, CandidateRejection{NodeID: c.NodeID, Reason: RejectInitiator})
			continue
		}
		if bytes.Equal(c.NodeID, destinationID) {
			logv.Rejected = append(logv.Rejected, CandidateRejection{NodeID: c.NodeID, Reason: RejectDestination})
			continue
		}
		if c.Host == "" || c.Port == 0 {
			logv.Rejected = append(logv.Rejected, CandidateRejection{NodeID: c.NodeID, Reason: RejectInactive})
			continue
		}
		k := string(c.NodeID)
		if _, dup := seenIDs[k]; dup {
			logv.Rejected = append(logv.Rejected, CandidateRejection{NodeID: c.NodeID, Reason: RejectDuplicate})
			continue
		}
		seenIDs[k] = struct{}{}

		score := 0.5
		if profiles != nil {
			if p, ok := profiles.Get(c.NodeID); ok {
				score = p.Score(now)
			}
		}
		if rating && rt != nil && score < rt.MinScore {
			logv.Rejected = append(logv.Rejected, CandidateRejection{NodeID: c.NodeID, Reason: RejectLowScore})
			continue
		}

		subnet := SubnetOf(c.Host)
		if subnetDiv && subnet != "" {
			if _, clash := seenSubnets[subnet]; clash {
				logv.Rejected = append(logv.Rejected, CandidateRejection{NodeID: c.NodeID, Reason: RejectSubnetClash})
				continue
			}
		}
		accepted = append(accepted, cand{c: c, score: score})
	}

	if len(accepted) < need {
		ids := make([][]byte, 0, len(accepted))
		for _, a := range accepted {
			ids = append(ids, a.c.NodeID)
		}
		logv.Accepted = ids
		return nil, logv, fmt.Errorf("tunnel: not enough candidates: accepted=%d need=%d", len(accepted), need)
	}

	if rating {
		sort.SliceStable(accepted, func(i, j int) bool {
			return accepted[i].score > accepted[j].score
		})
	} else {
		seed := int64(0)
		if rs != nil && rs.Rng != nil {
			seed = rs.Rng.Int63()
		} else {
			seed = time.Now().UnixNano()
		}
		r := rand.New(rand.NewSource(seed))
		r.Shuffle(len(accepted), func(i, j int) {
			accepted[i], accepted[j] = accepted[j], accepted[i]
		})
	}

	out := make([]routing.Contact, 0, need)
	acceptedIDs := make([][]byte, 0, need)
	usedSubnets := make(map[string]struct{}, need)
	for _, a := range accepted {
		if len(out) >= need {
			break
		}
		subnet := SubnetOf(a.c.Host)
		if subnetDiv && subnet != "" {
			if _, clash := usedSubnets[subnet]; clash {
				logv.Rejected = append(logv.Rejected, CandidateRejection{NodeID: a.c.NodeID, Reason: RejectSubnetClash})
				continue
			}
			usedSubnets[subnet] = struct{}{}
		}
		out = append(out, a.c)
		acceptedIDs = append(acceptedIDs, a.c.NodeID)
	}
	if len(out) < need {
		logv.Accepted = acceptedIDs
		return nil, logv, fmt.Errorf("tunnel: subnet diversity left %d candidates, need %d", len(out), need)
	}
	logv.Accepted = acceptedIDs
	return out, logv, nil
}