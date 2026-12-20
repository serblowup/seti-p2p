package unit

import (
	"bytes"
	"encoding/json"
	"testing"

	"seti-p2p/internal/tunnel"
)

func TestSelectorLogJSONRoundTrip(t *testing.T) {
	logv := tunnel.SelectorLog{
		Mode:       "rating",
		Candidates: 5,
		Accepted: [][]byte{
			bytes.Repeat([]byte{0x01}, 32),
			bytes.Repeat([]byte{0x02}, 32),
		},
		Rejected: []tunnel.CandidateRejection{
			{NodeID: bytes.Repeat([]byte{0x03}, 32), Reason: tunnel.RejectDestination},
			{NodeID: bytes.Repeat([]byte{0x04}, 32), Reason: tunnel.RejectSubnetClash},
		},
	}
	raw, err := json.Marshal(logv)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got tunnel.SelectorLog
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Mode != logv.Mode || got.Candidates != logv.Candidates {
		t.Fatalf("scalar mismatch")
	}
	if len(got.Accepted) != len(logv.Accepted) {
		t.Fatalf("accepted len=%d", len(got.Accepted))
	}
	if len(got.Rejected) != len(logv.Rejected) {
		t.Fatalf("rejected len=%d", len(got.Rejected))
	}
	if got.Rejected[0].Reason != tunnel.RejectDestination {
		t.Fatalf("reason mismatch")
	}
}
