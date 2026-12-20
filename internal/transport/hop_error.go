package transport

import "fmt"

type HopError struct {
	NodeID []byte
	Err    error
}

func (e *HopError) Error() string {
	if len(e.NodeID) >= 4 {
		return fmt.Sprintf("hop %x failed: %v", e.NodeID[:4], e.Err)
	}
	return fmt.Sprintf("hop %x failed: %v", e.NodeID, e.Err)
}

func (e *HopError) Unwrap() error { return e.Err }
