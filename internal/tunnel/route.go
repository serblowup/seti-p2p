package tunnel

import (
	"bytes"
	"errors"
	"fmt"
	"time"

	"seti-p2p/internal/routing"
)

var (
	ErrRouteTooShort        = errors.New("tunnel: route too short")
	ErrRouteTooLong         = errors.New("tunnel: route too long")
	ErrRouteLoop            = errors.New("tunnel: route contains loop")
	ErrRouteBadDestination  = errors.New("tunnel: destination mismatch")
	ErrRouteExpired         = errors.New("tunnel: route expired")
	ErrRouteInitiatorInPath = errors.New("tunnel: initiator in path")
	ErrRouteBadHop          = errors.New("tunnel: bad hop")
	ErrRouteBadInitiator    = errors.New("tunnel: bad initiator contact")
)

type Route struct {
	TunnelID         [16]byte
	Path             []routing.Contact
	MaxHops          uint8
	ExpiresAt        time.Time
	InitiatorID      []byte
	InitiatorContact routing.Contact
	DestinationID    []byte
}

func (r *Route) Validate(minRelays int, now time.Time) error {
	if len(r.InitiatorID) != 32 {
		return fmt.Errorf("%w: initiator node_id length %d", ErrRouteBadHop, len(r.InitiatorID))
	}
	if len(r.InitiatorContact.NodeID) != 32 {
		return fmt.Errorf("%w: initiator contact node_id length %d",
			ErrRouteBadInitiator, len(r.InitiatorContact.NodeID))
	}
	if !bytes.Equal(r.InitiatorContact.NodeID, r.InitiatorID) {
		return fmt.Errorf("%w: initiator contact node_id mismatch", ErrRouteBadInitiator)
	}
	if r.InitiatorContact.Host == "" || r.InitiatorContact.Port == 0 {
		return fmt.Errorf("%w: initiator contact has empty address", ErrRouteBadInitiator)
	}
	if len(r.DestinationID) != 32 {
		return fmt.Errorf("%w: destination node_id length %d", ErrRouteBadHop, len(r.DestinationID))
	}
	if r.MaxHops == 0 {
		return fmt.Errorf("%w: max_hops=0", ErrRouteTooLong)
	}
	if len(r.Path) < minRelays+1 {
		return fmt.Errorf("%w: len(path)=%d < min_relays+1=%d",
			ErrRouteTooShort, len(r.Path), minRelays+1)
	}
	if len(r.Path)-1 > int(r.MaxHops) {
		return fmt.Errorf("%w: len(path)-1=%d > max_hops=%d",
			ErrRouteTooLong, len(r.Path)-1, r.MaxHops)
	}
	last := r.Path[len(r.Path)-1]
	if !bytes.Equal(last.NodeID, r.DestinationID) {
		return fmt.Errorf("%w: path tail is not destination", ErrRouteBadDestination)
	}
	seen := make(map[string]struct{}, len(r.Path))
	for i, c := range r.Path {
		if len(c.NodeID) != 32 {
			return fmt.Errorf("%w: hop %d node_id length %d", ErrRouteBadHop, i, len(c.NodeID))
		}
		if c.Host == "" || c.Port == 0 {
			return fmt.Errorf("%w: hop %d has empty address", ErrRouteBadHop, i)
		}
		if bytes.Equal(c.NodeID, r.InitiatorID) {
			return fmt.Errorf("%w: hop %d equals initiator", ErrRouteInitiatorInPath, i)
		}
		k := string(c.NodeID)
		if _, dup := seen[k]; dup {
			return fmt.Errorf("%w: hop %d duplicates node_id", ErrRouteLoop, i)
		}
		seen[k] = struct{}{}
	}
	if !r.ExpiresAt.After(now) {
		return fmt.Errorf("%w: expires_at=%s now=%s",
			ErrRouteExpired, r.ExpiresAt.Format(time.RFC3339), now.Format(time.RFC3339))
	}
	return nil
}

func (r *Route) Relays() []routing.Contact {
	if len(r.Path) == 0 {
		return nil
	}
	out := make([]routing.Contact, len(r.Path)-1)
	copy(out, r.Path[:len(r.Path)-1])
	return out
}

func (r *Route) Destination() routing.Contact {
	if len(r.Path) == 0 {
		return routing.Contact{}
	}
	return r.Path[len(r.Path)-1]
}

func (r *Route) Contains(nodeID []byte) bool {
	for _, c := range r.Path {
		if bytes.Equal(c.NodeID, nodeID) {
			return true
		}
	}
	return false
}
