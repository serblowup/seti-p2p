package integration

import (
	"context"
	"testing"
	"time"
)

func TestSendMessageE2E(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy app test")
	}
	_, clients := newTunnelCluster(t, 27401, 20, 3)

	initiator := clients[0]
	destination := clients[19]
	destContact, err := destination.SelfContact()
	if err != nil {
		t.Fatalf("dest SelfContact: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	rec, err := initiator.SendMessage(ctx, destContact, "hello app", true)
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if rec.Status != "delivered" {
		t.Fatalf("status=%q, want delivered", rec.Status)
	}
	if rec.DeliveredAtMs == 0 {
		t.Fatal("DeliveredAtMs not set")
	}
	hist := initiator.MessageHistory()
	if len(hist) != 1 {
		t.Fatalf("history len=%d, want 1", len(hist))
	}
	if hist[0].MessageID != rec.MessageID {
		t.Fatal("history message_id mismatch")
	}
	t.Logf("delivered: message_id=%x tunnel=%x rtt_ms=%d",
		rec.MessageID[:4], rec.TunnelID[:4], rec.DeliveredAtMs-rec.SentAtMs)
}
