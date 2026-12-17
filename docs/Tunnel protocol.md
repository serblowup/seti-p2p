# Спецификация туннельного протокола seti-p2p (Этап 5)

## 1. Назначение

Документ фиксирует форматы сообщений, конечный автомат, алгоритм построения,
ретрансляции, end-to-end защиты, выбора ретрансляторов, пула туннелей и
восстановления после отказа ретранслятора, реализованные на этапе 5 в
`internal/tunnel/`, `internal/node/tunnel*.go`, `internal/node/app.go` и
`internal/protocol/messages.go`.

Все туннельные кадры передаются поверх существующего кадра версии 1
(`HeaderSize = 24`, `MAX_FRAME_PAYLOAD = 65536`) и защищённого межузлового
канала `AKE` + `SecureConn` (AES-256-GCM).

---

## 2. Типы кадров (версия 1)

| Код | Константа | Назначение |
|---|---|---|
| `0x0C` | `TypeTunnelBuild` | Запрос построения маршрута по цепочке хопов |
| `0x0D` | `TypeTunnelBuildOK` | Подтверждение включения ретранслятора/получателя |
| `0x0E` | `TypeTunnelBuildFail` | Отказ включения в маршрут |
| `0x0F` | `TypeTunnelData` | Передача данных через туннель (forward/backward) |
| `0x10` | `TypeTunnelAck` | Подтверждение доставки туннельного кадра |
| `0x11` | `TypeTunnelClose` | Закрытие туннеля |
| `0x12` | `TypeAppMessage` | Прикладное сообщение поверх E2E-туннеля |
| `0x13` | `TypeAppAck` | Подтверждение доставки прикладного сообщения |
| `0x14` | `TypeAppFileMeta` | Метаданные передачи файла поверх E2E-туннеля (`FileMetaPayload`, этап 7) |
| `0x15` | `TypeAppFileChunk` | Номерной блок файла с `chunk_sha256` (`FileChunkPayload`, этап 7) |
| `0x16` | `TypeAppFileAck` | Подтверждение метаданных/блока/сборки (`FileAckPayload`, этап 7) |
| `0x17` | `TypeAppFileComplete` | Завершение передачи и подтверждение итогового `SHA-256` (этап 7) |
| `0x7F` | `TypeError` | Ошибка RPC; расширена опциональным `failed_node_id` |

---

## 3. Модель маршрута (`internal/tunnel/route.go`)

```go
type Route struct {
    TunnelID         [16]byte
    Path             []routing.Contact // [relay_0, ..., relay_{m-1}, destination]
    MaxHops          uint8
    ExpiresAt        time.Time
    InitiatorID      []byte
    InitiatorContact routing.Contact
    DestinationID    []byte
}
```

Правила валидации `Route.Validate(minRelays, now)`:

- `len(InitiatorID) == 32`, `InitiatorContact.NodeID == InitiatorID`,
  непустые `Host` и `Port`;
- `len(DestinationID) == 32`, `MaxHops > 0`;
- `len(Path) >= minRelays + 1` и `len(Path) - 1 <= int(MaxHops)`;
- последний элемент `Path` совпадает с `DestinationID`;
- инициатор не входит в `Path` (`ErrRouteInitiatorInPath`);
- все узлы в `Path` уникальны, петли запрещены (`ErrRouteLoop`);
- срок действия не истёк: `ExpiresAt.After(now)` (`ErrRouteExpired`).

По умолчанию для продвинутого уровня: `tunnel_min_relays = 3`,
`tunnel_max_hops = 5` (цепочка из 3 ретрансляторов + получатель = 4 хопа).

---

## 4. Конечный автомат (`internal/tunnel/fsm.go`)

Состояния: `BUILDING`, `ACTIVE`, `DEGRADED`, `CLOSING`, `DEAD`.

События: `BUILD_OK`, `BUILD_FAIL`, `DATA_ACK`, `ACK_TIMEOUT`, `HOP_FAILED`,
`CLOSE`, `TTL_EXPIRED`.

| Из состояния | Событие | В состояние |
|---|---|---|
| `BUILDING` | `BUILD_OK` | `ACTIVE` |
| `BUILDING` | `BUILD_FAIL` | `DEAD` |
| `BUILDING` | `CLOSE` | `CLOSING` |
| `ACTIVE` | `DATA_ACK` | `ACTIVE` |
| `ACTIVE` | `ACK_TIMEOUT` / `HOP_FAILED` | `DEGRADED` |
| `ACTIVE` | `CLOSE` / `TTL_EXPIRED` | `CLOSING` |
| `DEGRADED` | `DATA_ACK` / `BUILD_OK` | `ACTIVE` |
| `DEGRADED` | `BUILD_FAIL` | `DEAD` |
| `DEGRADED` | `CLOSE` | `CLOSING` |
| `CLOSING` | `CLOSE` | `DEAD` |

Все остальные переходы (включая любые переходы из `DEAD`) возвращают ошибку
`tunnel: invalid transition`.

---

## 5. Форматы payload (`internal/protocol/messages.go`)

### `TunnelBuildPayload` (`0x0C`)
Поля JSON: `tunnel_id`, `path` (`[]ContactWire`), `hop_index`, `max_hops`,
`expires_at_unix`, `init_node_id`, `init_contact` (`ContactWire`),
`e2e_pub`, `e2e_nonce`.

Каждый промежуточный узел валидирует маршрут, регистрирует туннель,
инкрементирует `hop_index` и пересылает `TUNNEL_BUILD` следующему хопу.
Только после получения `TUNNEL_BUILD_OK` от следующего хопа узел переводит
туннель в `ACTIVE` и отвечает `TUNNEL_BUILD_OK` предыдущему хопу; при сбое —
`TUNNEL_BUILD_FAIL`.

### `TunnelDataPayload` (`0x0F`)
Поля JSON: `tunnel_id`, `seq`, `kind`, `dir`, `ciphertext`, `nonce`.

- Направление (`dir`): `TunnelDirForward = 0x01` (от инициатора к получателю),
  `TunnelDirBackward = 0x02` (от получателя к инициатору).
- Тип полезной нагрузки (`kind`):
  - `TunnelKindApp = 0x01` — прикладное сообщение / ACK;
  - `TunnelKindHandshake = 0x02` — сквозной E2E-handshake поверх `TunnelConn`;
  - `TunnelKindRaw = 0x03` — произвольный payload (сырой тест ретрансляции);
  - `TunnelKindFile = 0x04` — передача файлов поверх E2E-туннеля (`FileEnvelope`, кадры `0x14–0x17`, этап 7; см. `docs/Protocol.md` §6.3.13 и `internal/node/file.go`).

Ретрансляторы пересылают `TUNNEL_DATA` строго по зафиксированному `Path`
(в обратном направлении `relay_0` отправляет кадр на `Route.InitiatorContact`).
Прямой обходной отправки получателю нет (`DirectFallback` всегда `false`).

### `AppMessagePayload` (`0x12`) и `AppAckPayload` (`0x13`)
- `AppMessagePayload`: `message_id` (`[16]byte`), `from_node_id`, `to_node_id`,
  `tunnel_id`, `seq`, `ciphertext`, `nonce`, `sent_at_ms`.
- `AppAckPayload`: `message_id`, `delivered_at_ms`.

---

## 6. Сквозная E2E-защита поверх туннеля (`internal/tunnel/e2e.go`, `tunnel_conn.go`)

- Поверх активного туннеля создаётся логический канал `TunnelConn`,
  инкапсулирующий кадры `TUNNEL_DATA` с `kind = TunnelKindHandshake`.
- Инициатор и получатель выполняют взаимно аутентифицированный
  `security.ClientHandshake` / `security.ServerHandshake` (Ed25519 + X25519 +
  HKDF-SHA-256 + AES-256-GCM).
- После установления E2E-сессии прикладные сообщения шифруются с раздельными
  ключами направлений (`DirectionI2R` для `Forward`, `DirectionR2I` для
  `Backward`).
- Промежуточные ретрансляторы видят только служебный заголовок `TunnelDataPayload`
  и `ciphertext`, но не открытый прикладной текст.
- Получатель дедуплицирует входящие сообщения по `message_id` (`DedupCache`) и
  отправляет `AppAckPayload` обратно по тому же туннелю.

---

## 7. Выбор ретрансляторов, пул и восстановление

- **Выбор кандидатов (`internal/tunnel/selector.go`, `profile.go`, `store.go`):**
  поддерживаются режимы `random` (`RandomSelector`) и `rating`
  (`RatingSelector`, использует EMA задержки/успешности и историю отказов).
  Причины отклонения кандидатов (`initiator`, `destination`, `duplicate`,
  `inactive`, `subnet_clash`, `low_score`) фиксируются в `SelectorLog` и при
  `tunnel_experiment=true` записываются в `results/5/selector-log.jsonl`.
- **Пул туннелей (`EnsurePool`, `ActiveFromPool`, `StandbyFromPool`):**
  поддерживает до `tunnel_pool_size` (по умолчанию 3) активных/резервных
  туннелей.
- **Восстановление (`internal/node/app.go`, `internal/transport/hop_error.go`):**
  при отказе промежуточного хопа узел перед ним фиксирует `OnHopFailure`,
  переводит туннель в `DEGRADED` и возвращает `ERROR` с `failed_node_id`.
  Инициатор сначала пробует переключиться на резервный туннель из пула
  (`Switched = true`); если резервных нет — автоматически строит новый маршрут
  через `BuildTunnelExcluding` с исключением отказавшего узла
  (`Recovered = true`).

---

## 8. Параметры конфигурации (`internal/config/config.go`)

| Параметр JSON | Переменная окружения | По умолчанию |
|---|---|---:|
| `tunnel_min_relays` | `SETI_TUNNEL_MIN_RELAYS` | `3` |
| `tunnel_max_hops` | `SETI_TUNNEL_MAX_HOPS` | `5` |
| `tunnel_ttl_seconds` | `SETI_TUNNEL_TTL_SECONDS` | `120` |
| `tunnel_ack_timeout_ms` | `SETI_TUNNEL_ACK_TIMEOUT_MS` | `3000` |
| `tunnel_relay_rating_enabled` | `SETI_TUNNEL_RELAY_RATING_ENABLED` | `false` |
| `tunnel_subnet_diversity` | `SETI_TUNNEL_SUBNET_DIVERSITY` | `false` |
| `tunnel_pool_size` | `SETI_TUNNEL_POOL_SIZE` | `3` |
| `tunnel_degrade_threshold` | `SETI_TUNNEL_DEGRADE_THRESHOLD` | `2` |
| `results_dir` | `SETI_RESULTS_DIR` | `"results"` |
| `tunnel_experiment` | `SETI_TUNNEL_EXPERIMENT` | `false` |
