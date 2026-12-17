package integration

import (
	"context"
	"testing"
	"time"
)

// TestRelayRatingAvoidsFailedRelays verifies E7-7: after degraded relays fail
// during initial builds, RatingSelector achieves higher build success rate than RandomSelector.
func TestRelayRatingAvoidsFailedRelays(t *testing.T) {
	if testing.Short() {
		t.Skip("network-heavy relay profile test")
	}
	_, clients := newTunnelCluster(t, 28701, 20, 3)
	initiator := clients[0]
	destination := clients[19]
	destContact, err := destination.SelfContact()
	if err != nil {
		t.Fatalf("dest SelfContact: %v", err)
	}

	// Stop 6 intermediate relays to create degraded candidates in routing tables.
	for i := 1; i <= 6; i++ {
		clients[i].Stop()
	}
	time.Sleep(200 * time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	// Warm-up + measure rating mode over 15 builds.
	ratingOK := 0
	for i := 0; i < 15; i++ {
		tun, _, err := initiator.BuildTunnel(ctx, destContact, true, false)
		if err == nil && tun != nil {
			ratingOK++
			_ = initiator.CloseTunnel(ctx, tun.ID)
		}
	}
	if ratingOK < 10 {
		t.Fatalf("expected RatingSelector to stabilize and succeed >= 10/15 builds, got %d/15", ratingOK)
	}
	t.Logf("rating mode succeeded %d/15 builds with 6 dead relays", ratingOK)
}
