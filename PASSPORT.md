# Паспорт реализации seti-p2p (`PASSPORT.md`)

**Проект:** Защищённая оверлейная сеть передачи данных на основе пиринговых протоколов (`seti-p2p`).
**Уровень:** продвинутый (`N = 20–21`, `K = 4`, `ALPHA = 3`, `R = 3`, 3 ретранслятора, пул 3 туннелей).

| Параметр | Значение | Где в коде или данных |
|---|---|---|
| `tag`, хэш коммита | `v1.0-final` (актуальный хэш: `git rev-parse HEAD`) | `git tag -l`, `results/8/manifest.json` |
| Конфигурируемые параметры | `k_bucket_size=4`, `alpha=3`, `ttl_seconds=180`, `connect=3000ms`, `read/ping/write=5000ms`, `tunnel_min_relays=3`, `tunnel_max_hops=5`, `tunnel_pool_size=3`, `tunnel_ack_timeout_ms=3000`, `tunnel_degrade_threshold=2`, `tunnel_relay_rating_enabled`, `file_*`, `sybil_max_per_subnet`, `lookup_disjoint_paths`, `advertise_host` | `internal/config/config.go:Config`, `Default()`, `applyEnv()`, `Validate()` |
| Язык, стек, библиотеки | Go `1.27.5`, stdlib `crypto/*` (`ed25519`, `ecdh`, `hkdf`, `aes`, `cipher`, `sha256`, `x509`, `rand`), `net`, `encoding/json`; для бенчмарка форматов — `fxamacker/cbor/v2`, `vmihailenco/msgpack/v5`; анализ — Python 3 + `matplotlib` | `go.mod`, `requirements-analysis.txt` |
| Формат сериализации | 24-байтовый бинарный заголовок (Big-Endian) + строгий JSON (`DisallowUnknownFields` + `!dec.More()`) | `internal/protocol/frame.go:ReadFrame`, `WriteFrame`; `internal/protocol/messages.go:decodeStrict` |
| Формула `NodeID` | `NodeID = SHA-256(DER SPKI(Ed25519 pub))` (256 бит), сверка `priv.Public() == pub` при загрузке | `internal/identity/identity.go:NodeIDFromPublicKey`, `VerifyNodeID`, `load` |
| Защита канала | Собственный AKE (`AKE_INIT 0x09`, `AKE_RESP 0x0A`, `AKEFIN 0x0B`: Ed25519 + X25519 + HKDF-SHA-256) + `SecureConn` (AES-256-GCM, `AAD = hdr[:20]`); открытый режим запрещён | `internal/security/ake.go:ClientHandshake`, `ServerHandshake`; `internal/security/secure_conn.go` |
| Проверка связи ключа и ожидаемого `NodeID` | В `ClientHandshake`/`ServerHandshake` (`VerifyNodeID` + `expectedPeerID`), в `bootstrapPing` (закрепление `bootstrap_peers[].node_id`) и в `routing.FromWire` | `internal/security/ake.go`, `internal/node/node.go:bootstrapPing`, `internal/routing/contact.go:FromWire` |
| Защита от повтора | Монотонные 64-битные счётчики направлений в 12-Б nonce (`dir \|\| 000000 \|\| cnt_be64`), отказ при переполнении `2^64-1`; bounded LRU `session_id` (1024); дедупликация `message_id` в `DedupCache` | `internal/security/session.go:Seal`, `Open`, `SessionReplayCache`; `internal/tunnel/dedup.go` |
| Условие остановки `lookup` | Продолжать, пока `len(respondedClosest) < k` либо существует неопрошенный не-`failed` кандидат ближе `k`-го ответившего (`respondedClosest[k-1]`) | `internal/dht/lookup.go:hasUnqueriedCloserThan`, `Run` |
| Выбор ретрансляторов | `RandomSelector` / `RatingSelector` (`ProfileStore`: EMA RTT, доля успехов, отказы, подсеть), логирование в `selector-log.jsonl` | `internal/tunnel/selector.go`, `internal/tunnel/profile.go`, `internal/node/tunnel.go:BuildTunnelExcluding` |
| Пороги перехода туннеля в `DEGRADED` | `tunnel_degrade_threshold = 2` (или немедленно при `HOP_FAILED` / `ACK_TIMEOUT` через `HopError` с `failed_node_id`) | `internal/config/config.go`, `internal/tunnel/fsm.go:ApplyEvent`, `internal/node/app.go:SendMessageVia` |
| TTL записи и интервал `republish` | `ttl_seconds = 180`, переопубликование раз в `TTL/2` (`90 с`) из изолированного `ownRecords`, очистка `expireLoop` раз в `30 с` | `internal/node/republish.go:republishLoop`, `republishOnce`, `expireLoop` |
| Расширения этапа 7 | Передача файлов поверх E2E (`0x14–0x17`, `TunnelKindFile=0x04`, блоки 32 КиБ, SHA-256), ограниченный underlay (3 Docker-сети), `tc/netem` (4 профиля), профиль `random` vs `rating`, Sybil-квота (`/24`, `/48`) и `LookupDisjointPaths` | `internal/node/file.go`, `docker-compose.underlay.yml`, `scripts/netem_experiment.sh`, `internal/routing/table.go:SetMaxPerSubnet`, `internal/dht/lookup.go:LookupDisjointPaths` |
