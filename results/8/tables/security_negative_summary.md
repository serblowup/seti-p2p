# Негативные криптографические и replay-тесты (S11)

- **PASS:** 14
- **FAIL:** 0

- `PASS` `seti-p2p/internal/security::TestSessionCounterExhausted`
- `PASS` `seti-p2p/tests/integration::TestBootstrapPinnedNodeID`
- `PASS` `seti-p2p/tests/integration::TestSecurityNegative_DHTRecordRollback`
- `PASS` `seti-p2p/tests/integration::TestSecurityNegative_ExpiredRecord`
- `PASS` `seti-p2p/tests/integration::TestSecurityNegative_RecordTampered`
- `PASS` `seti-p2p/tests/unit::TestAKEHandshakeSuccess`
- `PASS` `seti-p2p/tests/unit::TestAKEReplayedSessionIDRejected`
- `PASS` `seti-p2p/tests/unit::TestAKETamperedInitRejected`
- `PASS` `seti-p2p/tests/unit::TestAKEWrongPeerID`
- `PASS` `seti-p2p/tests/unit::TestSecureConnDeliversMismatchedRequestID`
- `PASS` `seti-p2p/tests/unit::TestSecureConnReplayRejected`
- `PASS` `seti-p2p/tests/unit::TestSecureConnRoundTrip`
- `PASS` `seti-p2p/tests/unit::TestSecureConnTamperedCiphertext`
- `PASS` `seti-p2p/tests/unit::TestServerHandshakeTimeout`
