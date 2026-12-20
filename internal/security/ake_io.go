package security

import (
	"errors"
	"io"
	"seti-p2p/internal/protocol"
)

const akeVersion uint8 = 1

var (
	errAKEUnexpectedType = errors.New("ake: unexpected frame type")
	errAKERead           = errors.New("ake: read frame")
	errAKEWrite          = errors.New("ake: write frame")
)

func writeAKE(w io.Writer, typ uint8, payload any) error {
	raw, err := protocol.EncodePayload(payload)
	if err != nil {
		return err
	}
	f := &protocol.Frame{
		Version:   akeVersion,
		Type:      typ,
		RequestID: protocol.NewRequestID(),
		Payload:   raw,
	}
	if _, err := w.Write(f.Marshal()); err != nil {
		return err
	}
	return nil
}

func readAKEFrame(r io.Reader) (*protocol.Frame, error) {
	f, err := protocol.ReadFrame(r, akeVersion, protocol.MaxFramePayload)
	if err != nil {
		return nil, errAKERead
	}
	return f, nil
}

func readAKEInit(r io.Reader) (protocol.AKEInitPayload, error) {
	f, err := readAKEFrame(r)
	if err != nil {
		return protocol.AKEInitPayload{}, err
	}
	if f.Type != protocol.TypeAKEInit {
		return protocol.AKEInitPayload{}, errAKEUnexpectedType
	}
	return protocol.DecodeAKEInit(f.Payload)
}

func readAKEResp(r io.Reader) (protocol.AKERespPayload, error) {
	f, err := readAKEFrame(r)
	if err != nil {
		return protocol.AKERespPayload{}, err
	}
	if f.Type != protocol.TypeAKEResp {
		return protocol.AKERespPayload{}, errAKEUnexpectedType
	}
	return protocol.DecodeAKEResp(f.Payload)
}

func readAKEFin(r io.Reader) (protocol.AKEFinPayload, error) {
	f, err := readAKEFrame(r)
	if err != nil {
		return protocol.AKEFinPayload{}, err
	}
	if f.Type != protocol.TypeAKEFin {
		return protocol.AKEFinPayload{}, errAKEUnexpectedType
	}
	return protocol.DecodeAKEFin(f.Payload)
}
