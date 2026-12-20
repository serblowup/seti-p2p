package integration

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"seti-p2p/internal/identity"
)

func mustIdentityInt(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	nid, err := identity.NodeIDFromPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv, nid
}
