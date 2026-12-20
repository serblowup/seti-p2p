package security

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"seti-p2p/internal/protocol"
)

var (
	errSecureClosed     = errors.New("security: conn closed")
	errSecureBadFrame   = errors.New("security: bad frame")
	errSecureShortWrite = errors.New("security: short write")
)

type SecureConn struct {
	conn      net.Conn
	sess      *Session
	isClient  bool
	writeMu   sync.Mutex
	readMu    sync.Mutex
	closed    bool
	closeOnce sync.Once
}

func NewSecureConn(conn net.Conn, sess *Session, isClient bool) *SecureConn {
	return &SecureConn{conn: conn, sess: sess, isClient: isClient}
}

func (sc *SecureConn) Session() *Session { return sc.sess }

func (sc *SecureConn) PeerDirection() Direction {
	if sc.isClient {
		return DirectionR2I
	}
	return DirectionI2R
}

func (sc *SecureConn) SelfDirection() Direction {
	if sc.isClient {
		return DirectionI2R
	}
	return DirectionR2I
}

func (sc *SecureConn) WriteFrame(f *protocol.Frame, timeout time.Duration) error {
	sc.writeMu.Lock()
	defer sc.writeMu.Unlock()
	if sc.closed {
		return errSecureClosed
	}
	if timeout > 0 {
		if err := sc.conn.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
			return err
		}
	}
	hdr := make([]byte, protocol.HeaderSize)
	hdr[0] = f.Version
	hdr[1] = f.Type
	binary.BigEndian.PutUint16(hdr[2:4], f.Flags)
	copy(hdr[4:20], f.RequestID[:])
	binary.BigEndian.PutUint32(hdr[20:24], uint32(len(f.Payload)))

	ct, err := sc.sess.Seal(sc.SelfDirection(), f.Payload, hdr[:20])
	if err != nil {
		return err
	}
	binary.BigEndian.PutUint32(hdr[20:24], uint32(len(ct)))

	buf := make([]byte, 0, protocol.HeaderSize+len(ct))
	buf = append(buf, hdr...)
	buf = append(buf, ct...)
	return writeAll(sc.conn, buf)
}

func (sc *SecureConn) ReadFrame(timeout time.Duration) (*protocol.Frame, error) {
	sc.readMu.Lock()
	defer sc.readMu.Unlock()
	if sc.closed {
		return nil, errSecureClosed
	}
	if timeout > 0 {
		if err := sc.conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
			return nil, err
		}
	}
	hdr := make([]byte, protocol.HeaderSize)
	if _, err := io.ReadFull(sc.conn, hdr); err != nil {
		return nil, err
	}
	if hdr[0] != akeVersion {
		return nil, errSecureBadFrame
	}
	ctLen := binary.BigEndian.Uint32(hdr[20:24])
	if int(ctLen) > protocol.MaxFramePayload {
		return nil, errSecureBadFrame
	}
	ct := make([]byte, ctLen)
	if _, err := io.ReadFull(sc.conn, ct); err != nil {
		return nil, err
	}
	pt, err := sc.sess.Open(sc.PeerDirection(), ct, hdr[:20])
	if err != nil {
		return nil, err
	}
	f := &protocol.Frame{
		Version:       hdr[0],
		Type:          hdr[1],
		Flags:         binary.BigEndian.Uint16(hdr[2:4]),
		PayloadLength: uint32(len(pt)),
		Payload:       pt,
	}
	copy(f.RequestID[:], hdr[4:20])
	return f, nil
}

func (sc *SecureConn) Close() error {
	var err error
	sc.closeOnce.Do(func() {
		sc.closed = true
		if sc.sess != nil {
			sc.sess.Close()
		}
		err = sc.conn.Close()
	})
	return err
}

func (sc *SecureConn) SetReadDeadline(t time.Time) error  { return sc.conn.SetReadDeadline(t) }
func (sc *SecureConn) SetWriteDeadline(t time.Time) error { return sc.conn.SetWriteDeadline(t) }

func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return errSecureShortWrite
		}
		b = b[n:]
	}
	return nil
}
