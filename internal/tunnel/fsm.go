package tunnel

import "fmt"

type State uint8

const (
	StateBuilding State = iota
	StateActive
	StateDegraded
	StateClosing
	StateDead
)

func (s State) String() string {
	switch s {
	case StateBuilding:
		return "BUILDING"
	case StateActive:
		return "ACTIVE"
	case StateDegraded:
		return "DEGRADED"
	case StateClosing:
		return "CLOSING"
	case StateDead:
		return "DEAD"
	default:
		return fmt.Sprintf("STATE(%d)", uint8(s))
	}
}

type Event uint8

const (
	EventBuildOK Event = iota
	EventBuildFail
	EventDataAck
	EventAckTimeout
	EventHopFailed
	EventClose
	EventTTLExpired
)

func (e Event) String() string {
	switch e {
	case EventBuildOK:
		return "BUILD_OK"
	case EventBuildFail:
		return "BUILD_FAIL"
	case EventDataAck:
		return "DATA_ACK"
	case EventAckTimeout:
		return "ACK_TIMEOUT"
	case EventHopFailed:
		return "HOP_FAILED"
	case EventClose:
		return "CLOSE"
	case EventTTLExpired:
		return "TTL_EXPIRED"
	default:
		return fmt.Sprintf("EVENT(%d)", uint8(e))
	}
}

var errTransition = fmt.Errorf("tunnel: invalid transition")

func Transition(s State, e Event) (State, error) {
	switch s {
	case StateBuilding:
		switch e {
		case EventBuildOK:
			return StateActive, nil
		case EventBuildFail:
			return StateDead, nil
		case EventClose:
			return StateClosing, nil
		}
	case StateActive:
		switch e {
		case EventDataAck:
			return StateActive, nil
		case EventAckTimeout:
			return StateDegraded, nil
		case EventHopFailed:
			return StateDegraded, nil
		case EventClose:
			return StateClosing, nil
		case EventTTLExpired:
			return StateClosing, nil
		}
	case StateDegraded:
		switch e {
		case EventDataAck:
			return StateActive, nil
		case EventBuildOK:
			return StateActive, nil
		case EventBuildFail:
			return StateDead, nil
		case EventClose:
			return StateClosing, nil
		}
	case StateClosing:
		if e == EventClose {
			return StateDead, nil
		}
	case StateDead:
		return StateDead, fmt.Errorf("%w: state=%s event=%s", errTransition, s, e)
	}
	return s, fmt.Errorf("%w: state=%s event=%s", errTransition, s, e)
}
