# Спецификация протокола seti-p2p

## 1. Назначение

Настоящий документ фиксирует формат кадра, набор типов сообщений, схемы
payload, правила формирования `NodeID`, устройство таблицы маршрутизации
Kademlia, алгоритм итеративного поиска узлов, хранение подписанных
записей DHT, защищённый канал (AKE + AES-256-GCM), туннельные кадры
версии 1, передачу файлов поверх E2E-туннеля (`0x14–0x17`) и контрмеры
Sybil/Eclipse (`SetMaxPerSubnet`, `LookupDisjointPaths`), реализованные в
проекте `seti-p2p` на этапах 1–7. Детальная спецификация туннельного
протокола вынесена в `docs/Tunnel protocol.md`.

Документ является **спецификацией реализации**: любое расхождение между
этим текстом и кодом считается дефектом. Ссылки на модули даются явно:
`internal/protocol/frame.go`, `internal/protocol/messages.go` и т. д.

---

## 2. Термины

| Термин | Определение |
|---|---|
| **Узел** | Независимый логический экземпляр `bin/node` со своим `NodeID`, TCP-портом, каталогом состояния, таблицей маршрутизации и журналом |
| **Underlay-сеть** | Реальная IP-достижимость между процессами или контейнерами |
| **Bootstrap-узел** | Узел, чей адрес заранее известен новому участнику и используется только для первоначального входа в overlay |
| **DHT-overlay** | Логический граф контактов, хранящихся в таблицах маршрутизации узлов |
| **Контакт** | Проверяемая информация о другом узле: `NodeID`, публичный ключ, адрес и локальные метаданные наблюдения |
| **k-bucket** | Ограниченный по ёмкости список контактов заданного диапазона XOR-расстояний |
| **Lookup** | Итеративный поиск узлов, ближайших к целевому `NodeID`, через DHT RPC |
| **RPC** | Запрос прикладного протокола и соответствующий ему ответ, связанные полем `request_id` |
| **NodeRecord** | Подписанная адресная запись владельца `NodeID`, хранящаяся в DHT (см. `docs/Node record.md`) |
| **STORE** | Операция публикации `NodeRecord` на `R = 3` ближайших к ключу по XOR узлах |
| **FIND_VALUE** | Операция поиска `NodeRecord` по DHT-ключу |
| **LocalStored** | Флаг того, что владелец положил запись в свой `store` локально; не считается репликой, если владелец не в тройке ближайших по XOR |
| **AKE** | Аутентифицированный обмен ключами: Ed25519 + X25519 + HKDF-SHA-256 |
| **SecureConn** | Защищённое TCP-соединение: AES-256-GCM поверх AKE |

В общей loopback/Docker bridge-сети все узлы IP-достижимы друг для друга.
В этом случае схемы `star`, `ring`, `tree`, `multi-seed` являются
**схемами начального подключения**, а не физическими топологиями.

---

## 3. Транспорт

### 3.1. Основной транспорт

Основной транспорт — **TCP**. UDP не используется.

Клиент использует **одно TCP-соединение на один RPC**: открывает
соединение, выполняет `AKE`, отправляет один кадр-запрос, дожидается
одного кадра-ответа и закрывает соединение. Это упрощает освобождение
ресурсов и корреляцию запроса и ответа.

**Сервер** принимает соединение, выполняет `AKE`, затем читает кадры
в цикле и способен обработать несколько RPC в одном соединении.

С этапа 4 **любой** межузловой RPC проходит через `AKE` + `SecureConn`.
Открытого режима нет: `Config.Validate` отвергает
`security_enabled=false`.

**DoS-устойчивость AKE.** До `security.ServerHandshake` сервер ставит
`conn.SetDeadline(now + connect_timeout_ms)` и снимает его после
успешного handshake. Молчащее TCP-соединение отваливается по
таймауту, не занимая горутину в `io.ReadFull`. На клиенте
`RPCClient.Call` оборачивает `ClientHandshake` в
`context.WithTimeout(ctx, connect_timeout_ms)`. Покрыто
`TestServerHandshakeTimeout`.

Реализация: `internal/transport/conn.go`, `internal/transport/client.go`,
`internal/security/`, `internal/node/node.go` (`handleConn`).

### 3.2. Таймауты

Все таймауты задаются конфигурацией (см. §11) в миллисекундах:

| Параметр | Смысл | Значение по умолчанию |
|---|---|---:|
| `connect_timeout_ms` | установление TCP и AKE | 3000 |
| `read_timeout_ms` | ожидание кадра при RPC | 5000 |
| `ping_timeout_ms` | ожидание `PONG` | 5000 |
| `write_timeout_ms` | запись кадра | 5000 |

Каждое чтение кадра выполняется с `SetReadDeadline`, каждая запись —
с `SetWriteDeadline`. Бесконечное ожидание запрещено.

В `RPCClient.Call` (`internal/transport/client.go`, E1-3) дедлайны
`Dial`, `Handshake`, `WriteFrame` и `ReadFrame` дополнительно
ограничиваются оставшимся временем `ctx.Deadline()` через
`remainingTimeout(ctx, fallback)` — короткий контекст (например,
`ping_timeout_ms`) реально ограничивает ожидание ответа, не дожидаясь
более длинного `read_timeout_ms`. Покрыто
`TestRPCCallRespectsShortContextDeadline`.

### 3.3. Ограничения

Реализация **не предполагает**, что один вызов `read()` возвращает
ровно один кадр, и **не предполагает**, что один `write()` соответствует
одному чтению у получателя. Для чтения используется `io.ReadFull` до
получения всего заголовка и всего payload.

### 3.4. Учёт соединений и корректная остановка

Каждое входящее соединение регистрируется в `Node.conns`
(`map[net.Conn]struct{}`) и учитывается в `Node.connWG`
(`sync.WaitGroup`). Фоновые горутины (`republishLoop`, `expireLoop`)
учитываются в `Node.bgWG` (`sync.WaitGroup`).

`Stop()`:

1. вызывает `cancel()` на `baseCtx` (отмена контекста закрывает
   listener и соединения через `watchCtx`, останавливает фоновые
   горутины);
2. закрывает listener;
3. вызывает `bgWG.Wait()` — дожидается завершения `republishLoop` и
   `expireLoop`;
4. вызывает `closeConns()` — закрывает все активные соединения;
5. ждёт `connWG` — завершения всех `handleConn`;
6. вызывает `SaveToDisk()` — сохраняет **итоговое** состояние
   хранилища.

Такой порядок гарантирует, что снимок хранилища содержит последние
изменения от фоновых публикаций. Покрыто `TestStopSavesFinalStoreState`.

Отмена контекста без `Stop()` также закрывает listener и соединения
через `watchCtx`, но **не** вызывает `SaveToDisk()`. Для штатного
завершения используется `Stop()`.

Проверяется `TestStopClosesActiveConnections`,
`TestStopWaitsForHandlers`, `TestStopClosesManyActiveConnections`,
`TestStopDuringActiveHandler`, `TestStartCancelClosesListener`,
`TestStartCancelClosesActiveConnections`, `TestStopCancelsContext`,
`TestHandleConnClosesOnWriteError`, `TestStopSavesFinalStoreState`.

---

## 4. Формат кадра

### 4.1. Заголовок

Все многобайтные целые числа кодируются в **сетевом порядке байтов**
(big-endian). Размер заголовка фиксирован: **24 байта**.

| Смещение | Поле | Размер | Тип | Описание |
|---:|---|---:|---|---|
| 0 | `version` | 1 байт | uint8 | Версия протокола. Для версии 1 — `0x01` |
| 1 | `type` | 1 байт | uint8 | Тип сообщения из §5 |
| 2 | `flags` | 2 байта | uint16 | Признаки. На этапах 1–5 всегда `0` |
| 4 | `request_id` | 16 байт | bytes | Идентификатор RPC; генерируется `crypto/rand` |
| 20 | `payload_length` | 4 байта | uint32 | Длина payload в байтах, от 0 до `MAX_FRAME_PAYLOAD` |
| 24 | `payload` | переменно | bytes | Сериализованные данные сообщения либо ciphertext |

Реализация: `internal/protocol/frame.go`.

### 4.2. Ограничения

- `MAX_FRAME_PAYLOAD = 65536` байт (значение константы).
- Значение `payload_length` проверяется **до** выделения буфера под
  payload. При превышении `MAX_FRAME_PAYLOAD` кадр отклоняется с
  ошибкой, соединение закрывается.
- Значение `version` должно совпадать с `PROTOCOL_VERSION` узла.
  Иначе кадр отклоняется с `ErrBadVersion`.
- Поле `flags` на этапах 1–5 не интерпретируется; зарезервировано
  под признаки ответа, ошибки и фрагментации (передача файлов, этап 7).

### 4.3. Корреляция RPC

`request_id` генерируется на стороне инициатора криптографически
стойким генератором (`crypto/rand`). Ответ **обязан** содержать то же
значение `request_id`. Ответ с иным значением не принимается как ответ
на ожидающий запрос и приводит к ошибке `unexpected request_id in response`.

Реализация: `internal/protocol/codec.go`, `internal/transport/client.go`.

### 4.4. Обработка некорректных кадров

Узел закрывает входящее TCP-соединение после фиксации одного из нарушений:

- `version` не совпадает с ожидаемой;
- `payload_length > MAX_FRAME_PAYLOAD`;
- разрыв TCP до получения полного заголовка или payload;
- невозможность декодировать payload согласно схеме типа;
- `payload` не соответствует схеме указанного типа;
- запрос с типом, для которого нет обработчика.

**При возможности** узел перед закрытием отправляет `ERROR` с тем же
`request_id` через `SecureConn`. Отправка `ERROR` не производится, если
заголовок не может быть достоверно разобран или соединение уже
разорвано. Ошибки `AKE` приводят к закрытию соединения без `ERROR`.

Код и сообщение ошибки не содержат стек вызовов, путей к файлам и
закрытых ключей.

---

## 5. Типы сообщений

| Код | Имя | Направление | Назначение |
|---:|---|---|---|
| `0x01` | `PING` | запрос | Проверка доступности и объявление контакта отправителя |
| `0x02` | `PONG` | ответ | Подтверждение доступности узла |
| `0x03` | `FIND_NODE_REQUEST` | запрос | Поиск контактов, ближайших к `target_node_id` |
| `0x04` | `FIND_NODE_RESPONSE` | ответ | Список ближайших известных контактов |
| `0x05` | `STORE_REQUEST` | запрос | Публикация `NodeRecord` на узле-хранителе |
| `0x06` | `STORE_RESPONSE` | ответ | Подтверждение или отклонение записи |
| `0x07` | `FIND_VALUE_REQUEST` | запрос | Поиск `NodeRecord` по DHT-ключу |
| `0x08` | `FIND_VALUE_RESPONSE` | ответ | Найденная запись либо ближайшие контакты |
| `0x09` | `AKE_INIT` | клиент → сервер | Первое сообщение AKE |
| `0x0A` | `AKE_RESP` | сервер → клиент | Ответ AKE с подписью транскрипта |
| `0x0B` | `AKEFIN` | клиент → сервер | Подпись клиента над транскриптом |
| `0x0C` | `TUNNEL_BUILD` | инициатор → хопы | Построение туннельного маршрута (этап 5) |
| `0x0D` | `TUNNEL_BUILD_OK` | хопы → инициатор | Подтверждение включения ретранслятора/получателя |
| `0x0E` | `TUNNEL_BUILD_FAIL` | хоп → предыдущий | Отказ включения в маршрут |
| `0x0F` | `TUNNEL_DATA` | двунаправленный | Передача зашифрованных данных/handshake по туннелю |
| `0x10` | `TUNNEL_ACK` | получатель → инициатор | Подтверждение туннельного кадра |
| `0x11` | `TUNNEL_CLOSE` | инициатор → хопы | Закрытие туннеля |
| `0x12` | `APP_MESSAGE` | инициатор → получатель | Прикладное сообщение поверх E2E-туннеля |
| `0x13` | `APP_ACK` | получатель → инициатор | Подтверждение доставки прикладного сообщения |
| `0x14` | `APP_FILE_META` (`TypeAppFileMeta`) | инициатор → получатель | Метаданные передачи файла (`FileMetaPayload`, этап 7) |
| `0x15` | `APP_FILE_CHUNK` (`TypeAppFileChunk`) | инициатор → получатель | Номерной блок файла с `chunk_sha256` (`FileChunkPayload`, этап 7) |
| `0x16` | `APP_FILE_ACK` (`TypeAppFileAck`) | получатель → инициатор | Подтверждение метаданных/блока/сборки файла (`FileAckPayload`, этап 7) |
| `0x17` | `APP_FILE_COMPLETE` (`TypeAppFileComplete`) | получатель → инициатор | Завершение передачи и подтверждение итогового `SHA-256` (`FileAckPayload`, этап 7) |
| `0x7F` | `ERROR` | ответ/уведомление | Ошибка протокола/обработки (опционально `failed_node_id`) |

Коды `0x18–0x3F` резервируются для последующих расширений. Подробные схемы
кадров `0x0C–0x13` и `TunnelKindFile = 0x04` описаны в
`docs/Tunnel protocol.md`; схемы `0x14–0x17` (`FileEnvelope`) приведены в
§6.3.13. Изменение существующих кодов в версии 1 не допускается; получатель
обязан отклонить неизвестный тип как ошибку протокола.

Реализация: `internal/protocol/frame.go`.

---

## 6. Сериализация payload

### 6.1. Формат

Payload сериализуется в **JSON** (RFC 8259) средствами стандартной
библиотеки `encoding/json`. Схема полей задаётся структурами Go и
тегами `json:"..."` в `internal/protocol/messages.go`.

Обоснование выбора JSON приведено в `docs/Serialization comparison.md`:
удобство отладки, строгая валидация через `DisallowUnknownFields` +
`dec.More()`, отсутствие внешних зависимостей. Сравнение с
MessagePack и CBOR выполнено в том же документе с числами
(`results/1/serialization-*.txt`).

### 6.2. Строгость декодирования

Все декодеры сообщений вызывают `decodeStrict`, который:

- отклоняет неизвестные поля (`DisallowUnknownFields`);
- отклоняет данные после закрытия JSON-объекта (`dec.More()`);
- отклоняет пустой payload.

`DisallowUnknownFields` применяется и к вложенным структурам, включая
`NodeRecord` внутри `STORE_REQUEST`. Любое лишнее поле в записи
отклоняет весь запрос.

Реализация: `internal/protocol/messages.go`, функция `decodeStrict`.

### 6.3. Схемы payload

#### 6.3.1. `PING`

```json
{
  "sender": {
    "node_id": "<hex/base64>",
    "identity_algorithm": "ed25519",
    "identity_public_key": "<DER SPKI>",
    "host": "127.0.0.1",
    "port": 9102
  },
  "timestamp_ms": 1730000000000
}
```

Поле `sender` — контакт отправителя; `timestamp_ms` — время отправки
в миллисекундах Unix. `timestamp_ms` эхом возвращается в `PONG`
и проверяется инициатором.

`host` может быть IPv4-литералом, IPv6-литералом **в скобках**
(`[::1]`) или RFC 1123 hostname. Нормализация — `netutil.ValidateHostPort`
(§7.4).

#### 6.3.2. `PONG`

```json
{
  "responder": { ... },
  "ping_timestamp_ms": 1730000000000,
  "responder_timestamp_ms": 1730000000005
}
```

`ping_timestamp_ms` копируется из запроса; `responder_timestamp_ms` —
момент формирования ответа.

#### 6.3.3. `FIND_NODE_REQUEST`

```json
{
  "sender": { ... },
  "target_node_id": "<32 байта>"
}
```

`target_node_id` — 32 байта, проверяется на стороне получателя.

#### 6.3.4. `FIND_NODE_RESPONSE`

```json
{
  "responder": { ... },
  "target_node_id": "<32 байта>",
  "contacts": [ { ... }, { ... } ]
}
```

`target_node_id` копируется из запроса; `contacts` — не более
`k_bucket_size` уникальных контактов, отсортированных по возрастанию
XOR-расстояния до цели. Контакт отправителя и локальный контакт
исключаются.

#### 6.3.5. `STORE_REQUEST`

```json
{
  "sender": { ... },
  "record": {
    "node_id": "<32 байта>",
    "identity_public_key": "<DER SPKI>",
    "addresses": ["127.0.0.1:9101", "[::1]:9101"],
    "sequence_number": 1730000000000,
    "issued_at": 1730000000,
    "expires_at": 1730000180,
    "alias": "alice",
    "signature": "<64 байта>"
  }
}
```

`record` — `NodeRecord` (см. `docs/Node record.md`). Поле `alias`
опционально. `addresses` содержит нормализованные `host:port`, где
`host` — IPv4-литерал, IPv6-литерал в скобках или RFC 1123 hostname.
Получатель проверяет `record.Validate(now, prev)` и возвращает
`Stored=true` либо `Stored=false` с текстом ошибки.

#### 6.3.6. `STORE_RESPONSE`

```json
{
  "stored": true
}
```

При отказе:

```json
{
  "stored": false,
  "error": "record rollback: seq=4 < prev=5"
}
```

#### 6.3.7. `FIND_VALUE_REQUEST`

```json
{
  "sender": { ... },
  "key": "<32 байта>"
}
```

`key` — DHT-ключ: `SHA-256("node:" || NodeID)` или
`SHA-256("alias:" || normalized)`. `key` неверной длины отклоняется
`handleFindValue` с `ERROR` на уровне кадра (`find_value key must be
32 bytes`).

#### 6.3.8. `FIND_VALUE_RESPONSE`

При находке:

```json
{
  "responder": { ... },
  "key": "<32 байта>",
  "record": { ... }
}
```

При промахе:

```json
{
  "responder": { ... },
  "key": "<32 байта>",
  "contacts": [ { ... }, { ... } ]
}
```

`record` и `contacts` взаимоисключающие: если `record` есть,
`contacts` пуст, и наоборот.

Запись в `record` **обязана** проходить `Validate(time.Now(), nil)` на
стороне инициатора (`dht.FindValue.Run`) и получателя
(`handleFindValue`). Истёкшая, с будущим `issued_at`, с плохими
адресами или ненормализованным alias запись **не принимается**:
инициатор игнорирует её, получатель заменяет на `contacts` и логирует
`dropping invalid stored record`.

#### 6.3.9. `AKE_INIT`

```json
{
  "initiator_node_id": "<32 байта>",
  "initiator_identity_pub": "<DER SPKI>",
  "initiator_ephemeral_pub": "<X25519 pub, 32 байта>",
  "initiator_nonce": "<32 байта>",
  "session_id": "<16 байт>"
}
```

Передаётся открытым JSON: содержит только публичные поля (см. §16.7).

#### 6.3.10. `AKE_RESP`

```json
{
  "responder_node_id": "<32 байта>",
  "responder_identity_pub": "<DER SPKI>",
  "responder_ephemeral_pub": "<X25519 pub, 32 байта>",
  "responder_nonce": "<32 байта>",
  "session_id": "<16 байт>",
  "signature": "<64 байта Ed25519 над транскриптом>"
}
```

#### 6.3.11. `AKEFIN`

```json
{
  "signature": "<64 байта Ed25519 над транскриптом>"
}
```

#### 6.3.12. `ERROR`

```json
{
  "code": "handler_error",
  "message": "unsupported message type 0xfe"
}
```

`code` — короткая машиночитаемая метка класса ошибки. `message` —
человекочитаемое описание длиной не более 200 байт.

#### 6.3.13. Передача файлов (`0x14–0x17`, `FileEnvelope`, этап 7)

Передача файлов выполняется поверх сквозного E2E-туннеля в кадрах
`TUNNEL_DATA` (`0x0F`) с `kind = TunnelKindFile` (`0x04`, см.
`internal/tunnel/e2e.go`). Внутри зашифрованного E2E-полезного груза
передаётся JSON-обёртка `FileEnvelope` (`internal/protocol/messages.go`):

```json
{
  "frame_type": 20,
  "meta":  { "transfer_id": "<16 байт>", "file_name": "report.bin", "file_size": 65536, "chunk_size": 32768, "total_chunks": 2, "sha256_hex": "<64 hex>" },
  "chunk": { "transfer_id": "<16 байт>", "chunk_index": 0, "data": "<base64>", "chunk_sha256": "<64 hex>" },
  "ack":   { "transfer_id": "<16 байт>", "chunk_index": 0, "ok": true, "complete": false, "sha256_ok": false, "error": "" }
}
```

- `frame_type` принимает значения `TypeAppFileMeta` (`0x14`),
  `TypeAppFileChunk` (`0x15`), `TypeAppFileAck` (`0x16`),
  `TypeAppFileComplete` (`0x17`). В одном `FileEnvelope` заполняется
  только одно из полей `meta` (`FileMetaPayload`), `chunk`
  (`FileChunkPayload`) или `ack` (`FileAckPayload`).
- Размер блока по умолчанию `file_chunk_bytes = 32768` (32 КиБ): после
  base64-кодирования (`~43.7` КиБ), JSON-обёртки `FileEnvelope`,
  E2E AES-256-GCM и обёртки `TunnelDataPayload` размер кадра гарантированно
  укладывается в `MAX_FRAME_PAYLOAD = 65536`.
- На приёмной стороне имя файла проходит санитизацию (`SanitizeFileName`),
  запись выполняется строго внутри `FileReceiveDir()`, проверяются
  поблочный `chunk_sha256` и итоговый `sha256_hex`, выполняется
  дедупликация `chunk_index`, а незавершённые `.part`-файлы удаляются при
  ошибке или по истечении `file_timeout_ms`.

Реализация: `internal/protocol/frame.go`, `internal/protocol/messages.go`,
`internal/tunnel/e2e.go`, `internal/node/file.go`.

---

## 7. Идентичность узла

### 7.1. Долговременная пара ключей

Каждый узел при первом запуске создаёт долговременную пару
**Ed25519**. Закрытый ключ сохраняется в `state_dir` узла в формате
PEM (`PRIVATE KEY`), публичный — рядом (`PUBLIC KEY`).

Требования:

- закрытый ключ не передаётся по сети и не включается в образ контейнера;
- при повторном запуске из того же `state_dir` узел использует ту же пару;
- разные узлы в эксперименте используют разные пары.

Реализация: `internal/identity/identity.go`, функции `LoadOrCreate`,
`save`, `load`.

### 7.2. Вычисление `NodeID`

`NodeID` — 256-битный идентификатор:

```
NodeID = SHA-256(canonical_encode(identity_public_key))
```

`canonical_encode` — детерминированное представление публичного ключа.
В реализации используется **DER SubjectPublicKeyInfo**, то есть результат
`x509.MarshalPKIXPublicKey(pub)`.

Реализация: `internal/identity/identity.go`, функции
`CanonicalPublicKey`, `NodeIDFromPublicKey`, `VerifyNodeID`.

### 7.3. Сверка публичного ключа при загрузке

При загрузке `identity.key` (PKCS#8) и `identity.pub` (SPKI)
`identity.load` вычисляет `derived := priv.Public().(ed25519.PublicKey)`
и сравнивает с загруженным `pub` через `bytes.Equal`. При несовпадении —
ошибка `identity: public key does not match private key`; `LoadOrCreate`
возвращает ошибку, `node.New` падает, `main.go` завершается.

`LoadOrCreate` различает три случая:

- оба файла есть — `load`;
- только один есть — ошибка `identity.key exists but identity.pub missing`
  или наоборот;
- оба отсутствуют — генерация новой пары.

Покрыто `TestIdentityLoadRejectsMismatchedKeys`,
`TestIdentityLoadAcceptsMatchingKeys`,
`TestIdentityLoadRejectsMissingPub`,
`TestIdentityLoadRejectsMissingPriv`,
`TestNodeNewFailsOnMismatchedIdentity`.

### 7.4. Проверка контакта

Полученный по сети контакт считается структурно допустимым только при
выполнении всех условий:

- `node_id` имеет длину 32 байта;
- `identity_algorithm` равен `"ed25519"`;
- `identity_public_key` корректно парсится как DER SPKI;
- `SHA-256(canonical_encode(public_key))` совпадает с `node_id`;
- `host` не пуст, `port` не равен нулю.

`host` нормализуется через `netutil.ValidateHostPort`:

- IPv4-литерал → каноническая форма `net.IP.To4().String()`
  (убирает ведущие нули; `127.000.000.001` отклоняется как
  «почти IPv4», а не как hostname);
- IPv6-литерал **в скобках** → каноническая форма RFC 5952 в скобках
  (`[0:0:0:0:0:0:0:1]` → `[::1]`); unbracketed IPv6 (`::1:9101`)
  отклоняется;
- hostname → lowercase по RFC 1123.

Реализация: `internal/netutil/addr.go` (`ValidateHostPort`),
`internal/routing/contact.go` (`FromWire`).

Покрыто 9 `TestFromWire*` (accept valid, bad DER, NodeID mismatch,
mismatched key+NodeID, short/long NodeID, bad algorithm, empty host,
zero port), а также `tests/unit/netutil_test.go`
(`TestValidateHostPort*`).

После проверки `FromWire` устанавливает `LastSeenMs = now`
(локальное время приёма). `LastVerifiedMs` остаётся нулевым до
первого успешного `PONG`.

### 7.5. Ограничения модели идентичности

С этапа 4 межузловой канал защищён AKE (`internal/security/`):
обе стороны доказывают владение Ed25519-ключом, из которого
детерминированно выведен `NodeID`, и выводят общие ключи AES-256-GCM
(см. §16.7). Открытый `ContactWire` внутри payload после `AKEFIN`
защищён AEAD.

Ограничения модели (анонимность, неограниченная Sybil, сокрытие
таймингов, компрометация identity-ключа) описаны в
`docs/Threat model.md` и §16.7.7.

### 7.6. Подпись `NodeRecord`

`NodeRecord` подписывается тем же долговременным Ed25519-ключом,
что и `NodeID`. Это гарантирует, что запись с данным `NodeID` может
создать только владелец соответствующего приватного ключа.

`Verify()` проверяет:

1. `len(NodeID) == 32`;
2. `identity.ParsePublicKeyDER(IdentityPublicKey)`;
3. `identity.VerifyNodeID(NodeID, pub)` — то есть
   `SHA-256(canonical_encode(pub)) == NodeID`;
4. `len(Signature) == 64`;
5. `ed25519.Verify(pub, CanonicalBytes(), Signature)`.

`Validate(now, prev)` дополнительно проверяет TTL, адреса
(через `netutil.ValidateHostPort`), нормализацию alias и монотонность
`sequence_number`. Подробности канонического представления и
жизненного цикла записи см. `docs/Node record.md`.

---

## 8. Контакт

### 8.1. Поля в сети

Контакт передаётся как `ContactWire` (`internal/protocol/messages.go`):

| Поле | Тип | Описание |
|---|---|---|
| `node_id` | `[]byte`, 32 байта | `NodeID` владельца |
| `identity_algorithm` | string | Всегда `"ed25519"` |
| `identity_public_key` | `[]byte` | DER SPKI публичного ключа |
| `host` | string | IPv4-литерал, IPv6-литерал в скобках (`[::1]`) или RFC 1123 hostname |
| `port` | uint16 | TCP-порт |

### 8.2. Локальные поля

Внутренний контакт `routing.Contact` дополнительно содержит поля, которые
**не передаются по сети** и заполняются локально:

| Поле | Тип | Описание |
|---|---|---|
| `last_seen_ms` | uint64 | Локальное время последнего наблюдения контакта |
| `last_verified_ms` | uint64 | Локальное время последнего успешного `PONG` от контакта |

`LastSeenMs` устанавливается в `FromWire` в момент приёма контакта.
`LastVerifiedMs` обновляется в `node.observeAsync`/`observeSync` после
успешного `PONG` через `Contact.MarkVerified()` и
`RoutingTable.TouchVerified`.

Узел **никогда** не доверяет значениям `last_seen_ms` из сети.

### 8.3. Дубликаты и конфликты

- Один `NodeID` присутствует в таблице маршрутизации не более одного раза.
- Контакт с тем же `NodeID`, но иным `identity_public_key`, отклоняется
  как нарушение идентичности.
- Контакт с тем же `NodeID` и иным `host:port` обновляется только после
  успешной проверки доступности (см. §10.4).

---

## 9. XOR-метрика

### 9.1. Формула

Для двух 32-байтовых `NodeID` `a` и `b`:

```
xor_distance(a, b) = integer_from_big_endian(a XOR b)
```

Расстояние — беззнаковое 256-битное число. Сравнение — числовое
(`math/big.Int.Cmp`).

Реализация: `internal/routing/distance.go`, функция `XorDistance`.

### 9.2. Индекс bucket

Индекс bucket для контакта `c` относительно локального узла `l`:

```
idx = 256 - bit_length(xor_distance(l, c))
```

где `bit_length(0) = 0`. Тогда `idx ∈ [0, 255]`. Если `xor_distance = 0`,
контакт считается локальным и не добавляется в таблицу.

Реализация: `internal/routing/table.go`, функция `bucketIndexLocked`.

---

## 10. Таблица маршрутизации

### 10.1. Структура

Таблица маршрутизации (`RoutingTable`) состоит из **256 фиксированных
bucket** по индексу старшего установленного бита XOR-расстояния.
Каждый bucket имеет ёмкость `k_bucket_size` контактов.

Реализация: `internal/routing/table.go`, `internal/routing/bucket.go`.

### 10.2. Порядок контактов

Внутри bucket контакты упорядочены по времени последнего наблюдения:

- `contacts[0]` — наименее недавно подтверждённый (**LRU**);
- `contacts[n-1]` — самый свежий.

При вытеснении LRU-контакт удаляется через `copy` со сдвигом влево,
новый контакт записывается в освободившийся последний слот
(`Bucket.ReplaceLRU`). Это гарантирует отсутствие пересечения срезов
и сохраняет длину bucket.

### 10.3. Потокобезопасность

`RoutingTable` защищена `sync.Mutex`. Все публичные методы
(`Observe`, `Promote`, `ReplaceIfDead`, `TouchVerified`, `Nearest`,
`Snapshot`, `TotalContacts`) захватывают мьютекс на время работы.
Внутренняя реализация `observeLocked` используется внутри уже
захваченного мьютекса, чтобы избежать двойного захвата.

Это позволяет вызывать `Observe` из `node.observeAsync`/`observeSync`
параллельно из `handlePing`, `handleFindNode`, `handleStore`,
`handleFindValue` и `node.Lookup` / `node.Get` без гонок.

### 10.4. Операция `Observe` и `TouchOrUpdate`

При получении корректного кадра от удалённого узла либо корректного
`PONG` вызывается `node.observeAsync(sender)` (из обработчиков входящих
RPC) либо `node.observeSync(sender)` (из `ObserveContact` в тестах).
Оба вызывают `RoutingTable.Observe(c)`.

`RoutingTable.Observe` возвращает `(checkLRU, lru, addressChanged,
oldContact, err)`. Внутри используется `Bucket.TouchOrUpdate(c)`:

1. Если `NodeID` уже есть в bucket:
   - `oldSnapshot` = копия контакта до перезаписи `Host/Port`;
   - `updated = oldSnapshot.Host != c.Host || oldSnapshot.Port != c.Port`;
   - если `updated`, `Host/Port` в bucket заменяются на новые;
   - контакт перемещается в конец (Touch);
   - возвращается `(updated, oldSnapshot, found=true)`.
2. Если `NodeID` нет и bucket не заполнен — контакт добавляется в конец,
   `checkLRU=false`.
3. Если `NodeID` нет и bucket заполнен — возвращается
   `checkLRU=true`, `lru` (первый контакт bucket).

**Обработка `checkLRU` и `addressChanged`:**

- `observeAsync` при `checkLRU=true` или `addressChanged=true` берёт
  слот в `lruCheckSem` (см. §10.5); при успешном захвате запускает
  горутину, которая вызывает `doMaintain(...)` и отпускает слот; при
  занятом семафоре возвращается без проверки и без создания горутины.
- `observeSync` при тех же условиях вызывает `doMaintain(...)`
  синхронно, без семафора (для детерминизма тестов).

`doMaintain`:

- при `addressChanged=true` → `pingContact(c)`:
  - при `PONG` — `TouchVerified(c.NodeID, ...)`, новый адрес
    остаётся;
  - иначе — `ReplaceIfDead(c.NodeID, oldContact)`, адрес
    откатывается, лог `observe: reverting address for <short> to <host:port>`;
- при `checkLRU=true` → `pingContact(lru)`:
  - при `PONG` — `Promote(lru.NodeID)`, новый контакт `c` не
    добавляется;
  - иначе — `ReplaceIfDead(lru.NodeID, c)`.

**`node.observeAsync` / `observeSync` — единственная точка** обновления
таблицы. Модули `dht.Lookup` и `dht.FindValue` не имеют доступа к
`RoutingTable`.

Реализация: `internal/routing/table.go`, `internal/routing/bucket.go`,
`internal/node/node.go` (`observeAsync`, `observeSync`, `doMaintain`).

Покрыто `TestObserveUpdatesContactAddress`,
`TestObserveKeepsOldAddressIfNewUnreachable`,
`TestNodeObserveUpdatesAddressAfterPing`,
`TestNodeObserveKeepsOldAddressIfNewUnreachable`,
`TestObservePromotesAliveLRU`, `TestObserveReplacesDeadLRU`,
`TestObserveTouchDoesNotPing`,
`TestObserveAddToNonFullBucketDoesNotPing`.

### 10.5. Ограничение фоновых LRU-проверок

`observeAsync` (вызывается из `handlePing`, `handleFindNode`,
`handleStore`, `handleFindValue`, `bootstrapPing`, `node.Lookup`,
`node.Get`) при `checkLRU=true` или `addressChanged=true` **берёт
слот в `lruCheckSem` до создания горутины** (буферизованный канал
ёмкости `MaxBackgroundLRUChecks=4`):

- если слот свободен — увеличивает `lruChecksInFlight` (atomic),
  запускает `go func() { defer <-lruCheckSem; defer atomic--;
  doMaintain(...) }()`;
- если семафор занят — возвращается без проверки и **без создания
  горутины**: LRU сохраняется, новый контакт `c` не добавляется,
  `addressChanged` не применяется.

Это соответствует Kademlia: при переполненном bucket и занятых
проверках новый контакт отбрасывается, а при флуде `PING` горутины
не создаются. Счётчик `lruChecksInFlight` доступен через
`Node.LRUChecksInFlight()` для тестов.

`observeSync` (используется `ObserveContact` в тестах) вызывает
`doMaintain` без семафора, синхронно.

Покрыто `TestPingDoesNotBlockOnLRUCheck` (PING < 200 мс при мёртвом LRU),
`TestBackgroundLRUCheckLimited` (`maxInFlight ≤ 4`),
`TestObservePromotesAliveLRUAsync`, `TestObserveReplacesDeadLRUAsync`.

**Оговорка:** `TestBackgroundLRUCheckLimited` использует «немой»
TCP-listener и синтетический контакт (`NodeID` от `b`, порт от
listener'а), чтобы `pingContact` не завершался мгновенно. Это
тестовая конструкция для проверки семафора, а не сценарий рабочей
сети. Остальные тесты E2-4 используют реальные узлы.

### 10.6. Правила, которые запрещены

- Вытеснение живого контакта без проверки только потому, что новый
  контакт имеет меньшее расстояние до локального узла.
- Добавление в таблицу двух контактов с одним и тем же `NodeID`.
- Добавление в таблицу контакта с локальным `NodeID`.
- Обновление `Host/Port` контакта без подтверждения по `PING`
  (E2-7: при неудачном `pingContact` адрес откатывается на старый).

### 10.7. Квота подсети в k-bucket (`SetMaxPerSubnet`, этап 7)

Для снижения риска Sybil-захвата k-bucket из одной подсети `RoutingTable`
поддерживает опциональную квоту `sybil_max_per_subnet`, задаваемую методом
`SetMaxPerSubnet(n int)` (`0` — выключено):

- `SubnetOfHost(host string)` определяет ключ подсети: `/24` для IPv4,
  `/48` (первые 3 хекстета) для IPv6 или нормализованный hostname.
- В `observeLocked` (при добавлении нового контакта в неполный bucket) и в
  `ReplaceIfDead` (при замене мёртвого LRU-контакта) подсчитывается число
  контактов из той же подсети в данном bucket.
- Если квота достигнута, вставка или замена отклоняется с ошибкой
  `ErrSubnetQuotaExceeded`, и атакующий не может занять более
  `sybil_max_per_subnet` слотов в bucket с одного `/24` или `/48`.

Реализация: `internal/routing/table.go`. Покрыто
`TestSybilSubnetQuotaLimitsBucketCapture`.

---

## 11. Конфигурация узла

Все параметры принимаются из JSON-конфигурации (флаг `-config`). Часть
параметров может быть переопределена переменными окружения `SETI_*`.

| Параметр | Тип | Значение по умолчанию | Смысл |
|---|---|---:|---|
| `state_dir` | string | — | Индивидуальный каталог состояния узла |
| `listen_host` | string | `0.0.0.0` | IP-адрес привязки TCP-сервера |
| `listen_port` | uint16 | — | TCP-порт узла |
| `bootstrap_peers` | `[]Contact` | `[]` | Список начальных контактов (может быть пуст у seed) |
| `node_id_bits` | int | `256` | Длина `NodeID`. Фиксировано `256` |
| `k_bucket_size` | int | `3` | Ёмкость одного k-bucket |
| `alpha` | int | `3` | Параллелизм итеративного lookup |
| `connect_timeout_ms` | int | `3000` | Таймаут установления TCP и AKE |
| `read_timeout_ms` | int | `5000` | Таймаут чтения кадра |
| `ping_timeout_ms` | int | `5000` | Таймаут `PONG` |
| `write_timeout_ms` | int | `5000` | Таймаут записи кадра |
| `max_frame_payload` | int | `65536` | Максимальный размер payload |
| `protocol_version` | uint8 | `1` | Версия протокола |
| `log_level` | string | `"INFO"` | Уровень журналирования |
| `ttl_seconds` | int | `180` | TTL записи DHT; переопубликование раз в `TTL/2` |
| `security_enabled` | bool | `true` | Защищённый канал; `false` отклоняется `Validate` |
| `security_aead` | string | `"aes-gcm"` | AEAD; других значений нет |
| `security_session_replay_lru` | int | `1024` | Размер bounded LRU `session_id`, ≥ 1 |
| `file_transfer_enabled` | bool | `true` | Передача файлов поверх E2E-туннеля (этап 7) |
| `file_chunk_bytes` | int | `32768` | Размер блока файла, `[1024, 49152]` |
| `file_max_bytes` | int64 | `10485760` | Максимальный размер файла (10 МБ) |
| `file_dir` | string | `state_dir/received-files` | Каталог сохранения принятых файлов |
| `file_timeout_ms` | int | `30000` | Таймаут сборки файла до удаления `.part` |
| `sybil_max_per_subnet` | int | `0` | Максимум контактов одной подсети в k-bucket (`0` = выкл.) |
| `lookup_disjoint_paths` | int | `1` | Число независимых путей lookup (`1..8`) |

**Валидация.** `config.Load` вызывает `applyEnv`, который возвращает
ошибку при любом нераспарсенном `SETI_*`:

- `SETI_ALPHA=abc`, `SETI_K_BUCKET_SIZE=abc`, `SETI_TTL_SECONDS=abc`,
  `SETI_WRITE_TIMEOUT_MS=abc`;
- `SETI_LISTEN_PORT=x` или `SETI_LISTEN_PORT=70000` (вне `0..65535`);
- `SETI_BOOTSTRAP_PEERS` без порта (`127.0.0.1`) или с битым портом
  (`127.0.0.1:abc`);
- `SETI_SECURITY_ENABLED=notabool`, `SETI_SECURITY_SESSION_REPLAY_LRU=abc`.

Адреса в `SETI_BOOTSTRAP_PEERS` проходят через
`netutil.ValidateHostPort`: поддерживаются IPv4, IPv6 в скобках,
RFC 1123 hostname; «почти IPv4» и мусор отклоняются.

Затем `Config.Validate()` проверяет:

- `node_id_bits == 256`;
- `k_bucket_size >= 1`;
- `alpha >= 1`;
- `connect_timeout_ms > 0`, `read_timeout_ms > 0`,
  `ping_timeout_ms > 0`, `write_timeout_ms > 0`;
- `max_frame_payload ∈ (0, 65536]`;
- `protocol_version == 1`;
- `ttl_seconds >= 2`;
- `bootstrap_peers[i].host` не пуст, `port != 0`;
- `security_enabled == true`;
- `security_aead == "aes-gcm"`;
- `security_session_replay_lru >= 1`.

Параметры `k_bucket_size`, `alpha`, `ttl_seconds`, `write_timeout_ms`,
`security_enabled`, `security_aead`, `security_session_replay_lru`
могут быть переопределены через `SETI_K_BUCKET_SIZE`, `SETI_ALPHA`,
`SETI_TTL_SECONDS`, `SETI_WRITE_TIMEOUT_MS`, `SETI_SECURITY_ENABLED`,
`SETI_SECURITY_AEAD`, `SETI_SECURITY_SESSION_REPLAY_LRU` без правки
JSON-конфигурации.

Готовые конфигурации для экспериментов генерируются скриптами
`scripts/demo.sh`, `scripts/lookup.sh`,
`scripts/bootstrap_schemes.sh`, `scripts/store_experiment.sh`
в каталоге `state-<scheme>/configs/`.

Реализация: `internal/config/config.go`.

---

## 12. Операция `PING`

### 12.1. Обработка запроса

Получив `PING` (поверх `SecureConn`), узел обязан:

1. Декодировать payload строго (§6.2).
2. Проверить структуру контакта отправителя (§7.4).
3. Обработать контакт отправителя в таблице маршрутизации через
   `observeAsync` (§10.4).
4. Сформировать `PONG` с тем же `request_id` и тем же `ping_timestamp_ms`.

Если контакт отправителя структурно некорректен (`FromWire` вернул
ошибку), узел возвращает `ERROR` и закрывает соединение (§4.4).
Покрыто `TestPingRejectsBadSenderContact`,
`TestPingRejectsBadSenderAndClosesConn`.

### 12.2. Обработка ответа

Инициатор принимает `PONG` только при выполнении условий:

- `request_id` совпадает с ожидающим;
- ответ получен до `ping_timeout_ms`;
- `DecodePong` не вернул ошибку (включая пустой payload);
- `routing.FromWire(p.Responder)` вернул валидный контакт
  (отклоняет `ContactWire{}`, пустой `Host`, `Port=0`, bad DER);
- если запрос адресован конкретному контакту — `responder.NodeID`
  совпадает с ожидаемым `c.NodeID`;
- `p.PingTimestampMs == pingTS` (эхо таймстампа запроса).

После успешного `PONG` контакт ответчика обновляется в таблице
маршрутизации, а `LastVerifiedMs` устанавливается в текущее время
через `RoutingTable.TouchVerified`.

Покрыто `TestPingContactAcceptsValidPong`,
`TestPingContactRejectsEmptyPongPayload`,
`TestPingRejectsMismatchedResponder`,
`TestPingContactRejectsZeroResponder`.

Реализация: `internal/node/node.go`, функции `handlePing`,
`pingContact`, `Ping`, `bootstrapPing`.

---

## 13. Операция `FIND_NODE`

### 13.1. Обработка запроса

Получив `FIND_NODE_REQUEST`, узел обязан:

1. Декодировать payload строго.
2. Проверить длину `target_node_id` (ровно 32 байта).
3. Проверить структуру контакта отправителя через `routing.FromWire`.
4. Обработать контакт отправителя в таблице маршрутизации через
   `observeAsync`.
5. Найти до `k_bucket_size` известных контактов, ближайших к
   `target_node_id` по XOR-метрике.
6. Исключить из ответа контакт отправителя и локальный контакт.
7. Отсортировать оставшиеся контакты по возрастанию расстояния.
8. Вернуть `FIND_NODE_RESPONSE` с тем же `request_id` и исходным
   `target_node_id`.

Ответ может быть пустым, если у узла нет подходящих контактов.
Отправка искусственно сгенерированных контактов, контактов из
центрального реестра или полного списка всех узлов запрещена.

Если контакт отправителя структурно некорректен — `ERROR` и закрытие
соединения. Покрыто `TestFindNodeRejectsBadSenderContact`.

Реализация: `internal/node/node.go`, функция `handleFindNode`.

### 13.2. Валидация ответа

Получив `FIND_NODE_RESPONSE`, инициатор обязан:

- проверить совпадение `request_id` и `target_node_id` с ожидающими;
- проверить структуру контакта ответчика и каждого возвращённого контакта;
- удалить дубликаты по `NodeID`;
- не добавлять локальный `NodeID` как удалённый;
- не доверять `last_seen_ms`, если оно вдруг пришло по сети;
- учитывать контакт ответчика как наблюдаемый только после корректного ответа.

---

## 14. Итеративный `FIND_NODE` lookup

### 14.1. Входные данные

```
lookup_node(target_node_id) -> LookupResult
```

`LookupResult` (`internal/dht/lookup.go`) содержит:

| Поле | Тип | Смысл |
|---|---|---|
| `target` | `[]byte` | Целевой `NodeID` |
| `success` | bool | `true`, если целевой `NodeID` найден среди `responded.closest(k)` |
| `closest` | `[]Contact` | До `k_bucket_size` ближайших **ответивших** контактов (`respondedClosest(k)`) |
| `rpcs` | int | Число отправленных RPC |
| `iterations` | int | Число итераций |
| `timeouts` | int | Число таймаутов |
| `responded` | int | Число контактов, ответивших на RPC |
| `duration_ms` | int64 | Длительность в миллисекундах |
| `trace` | `[]IterationTrace` | Трассировка по итерациям (`Queried`, `Discovered`, `Responded`) |
| `discovered` | `[]Contact` | **Новые** контакты из ответов (впервые добавленные в `candidateSet`). Не сериализуется в JSON (`json:"-"`). Используется `node.Lookup` для обновления `RoutingTable` через `observeAsync`. |

`IterationTrace` содержит номер итерации, список опрошенных,
обнаруженных и ответивших контактов.

### 14.2. Алгоритм

Параллелизм `ALPHA` (`alpha` в конфигурации) определяет число
одновременных запросов на итерацию. По умолчанию `ALPHA = 3`.

`candidateSet` ведёт два отображения:

- `byID` — все **обнаруженные** контакты (из ответов);
- `responded` — контакты, которые **ответили** на наш RPC.

`failed` — отдельная map в `Run`: контакт, на который RPC завершился
таймаутом или ошибкой, помечается `failed` и больше не опрашивается
в этом lookup.

1. Из таблицы маршрутизации выбираются до `k_bucket_size` ближайших
   к цели контактов — начальный набор кандидатов (`InitialCandidates`).
2. Кандидаты сортируются по возрастанию XOR-расстояния до цели.
3. На каждой итерации выбираются до `ALPHA` ещё неопрошенных и
   не-`failed` кандидатов, ближайших к цели.
4. Выбранным кандидатам параллельно отправляются `FIND_NODE_REQUEST`
   через `SecureConn`.
5. При успешном ответе `peer` помечается `responded`; контакты из
   ответа добавляются в `byID` (дубликаты по `NodeID` отбрасываются).
6. При ошибке `peer` помечается `failed`.
7. Поиск продолжается, пока `len(respondedClosest) < k` (и есть хотя бы
   один неопрошенный не-`failed` кандидат) либо существует неопрошенный
   и не-`failed` кандидат, который ближе текущего `k`-го **ответившего**
   (`respondedClosest(k)`). Это исключает преждевременную остановку,
   когда ответивших ещё меньше `k` (E2-6).
8. Поиск завершается, когда набрано `k` ответивших и дальнейший опрос не
   может улучшить список ближайших `k`, либо когда пул неопрошенных
   кандидатов исчерпан.

Условие остановки (§14.2, п. 7) **не зависит** от того, найдена ли цель
в одном из ответов. Это принципиально для `FIND_VALUE`: поиск
добирает до `k` ответивших хранителей, даже если значение уже
получено от одного из них.

**Почему `responded`, а не `discovered`.** Контакт может быть
`discovered` (пришёл в ответе), но не `responded` (мы его ещё не
опрашивали или опрос завершился ошибкой). Если считать `kClosest`
по `discovered`, неопрошенный «формально близкий» недоступный
контакт займёт слот, и поиск остановится, не опросив его.
Поэтому `hasUnqueriedCloserThan` сравнивает неопрошенных с
`worst` из `respondedClosest(k)`, а итоговый `res.Closest` —
`respondedClosest(k)`.

Покрыто `TestLookupDistinguishesDiscoveredAndResponded`,
`TestLookupDoesNotQueryFailed`,
`TestLookupStopsOnRespondedKClosest`,
`TestLookupSuccessWithDeadIntermediate`.

### 14.3. Отсутствие доступа к `RoutingTable`

`dht.Lookup` **не имеет доступа** к `RoutingTable`. Он работает с
неизменяемым снимком `InitialCandidates`, взятым из таблицы до начала
lookup. Все обнаруженные контакты возвращаются в
`LookupResult.Discovered`, а вызывающая сторона (`node.Lookup`)
обрабатывает их через `observeAsync` после `wg.Wait()`.

Это устраняет гонки при параллельных запросах внутри lookup и
сохраняет слоистость: `dht` не знает о `RoutingTable`.

### 14.4. Трассировка и логирование

Каждый lookup сопровождается записью в журнал:

```
lookup target=<hex> success=<bool> rpcs=<N> iters=<N> timeouts=<N> duration=<N>ms closest=<N>
  closest: <hex> @ <host>:<port>
  ...
```

Формат строки фиксирован. По нему работает парсер в `scripts/lookup.sh`,
который собирает CSV-серию экспериментов в
`results/2/<scheme>-lookups.csv`.

Реализация: `internal/dht/lookup.go`, `internal/node/lookup.go`,
`cmd/node/main.go`.

### 14.5. Независимые пути поиска (`LookupDisjointPaths`, этап 7)

Для смягчения Eclipse-изоляции итеративного поиска при
`lookup_disjoint_paths > 1` (`internal/dht/lookup.go`, вызывается из
`internal/node/lookup.go`):

1. Начальный набор кандидатов `InitialCandidates` (отсортированный по
   XOR-расстоянию до цели) распределяется по `paths` непересекающимся
   подмножествам по круговому принципу (`candidates[i]` → путь `i % paths`).
2. Каждый путь выполняет независимый итеративный `Lookup.Run` со своим
   подмножеством стартовых контактов.
3. Итоговый `LookupResult` объединяет результаты всех путей:
   - `merged.Success` вычисляется как логическое `OR` по всем путям;
   - `merged.Closest` и `merged.Discovered` дедуплицируются по `NodeID` и
     сортируются по XOR-расстоянию (до `k` ближайших);
   - счётчики `RPCs`, `Timeouts`, `Responded` суммируются, `Iterations`
     берётся как максимум.

Покрыто `TestDisjointLookupPathsMitigatesEclipse`.

---

## 15. Bootstrap

### 15.1. Первый узел (seed)

Seed-узел запускается с пустым `bootstrap_peers`. Это **единственный
случай**, когда отсутствие bootstrap-контакта не является ошибкой
конфигурации. Его таблица маршрутизации изначально пуста.

### 15.2. Присоединение нового узла

Новый узел с непустым `bootstrap_peers` обязан выполнить:

1. Загрузку или создание identity-ключа и вычисление `NodeID`
   (с проверкой `pub`/`priv` при загрузке, §7.3).
2. Установление TCP-соединения с хотя бы одним bootstrap-контактом.
3. `AKE` с bootstrap-узлом (§16.7). Если в `bootstrap_peers` указан
   `node_id` (64 hex-символа в JSON или формат `<node_id>@host:port` в
   `SETI_BOOTSTRAP_PEERS`), он передаётся как `expectedPeerID` в
   `ClientHandshake` и дополнительно сверяется с `Responder.NodeID` в
   `PONG` (закрепление идентичности bootstrap-пира, E4-2, ТЗ §11.3;
   покрыто `TestBootstrapPinnedNodeID`).
4. `PING` bootstrap-узлу через `SecureConn`.
5. Проверку `PONG` (валидация `PONG`, §12.2: `FromWire`,
   `NodeID` не совпадает с self, эхо `PingTimestampMs`).
6. Добавление подтверждённого bootstrap-контакта в таблицу
   маршрутизации через `observeAsync`.
7. Итеративный `FIND_NODE` для **собственного** `NodeID` (self-lookup).
8. Сохранение итогового состояния таблицы и журнала bootstrap-процесса.

После шага 7 bootstrap-узел **не требуется** для дальнейших lookup:
таблица заполнена и поиск идёт по ней.

### 15.3. Схемы начального подключения

Поддерживаются четыре схемы, задаваемые переменной `SCHEME` в
`scripts/demo.sh`, `scripts/lookup.sh`,
`scripts/bootstrap_schemes.sh`, `scripts/store_experiment.sh`:

| Схема | Что знает узел `i` при старте |
|---|---|
| `star` | узел `i ≥ 2` знает только `node-01`; `node-01` не знает никого |
| `ring` | узел `i ≥ 2` знает только `node-{i-1}`; `node-01` не знает никого |
| `tree` | узел `i ≥ 2` знает только `node-{i/2}` (родитель в бинарном дереве) |
| `multi-seed` | seed-узлы `1..SEEDS` образуют цепочку; клиенты `i > SEEDS` знают два seed-узла (primary и secondary) |

Все схемы — **схемы начального подключения**, а не физические
топологии. В loopback-сети все узлы IP-достижимы друг для друга.

### 15.4. Особенности `multi-seed`

В `multi-seed` seed-узлы образуют цепочку: `node-02` знает `node-01`,
`node-03` знает `node-02` и т. д. Это создаёт связный граф seed-узлов.

Клиенты (`i > SEEDS`) подключаются к двум seed-узлам одновременно:

- primary: `seed_idx = (i - SEEDS - 1) % SEEDS + 1`
- secondary: `seed_idx = primary % SEEDS + 1`

Это создаёт перекрытие между разными «ветками» DHT. Без перекрытия
`multi-seed` фрагментируется на несколько независимых подграфов, и
DHT становится вырожденной.

### 15.5. Seed self-lookup

Seed-узлы выполняют self-lookup **после** того, как к ним подключился
хотя бы один клиент. Условие срабатывания в `cmd/node/main.go`:

```go
if len(cfg.BootstrapPeers) == 0 && nd.TableSize() > 0 {
    res, err := nd.Lookup(ctx, nd.NodeID())
    ...
}
```

Это позволяет seed-узлу обнаружить остальных через своего соседа и
заполнить таблицу контактами с разными XOR-расстояниями → несколько
non-empty bucket.

### 15.6. Отказ bootstrap-узла

После сходимости отключение bootstrap-узла не должно препятствовать
дальнейшим lookup между ранее присоединившимися узлами. Это проверяется
сценарием `SEED_FAILURE=1` в `scripts/demo.sh`: после успешного lookup
seed-узел убивается, и повторный lookup выполняется между двумя
другими узлами.

**Важно (Е3-4 + `multi-seed`).** В `multi-seed` seed-узлы —
`node-01..node-04` (при `SEEDS=4`). `scripts/store_experiment.sh`
исключает из жертв только `node-01`, поэтому жертвой может стать
другой seed-узел (`node-02..node-04`). Это одновременно отказ
seed-узла и хранителя; цепочка seed-ов рвётся, и часть reader'ов не
доходит до живых хранителей. Это ограничение модели `multi-seed`,
а не дефект `FIND_VALUE`; на `star`, `ring`, `tree` seed только
`node-01`, поэтому victim 100%. Подробнее — `docs/sprints/3.md` §10.3.

### 15.7. Проверка невырожденности и артефакты

`scripts/check_non_degenerate.sh` проверяет три критерия:

1. Не менее 80% узлов имеют `contacts < N-1`.
2. Ни у одного узла нет полного каталога (`contacts >= N-1`).
3. Не менее 80% узлов имеют ≥2 непустых bucket.

Результат сохраняется в `results/2/<scheme>-nondegeneracy.json`.

Скрипт завершается с `exit 2`, если число initial-дампов не совпадает
с `NODES`: это исключает ложный PASS при неполном наборе данных.

**`scripts/bootstrap_schemes.sh` (E2-8).** Для каждой из четырёх схем:

1. Поднимает сеть `N=20, K=4, ALPHA=3`.
2. Ждёт готовности и initial-дампов.
3. Вызывает `check_non_degenerate.sh` до `rm -rf "$state"`
   (результат — `results/2/bootstrap-schemes/<scheme>-nondegeneracy.json`).
4. Копирует `configs/` и `dumps/` в
   `results/2/bootstrap-schemes/<scheme>/`.
5. Строит `results/2/bootstrap-schemes/<scheme>/buckets.csv` с полями
   `node_id,total_contacts,nonempty_buckets,bucket_index,contacts_in_bucket`.
6. Пишет `results/2/bootstrap-schemes/<scheme>/summary.json` с полями
   `scheme`, `N`, `K`, `alpha`, `avg_contacts`, `avg_nonempty_buckets`,
   `nondegeneracy_pass`.

`scripts/compare_bootstrap_schemes.sh` сводит четыре `summary.json` в
`results/2/bootstrap-schemes/bootstrap-comparison.txt` (tab-separated,
выровнено `column -t`). Результат на `N=20, K=4, ALPHA=3`: все 4 схемы
`nondegeneracy_pass=true`, avg contacts 4.65–5.05, avg non-empty
buckets 2.70–2.95.

---

## 16. STORE / FIND_VALUE и NodeRecord

### 16.1. Публикация записи (`Put`)

`Node.Put(ctx, rec)`:

1. `rec.Key()` — DHT-ключ;
2. `n.store.Put(rec)` — **первым**, до `Lookup`;
   `res.LocalStored = (localErr == nil)`. Локальная копия ведётся для
   `republishLoop` и `SaveToDisk`, **не** считается репликой, если
   владелец не попал в тройку ближайших по XOR;
3. `n.Lookup(ctx, key)` — до `k` ближайших к ключу узлов;
4. `selectReplicasByXOR(lookupRes.Closest, R)` — до `R = 3` ближайших
   по XOR, **включая владельца, если он в тройке**;
5. параллельные `STORE_REQUEST` выбранным репликам через `SecureConn`;
   для `self` в тройке — `Acks++` только если локальный `Put` прошёл;
6. `Success = acks >= StoreAckThreshold` (`StoreAckThreshold = 2`);
7. журнал `store put key=… replicas=… acks=… success=… local_stored=… duration=…ms stored_at=…`.

`stored_at` содержит shortID подтвердивших (8 hex-символов). Это
используется в `scripts/store_experiment.sh`, чтобы убить именно
хранителя, а не случайный узел.

**Семантика (Е3-4):**

- `Replicas` — число выбранных хранителей из тройки ближайших по XOR
  (до `R = 3`).
- `Acks` — число подтвердивших среди выбранных; если владелец в
  тройке и его локальный `Put` прошёл, он даёт одно подтверждение.
- `LocalStored` — владелец положил запись локально (для `republish`
  и локального кэша); **не** входит в `Acks`/`Replicas`, если
  владелец не в тройке.
- `StoredAt` — контакты подтвердивших.

Если владелец **не** в тройке, `StoredAt` его не содержит, но
`LocalStored=true` и запись у владельца в `store`. Это используется
`republishLoop` и `SaveToDisk`.

Если `Lookup` падает, а локальный `Put` прошёл — `Put` возвращает
`(res, nil)` с `Success=false`; запись у владельца есть, `republish`
продолжает работать. Если локальный `Put` тоже упал — возвращается
ошибка.

### 16.2. Чтение записи (`Get`)

`Node.Get(ctx, key)`:

1. `local, hasLocal := n.store.Get(key)`;
2. если `TableSize() == 0` — возвращает `local` (fallback для
   одиночного узла);
3. иначе — **всегда** итеративный `FIND_VALUE`
   (`internal/dht/find_value.go`); локальная копия не перекрывает
   удалённую;
4. `FindValue` не останавливается на первой найденной записи: он
   добирает до `k` **ответивших**, чтобы обнаружить более новую
   версию у другого хранителя; каждая найденная запись проходит
   `Validate(time.Now(), nil)` — истёкшая, с будущим `issued_at`,
   с плохими адресами или ненормализованным alias **не принимается**;
5. возвращает найденную валидную запись с **наибольшим**
   `sequence_number` из собранных, если
   `res.Record.SequenceNumber >= local.SequenceNumber`;
6. если `hasLocal` — возвращает `local` (fallback);
7. иначе — `(nil, false, nil)`.

`FindValue.Run` использует ту же структуру `candidateSet`
(`byID` / `responded` / `failed`) и то же условие остановки по
`respondedClosest(k)`, что и `Lookup`. Возвращает `FindValueResult`
с полями `Key`, `Success`, `Record`, `Closest`, `RPCs`, `Iterations`,
`Timeouts`, `Responded`, `DurationMs`, `Trace`, `Discovered`.
`node.Get` обрабатывает `Discovered` через `observeAsync`.

**Важно (Е3-2).** Раньше `Get` возвращал локальную копию «слепо»,
не проверяя, не устарела ли она. Это приводило к тому, что хранитель
старой версии возвращал её приложению, даже если в DHT уже лежала
более новая. Теперь `Get` идёт в `FindValue`, а локальная копия
используется только как fallback. Покрыто `TestAliasLastWriterWins`
(лог: `source=remote node=c2`), `TestPutThenGetAcrossNodes`
(`source=remote`), `TestGetRejectsExpiredRemoteRecord`.

### 16.3. Обработка `STORE_REQUEST`

Получив `STORE_REQUEST`, узел:

1. декодирует payload строго;
2. проверяет контакт отправителя через `routing.FromWire`;
3. обрабатывает контакт отправителя через `observeAsync`;
4. вызывает `store.Put(record)`, что включает `Validate(now, prev)`;
5. возвращает `STORE_RESPONSE` с `Stored=true` либо `Stored=false`
   и текстом ошибки.

Ошибка валидации записи — это ответ `Stored=false`, а не `ERROR`
на уровне кадра: отправитель должен узнать, что запись отклонена,
и не считать это сетевой ошибкой.

**Хранитель не проверяет, что `sender.NodeID == record.NodeID`.**
Запись аутентифицируется подписью владельца, а не отправителем:
`Validate` проверяет `NodeID ↔ pubkey` и подпись, и любой узел
может передать чужую подписанную запись — это нормально для DHT,
где маршрут `STORE` может проходить через промежуточные узлы.
Отправитель проверяется только на структурную корректность контакта
(`routing.FromWire`) и на то, что он не ломает `RoutingTable`.

Если контакт отправителя структурно некорректен — `ERROR` и
закрытие соединения. Покрыто `TestStoreRejectsBadSenderContact`.

### 16.4. Обработка `FIND_VALUE_REQUEST`

Получив `FIND_VALUE_REQUEST`, узел:

1. декодирует payload строго;
2. проверяет длину `key` (ровно 32 байта). Неверная длина —
   `ERROR` на уровне кадра (`find_value key must be 32 bytes`);
3. проверяет контакт отправителя;
4. обрабатывает контакт отправителя через `observeAsync`;
5. если `key` есть в локальном хранилище — **повторно проверяет
   `rec.Validate(time.Now(), nil)`** перед возвратом (защита в
   глубину: `Store.Put` уже проверяет подпись, но если запись
   попала в хранилище в обход `Put` или была скомпрометирована,
   хранитель её не отдаёт; при провале `Validate` запись
   логируется как `dropping invalid stored record` и клиент
   получает `contacts`);
6. иначе — возвращает до `k_bucket_size` ближайших известных
   контактов к `key` (как в `FIND_NODE_RESPONSE`), исключив
   отправителя и локальный узел.

Ответ всегда одного типа `FIND_VALUE_RESPONSE`: либо с `record`,
либо с `contacts`.

Если контакт отправителя структурно некорректен — `ERROR` и
закрытие соединения. Покрыто `TestFindValueRejectsBadSenderContact`.

### 16.5. Переопубликование и TTL

Владелец раз в `TTL/2` переопубликовывает свои записи через `Put`.
Перед публикацией запись пересобирается `cloneForRepublish`:
сохраняются `NodeID`, `IdentityPublicKey`, `Addresses`, `Alias`,
обновляются `IssuedAt`, `ExpiresAt`, `SequenceNumber`, затем
переподписывается. Без пересборки `ExpiresAt` остался бы прежним,
и запись истекла бы в исходный момент.

`republish` **не зависит от кворума**: `Put` кладёт запись локально
первым (`LocalStored=true`), и `cloneForRepublish` обновляет
`SequenceNumber` локально даже при `Success=false`. Это важно при
малом `N` (например, `N=2`): тройка ближайших по XOR может содержать
только `self`, `Acks=1 < 2`, `Success=false`, но `SequenceNumber`
увеличен и TTL продлён.

Раз в 30 секунд `expireLoop` вызывает `store.DeleteExpired()` и
логирует `store expired removed=N`.

### 16.6. Псевдонимы

`PutAlias(ctx, rawAlias, rec)`:

1. нормализует псевдоним через `NormalizeAlias`;
2. проверяет `rec.NodeID == n.nodeID` — нельзя публиковать псевдоним
   от чужого имени;
3. проверяет `rec.Alias == ""` — нельзя перезаписывать уже
   подписанное поле;
4. **вызывает `rec.Validate(time.Now(), nil)`** — подпись, TTL,
   адреса проверяются до переподписи. Это отклоняет мусорные
   записи с информативной ошибкой `alias: invalid record: …`,
   а не с невнятным `store rejected: record expired` от `Put`.
   `prev=nil`: rollback по `sequence_number` проверит `Put`
   на каждом хранителе;
5. устанавливает `rec.Alias = normalized`;
6. переподписывает запись (alias входит в `CanonicalBytes`);
7. публикует через `Put`.

`GetAlias(ctx, rawAlias)`:

1. нормализует псевдоним;
2. вычисляет `AliasKey(normalized)`;
3. вызывает `Get(ctx, key)` — идёт в `FindValue`, локальная
   устаревшая копия не перекрывает удалённую (см. §16.2).

Для теста `TestAliasLastWriterWins` добавлен
`Node.BuildSelfRecordWithSeq(seq uint64)`: строит запись через
`BuildSelfRecord`, перезаписывает `SequenceNumber` и переподписывает.
Это даёт детерминированный `SequenceNumber` без `time.Sleep`.

Ограничения псевдонимов:

- псевдоним не скрывает `NodeID`: в возвращённой записи всё ещё есть
  `NodeID` и `IdentityPublicKey`;
- псевдонимы не защищены от захвата: любой узел может опубликовать
  запись по любому ключу `SHA-256("alias:" || x)`;
- разрешение конфликтов — по `sequence_number` на каждом хранителе
  отдельно (локальный last-writer-wins).

### 16.7. AKE и защищённый кадр

#### 16.7.1. Примитивы

- Ed25519 — долговременная identity-подпись;
- X25519 — эфемерный DH на сессию;
- HKDF-SHA-256 — вывод ключей;
- AES-256-GCM — AEAD.

Реализация: `internal/security/`.

#### 16.7.2. Типы кадров

| Код | Имя | Направление |
|---:|---|---|
| `0x09` | `AKE_INIT` | клиент → сервер |
| `0x0A` | `AKE_RESP` | сервер → клиент |
| `0x0B` | `AKEFIN` | клиент → сервер |

`AKE_INIT` и `AKE_RESP` передаются открытым JSON: они содержат
только публичные поля (`NodeID`, DER SPKI, X25519 pubkey, nonce,
`session_id`). Это соответствует модели угроз §2: нарушитель знает
публичные параметры. Прикладной payload после `AKEFIN` передаётся
только в AES-256-GCM.

#### 16.7.3. Транскрипт

Домен: `seti-p2p/ake`. Формат построчный, hex в нижнем регистре,
`\n` после каждой строки:

    seti-p2p/ake
    initiator_node_id=<hex>
    initiator_identity_pub=<hex DER SPKI>
    initiator_ephemeral_pub=<hex X25519>
    responder_node_id=<hex>
    responder_identity_pub=<hex DER SPKI>
    responder_ephemeral_pub=<hex X25519>
    initiator_nonce=<hex 32>
    responder_nonce=<hex 32>
    session_id=<hex 16>

Подпись Ed25519 — над `Transcript.Bytes()` без поля `signature`.
Обе стороны подписывают один и тот же транскрипт.

#### 16.7.4. Вывод ключей

    ss   = X25519(epriv, epeer_pub)
    prk  = HKDF-Extract(sha256, ss, salt=session_id)
    th   = SHA-256(Transcript.Bytes())
    k_i2r = HKDF-Expand(sha256, prk, "seti-p2p/ake i2r" || th, 32)
    k_r2i = HKDF-Expand(sha256, prk, "seti-p2p/ake r2i" || th, 32)

Ключи направлений раздельные; после `Close` зануляются.
Покрыто `TestAKEHandshakeSuccess` (проверка `k_i2r ≠ k_r2i`),
`TestTestVectors` (фиксированный `transcript_hash`).

#### 16.7.5. Защищённый кадр

- Payload шифруется AES-256-GCM.
- Nonce (12 байт): `direction` (1 байт, `0x01` i2r / `0x02` r2i)
  ‖ `0x00 0x00 0x00` (3 байта) ‖ `counter_be64` (8 байт).
- AAD: первые 20 байт заголовка (`version`, `type`, `flags`,
  `request_id`); `payload_length` в AAD не входит, но длина
  ciphertext проверяется на `MAX_FRAME_PAYLOAD` до чтения.
- Получатель ожидает ровно следующий `counter` на направление.
  Повтор с тем же `counter` даёт другой nonce и отвергается AEAD
  (ошибка `security: aead open failed`). Исчерпание счётчика
  (`counter == 2^64-1`) отвергается и в `Seal`, и в `Open`
  (`security: counter exhausted`). Покрыто
  `TestSecureConnReplayRejected`, `TestSessionCounterExhausted`.
- Bounded LRU `session_id` на сервере
  (`security_session_replay_lru`, по умолчанию 1024) отвергает
  повтор `AKE_INIT` из завершённой сессии. Покрыто
  `TestAKEReplayedSessionIDRejected`, `TestSessionReplayCache`.

#### 16.7.6. DoS-устойчивость AKE

- До `ServerHandshake` сервер ставит
  `conn.SetDeadline(now + connect_timeout_ms)` и снимает его после
  успешного handshake. Молчащее TCP-соединение отваливается по
  таймауту, не занимая горутину в `io.ReadFull`.
- `RPCClient.Call` оборачивает `ClientHandshake` в
  `context.WithTimeout(ctx, connect_timeout_ms)`; клиент не ждёт
  `AKE_RESP` бесконечно.

Покрыто `TestServerHandshakeTimeout`.

#### 16.7.7. Конфигурация

- `security_enabled` — по умолчанию `true`; `false` отклоняется
  `Validate` (открытого обхода нет);
- `security_aead` — только `"aes-gcm"`;
- `security_session_replay_lru` — размер bounded LRU, ≥ 1.

Переопределение через env: `SETI_SECURITY_ENABLED`,
`SETI_SECURITY_AEAD`, `SETI_SECURITY_SESSION_REPLAY_LRU`.

#### 16.7.8. Ограничения

- `AKE_INIT`/`AKE_RESP` открыты (публичные поля).
- Компрометация identity-ключа позволяет выдать себя за узел в
  будущих сессиях; прошлые сессии защищены эфемерными X25519.
- Анонимность, устойчивость к неограниченной Sybil, сокрытие
  размеров/таймингов не заявляются.
- Полная модель угроз — `docs/Threat model.md`.

---

## 17. Ограничения этапа 3 (снято на этапе 4)

Механизмы, которых **не было** на этапах 1–3:

- криптографическая аутентификация канала (TLS 1.3 mutual auth либо
  собственный AKE) — **реализовано на этапе 4** (§16.7);
- end-to-end шифрование прикладных данных — **реализовано на
  этапе 4**: прикладной payload отправителя шифруется ключом
  `SecureConn` между отправителем и получателем.

Остаются вне протокола версии 1 в текущем состоянии (этапы 1–7):

- анонимность относительно глобального наблюдателя;
- устойчивость к распределённой Sybil-атаке со множеством независимых подсетей;
- глобальная согласованность записей (quorum, vector clock, anti-entropy);
- NAT traversal.

Туннельная ретрансляция (`0x0C–0x11`), сквозная E2E-защита поверх
`TunnelConn` и прикладные сообщения (`0x12–0x13`) реализованы на этапе 5
(см. `docs/Tunnel protocol.md`); передача файлов с блочной проверкой
`SHA-256` (`0x14–0x17`, `TunnelKindFile = 0x04`) и контрмеры Sybil/Eclipse
(`SetMaxPerSubnet`, `LookupDisjointPaths`) реализованы на этапе 7 без
изменения формата кадра версии 1.

**IPv6 поддерживается** (в скобках, `[::1]:9101`), но IPv4-mapped
IPv6 (`::ffff:127.0.0.1`) нормализуется в IPv4. Это осознанно: один
адрес — одно представление. Unbracketed IPv6 (`::1:9101`)
отклоняется.

**`multi-seed` при `KILL_REPLICA=1`.** Жертвой может стать seed-узел
(`node-02..node-04`), что одновременно является отказом seed и
хранителя. Это ограничение модели `multi-seed`, а не дефект
`FIND_VALUE`; на `star`, `ring`, `tree` seed только `node-01`,
поэтому victim 100%. Подробнее — `docs/sprints/3.md` §10.3.

---

## 18. Соответствие требованиям ТЗ этапов 1–7

| Требование ТЗ | Раздел документа |
|---|---|
| Собственное кадрирование поверх TCP | §3, §4 |
| `version`, `type`, `flags`, `request_id`, `payload_length` | §4.1 |
| `MAX_FRAME_PAYLOAD` = 65536, проверка до выделения | §4.2 |
| Типы `PING`, `PONG`, `FIND_NODE_*`, `STORE_*`, `FIND_VALUE_*`, `ERROR` | §5 |
| Типы `AKE_INIT`, `AKE_RESP`, `AKEFIN` | §5, §16.7.2 |
| Строгая сериализация payload | §6 |
| Таймауты чтения и записи | §3.2 |
| Учёт соединений и корректный `Stop()` | §3.4 |
| `NodeID = SHA-256(canonical_encode(pub))` | §7.2 |
| Сверка `pub`/`priv` при `load` | §7.3 |
| Ed25519, хранение ключей в state_dir | §7.1 |
| Формат контакта | §8 |
| IPv4, IPv6, hostname в адресах | §7.4, §8.1, §11 (`netutil`) |
| Локальные метки времени | §8.2 |
| XOR-метрика | §9 |
| k-bucket с ёмкостью `k`, LRU-порядок | §10.1, §10.2 |
| Потокобезопасность таблицы | §10.3 |
| Вытеснение LRU только после `PING` | §10.4 |
| Обновление адреса контакта через `TouchOrUpdate` и `PING` | §10.4 |
| Ограничение фоновых LRU-проверок | §10.5 |
| `PING` / `FIND_NODE` как RPC | §12, §13 |
| Валидация `PONG` (`FromWire`, `NodeID`, эхо) | §12.2 |
| Отклонение bad sender | §12.1, §13.1, §16.3, §16.4 |
| Итеративный lookup с `ALPHA` | §14 |
| Состояния `discovered` / `responded` / `failed` | §14.2 |
| Условие остановки по `responded.closest(k)` | §14.2 |
| Отсутствие доступа `dht.Lookup` / `dht.FindValue` к `RoutingTable` | §14.3 |
| Bootstrap через seed + self-lookup | §15.1, §15.2 |
| Четыре bootstrap-схемы | §15.3, §15.4 |
| Seed self-lookup для multi-seed | §15.5 |
| Отказ seed не блокирует lookup | §15.6 |
| Автоматическая проверка невырожденности | §15.7 |
| Артефакты bootstrap-схем | §15.7 |
| Валидация конфигурации и env | §11 |
| `NodeRecord` с каноническим представлением и подписью | §7.6, §16 |
| `STORE` / `FIND_VALUE` | §16 |
| Репликация `R = 3` — три ближайших по XOR | §16.1 |
| Локальная копия владельца отдельно (`LocalStored`) | §16.1 |
| Отказ хранителя | §16.2 |
| TTL и защита от отката | §16.3, §16.5 |
| Переопубликование владельцем | §16.5 |
| Псевдонимы с нормализацией | §16.6 |
| `Stop()` сохраняет итоговое состояние | §3.4, §16.5 |
| AKE: mutual auth, `NodeID ↔ pubkey` | §16.7.2, §16.7.3 |
| AKE: транскрипт, вывод ключей | §16.7.3, §16.7.4 |
| AEAD (AES-256-GCM), nonce, AAD | §16.7.5 |
| Replay в текущей сессии | §16.7.5 |
| Replay из завершённой сессии | §16.7.5 |
| Исчерпание счётчика | §16.7.5 |
| DoS-устойчивость AKE | §3.1, §16.7.6 |
| Регрессия DHT через `SecureConn` | §3.1, §16.7.5 |
| Конфигурация `security_*` | §11, §16.7.7 |
| Ограничения модели | §7.5, §16.7.8, §17 |
| IPv6 в скобках, IPv4-mapped нормализуется в IPv4 | §17 |
| `multi-seed` при `KILL_REPLICA=1` — ограничение модели | §15.6, §17 |
| Туннельная передача (`0x0C–0x13`), E2E, пул, восстановление | `docs/Tunnel protocol.md`, `docs/sprints/5.md` |
| Передача файлов поверх E2E-туннеля (`0x14–0x17`, `TunnelKindFile`) | §5, §6.3.13, `docs/Tunnel protocol.md`, `docs/sprints/7.md` |
| Квота подсети (`SetMaxPerSubnet`) и `LookupDisjointPaths` | §10.7, §14.5, `docs/sprints/7.md` |

---

## 19. Ссылки на реализацию

| Модуль | Файлы |
|---|---|
| Транспорт | `internal/transport/conn.go`, `internal/transport/client.go`, `internal/transport/hop_error.go` |
| Протокол | `internal/protocol/frame.go`, `internal/protocol/messages.go`, `internal/protocol/codec.go`, `internal/protocol/altcodecs.go` |
| Безопасность | `internal/security/ake.go`, `internal/security/ake_io.go`, `internal/security/client.go`, `internal/security/secure_conn.go`, `internal/security/session.go`, `internal/security/transcript.go` |
| Туннель | `internal/tunnel/route.go`, `internal/tunnel/fsm.go`, `internal/tunnel/manager.go`, `internal/tunnel/tunnel.go`, `internal/tunnel/tunnel_conn.go`, `internal/tunnel/e2e.go`, `internal/tunnel/dedup.go`, `internal/tunnel/profile.go`, `internal/tunnel/store.go`, `internal/tunnel/selector.go` |
| Идентичность | `internal/identity/identity.go` |
| Адреса | `internal/netutil/addr.go` |
| Маршрутизация | `internal/routing/contact.go`, `internal/routing/distance.go`, `internal/routing/bucket.go`, `internal/routing/table.go` |
| DHT lookup | `internal/dht/lookup.go`, `internal/dht/find_value.go` |
| Формат записи | `internal/store/record.go` |
| Локальное хранилище | `internal/store/store.go` |
| Узел | `internal/node/node.go`, `internal/node/lookup.go`, `internal/node/store_handlers.go`, `internal/node/dht_ops.go`, `internal/node/republish.go`, `internal/node/alias.go`, `internal/node/tunnel.go`, `internal/node/tunnel_handlers.go`, `internal/node/app.go`, `internal/node/file.go` |
| CLI | `cmd/node/main.go` |
| Конфигурация | `internal/config/config.go` |
| Сценарии | `scripts/demo.sh`, `scripts/lookup.sh`, `scripts/bench.sh`, `scripts/check_non_degenerate.sh`, `scripts/bootstrap_schemes.sh`, `scripts/compare_bootstrap_schemes.sh`, `scripts/store_experiment.sh`, `scripts/security_experiment.sh`, `scripts/tunnel_experiment.sh`, `scripts/stage6_run.sh`, `scripts/underlay_experiment.sh`, `scripts/netem_experiment.sh`, `scripts/stage7_regression.sh` |
| Документы | `docs/Architecture.md`, `docs/Node record.md`, `docs/Threat model.md`, `docs/Tunnel protocol.md`, `docs/Serialization comparison.md`, `docs/Stage 7 experiment plan.md`, `docs/sprints/1.md`…`7.md` |