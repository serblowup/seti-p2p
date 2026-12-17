package unit

import (
	"sync"
	"testing"
	"time"

	"seti-p2p/internal/protocol"
)

func TestServerSurvivesPostAKEUnknownType(t *testing.T) {
	_, addr := startTestNode(t)
	sc, closeFn := dialSecure(t, addr)
	defer closeFn()

	bad := &protocol.Frame{
		Version:   1,
		Type:      0xFE,
		RequestID: protocol.NewRequestID(),
		Payload:   []byte(`{}`),
	}
	if err := sc.WriteFrame(bad, 2*time.Second); err != nil {
		t.Fatalf("write unknown type: %v", err)
	}
	resp, err := sc.ReadFrame(2 * time.Second)
	if err != nil {
		t.Fatalf("read error response: %v", err)
	}
	if resp.Type != protocol.TypeError {
		t.Fatalf("resp.Type=%#x, want TypeError (%#x)", resp.Type, protocol.TypeError)
	}

	sc2, closeFn2 := dialSecure(t, addr)
	defer closeFn2()
	if err := sc2.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("post-error PING write: %v", err)
	}
	pong, err := sc2.ReadFrame(2 * time.Second)
	if err != nil {
		t.Fatalf("post-error PING read: %v", err)
	}
	if pong.Type != protocol.TypePong {
		t.Fatalf("pong.Type=%#x, want TypePong", pong.Type)
	}
}

func TestServerSurvivesPostAKEBadPayload(t *testing.T) {
	_, addr := startTestNode(t)
	sc, closeFn := dialSecure(t, addr)
	defer closeFn()

	bad := &protocol.Frame{
		Version:   1,
		Type:      protocol.TypePing,
		RequestID: protocol.NewRequestID(),
		Payload:   []byte(`{not-valid-json`),
	}
	if err := sc.WriteFrame(bad, 2*time.Second); err != nil {
		t.Fatalf("write bad payload: %v", err)
	}
	resp, err := sc.ReadFrame(2 * time.Second)
	if err != nil {
		t.Fatalf("read error response: %v", err)
	}
	if resp.Type != protocol.TypeError {
		t.Fatalf("resp.Type=%#x, want TypeError", resp.Type)
	}

	sc2, closeFn2 := dialSecure(t, addr)
	defer closeFn2()
	if err := sc2.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
		t.Fatalf("post-bad-payload PING write: %v", err)
	}
	pong, err := sc2.ReadFrame(2 * time.Second)
	if err != nil {
		t.Fatalf("post-bad-payload PING read: %v", err)
	}
	if pong.Type != protocol.TypePong {
		t.Fatalf("pong.Type=%#x, want TypePong", pong.Type)
	}
}

func TestServerSurvivesSingleConnOverload(t *testing.T) {
	_, addr := startTestNode(t)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc, closeFn := dialSecure(t, addr)
		defer closeFn()
		for i := 0; i < 50; i++ {
			f := &protocol.Frame{
				Version:   1,
				Type:      0xFE,
				RequestID: protocol.NewRequestID(),
				Payload:   []byte(`{}`),
			}
			if err := sc.WriteFrame(f, 500*time.Millisecond); err != nil {
				return
			}
			_, _ = sc.ReadFrame(500 * time.Millisecond)
		}
	}()

	for i := 0; i < 5; i++ {
		sc, closeFn := dialSecure(t, addr)
		if err := sc.WriteFrame(validPingFrame(t), 2*time.Second); err != nil {
			closeFn()
			t.Fatalf("legit PING %d write: %v", i, err)
		}
		pong, err := sc.ReadFrame(2 * time.Second)
		closeFn()
		if err != nil {
			t.Fatalf("legit PING %d read: %v", i, err)
		}
		if pong.Type != protocol.TypePong {
			t.Fatalf("legit PING %d type=%#x, want TypePong", i, pong.Type)
		}
	}
	wg.Wait()
}
