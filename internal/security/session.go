package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"sync"
)

type Direction uint8

const (
	DirectionI2R Direction = 0x01
	DirectionR2I Direction = 0x02
)

type Session struct {
	SessionID []byte

	i2r cipher.AEAD
	r2i cipher.AEAD

	i2rSend uint64
	r2iSend uint64
	i2rRecv uint64
	r2iRecv uint64

	mu     sync.Mutex
	closed bool
}

func deriveSession(sharedSecret []byte, t *Transcript) (*Session, error) {
	if len(sharedSecret) != 32 {
		return nil, errors.New("security: bad shared secret size")
	}
	th := t.Hash()

	prk, err := hkdf.Extract(sha256.New, sharedSecret, t.SessionID)
	if err != nil {
		return nil, err
	}

	kI2R, err := hkdf.Expand(sha256.New, prk, string(append([]byte("seti-p2p/ake i2r"), th[:]...)), 32)
	if err != nil {
		return nil, err
	}
	kR2I, err := hkdf.Expand(sha256.New, prk, string(append([]byte("seti-p2p/ake r2i"), th[:]...)), 32)
	if err != nil {
		return nil, err
	}

	i2rBlock, err := aes.NewCipher(kI2R)
	if err != nil {
		return nil, err
	}
	i2rAEAD, err := cipher.NewGCM(i2rBlock)
	if err != nil {
		return nil, err
	}
	r2iBlock, err := aes.NewCipher(kR2I)
	if err != nil {
		return nil, err
	}
	r2iAEAD, err := cipher.NewGCM(r2iBlock)
	if err != nil {
		return nil, err
	}

	zeroize(kI2R)
	zeroize(kR2I)

	return &Session{
		SessionID: append([]byte(nil), t.SessionID...),
		i2r:       i2rAEAD,
		r2i:       r2iAEAD,
	}, nil
}

func (s *Session) Seal(dir Direction, plaintext, aad []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("security: session closed")
	}
	var aead cipher.AEAD
	var ctr *uint64
	switch dir {
	case DirectionI2R:
		aead, ctr = s.i2r, &s.i2rSend
	case DirectionR2I:
		aead, ctr = s.r2i, &s.r2iSend
	default:
		return nil, errors.New("security: bad direction")
	}
	if *ctr == ^uint64(0) {
		return nil, errors.New("security: counter exhausted")
	}
	nonce := makeNonce(dir, *ctr)
	out := aead.Seal(nil, nonce, plaintext, aad)
	*ctr++
	return out, nil
}

func (s *Session) Open(dir Direction, ciphertext, aad []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("security: session closed")
	}
	var aead cipher.AEAD
	var ctr *uint64
	switch dir {
	case DirectionI2R:
		aead, ctr = s.i2r, &s.i2rRecv
	case DirectionR2I:
		aead, ctr = s.r2i, &s.r2iRecv
	default:
		return nil, errors.New("security: bad direction")
	}
	if *ctr == ^uint64(0) {
		return nil, errors.New("security: counter exhausted")
	}
	nonce := makeNonce(dir, *ctr)
	pt, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, errors.New("security: aead open failed")
	}
	*ctr++
	return pt, nil
}

func (s *Session) LastSeen(dir Direction) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch dir {
	case DirectionI2R:
		return s.i2rRecv
	case DirectionR2I:
		return s.r2iRecv
	}
	return 0
}

func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.i2r = nil
	s.r2i = nil
}

func makeNonce(dir Direction, counter uint64) []byte {
	n := make([]byte, 12)
	n[0] = byte(dir)
	n[4] = byte(counter >> 56)
	n[5] = byte(counter >> 48)
	n[6] = byte(counter >> 40)
	n[7] = byte(counter >> 32)
	n[8] = byte(counter >> 24)
	n[9] = byte(counter >> 16)
	n[10] = byte(counter >> 8)
	n[11] = byte(counter)
	return n
}

func zeroize(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
