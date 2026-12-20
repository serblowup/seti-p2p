# seti-p2p

Узел децентрализованной оверлейной P2P-сети поверх TCP/IP с
криптографической идентичностью, таблицей маршрутизации Kademlia,
итеративным поиском узлов, подписанными записями DHT, защищённым
каналом (AKE + AES-256-GCM) и многохоповой туннельной ретрансляцией
с E2E-защитой.

**Курсовая работа:** «Защищённая оверлейная сеть передачи данных на
основе пиринговых протоколов».
**Текущий статус:** этапы 1–9 завершены (транспорт, кадрирование,
идентичность, Kademlia DHT, bootstrap, `PING`, `FIND_NODE`, `STORE`,
`FIND_VALUE`, подписанные `NodeRecord`, репликация `R = 3`, TTL,
переопубликование, псевдонимы, собственный AKE, `SecureConn`,
replay-защита, туннельная ретрансляция через 3 ретранслятора,
сквозная E2E-защита, прикладные сообщения и передача файлов с SHA-256,
пул туннелей, автоматическое восстановление, масштабированный стенд
`N = 20–21, K = 4`, ограниченный underlay, `tc/netem`, профилирование
ретрансляторов, контрмеры Sybil/Eclipse, сводные экспериментальные серии
с `manifest.json`, статистика, графики, комплект документации, CI,
репетиция чистого запуска и архив воспроизводимости).
**Уровень:** продвинутый (`N = 20`, `K = 4`, `R = 3`, четыре
bootstrap-схемы, собственный AKE на Ed25519/X25519/HKDF-SHA-256/AES-256-GCM,
туннель из 3 ретрансляторов + пул из 3 туннелей).

---

## 1. Что реализовано

### Этапы 1–2

- TCP-сервер и клиент с собственным кадрированием (24-байтовый заголовок).
- Строгая JSON-сериализация payload с `DisallowUnknownFields`.
- Долговременная идентичность на Ed25519, `NodeID = SHA-256(DER SPKI)`.
- Сверка публичного ключа, выведенного из закрытого, с загруженным
  `identity.pub`; при несовпадении узел не стартует.
- Ограниченная таблица маршрутизации Kademlia из 256 k-bucket.
- Операции `PING`, `PONG`, `FIND_NODE_REQUEST`, `FIND_NODE_RESPONSE`.
- Валидация `PONG` (`FromWire`, `NodeID` отвечающего, эхо `PingTimestampMs`).
- Отклонение bad sender в `PING`/`FIND_NODE` с `ERROR` и закрытием соединения.
- Итеративный lookup с параллелизмом `ALPHA = 3`; отдельные состояния
  `discovered` / `responded` / `failed`; `failed` не опрашиваются повторно.
- Bootstrap через seed-узел с последующим self-lookup.
- Четыре схемы начального подключения: `star`, `ring`, `tree`, `multi-seed`.
- Seed self-lookup для ускорения сходимости в `multi-seed`.
- LRU-вытеснение контактов с `PING` перед заменой; фоновые
  LRU-проверки ограничены семафором `MaxBackgroundLRUChecks=4`:
  `observeAsync` берёт слот семафора до создания горутины и при
  занятом семафоре горутину не создаёт.
- Обновление адреса контакта через `TouchOrUpdate` с подтверждением по `PING`
  и откатом на старый адрес при неудаче.
- Автоматическая проверка невырожденности DHT.
- Сценарий отказа seed.
- Серия контрольных lookup и сбор метрик в CSV.
- Сравнение форматов сериализации JSON / MessagePack / CBOR.
- Сохранение артефактов по этапам: `results/1/`, `results/2/`, `results/3/`,
  `results/4/`, `results/5/`.

### Этап 3

- Подписанные `NodeRecord` с каноническим представлением
  (`seti-p2p/record/v1`) и Ed25519-подписью.
- Локальное хранилище DHT с персистентностью в `state_dir/dht-store.json`.
- `STORE` / `FIND_VALUE` как RPC в кадре версии 1 (`0x05–0x08`).
- Репликация `R = 3` — **три ближайших по XOR** хранителя из `Lookup`;
  владелец входит в тройку только если попал по XOR. Локальная копия
  владельца ведётся отдельно (`LocalStored`), не считается репликой,
  если владелец не в тройке. Успех при `acks >= 2`.
- TTL записей, очистка истёкших, защита от отката `sequence_number`.
- Переопубликование владельцем раз в `TTL/2` с пересборкой записи;
  не зависит от кворума (`LocalStored=true` даже при `Success=false`).
- Псевдонимы с нормализацией и детерминированным DHT-ключом
  `SHA-256("alias:" || normalized)`.
- Валидация адресов IPv4 / IPv6 / hostname через `internal/netutil`;
  IPv6 — в скобках (`[::1]:9101`), «почти IPv4» (`127.000.000.001`)
  отклоняется.
- `Validate(time.Now(), nil)` для истёкших/битых/устаревших записей
  в `dht.FindValue.Run`, `handleFindValue`, `node.Get`.
- `node.Get` всегда идёт в `FindValue` (если `TableSize() > 0`),
  локальная устаревшая копия не перекрывает удалённую.
- `Stop()`: `cancel → bgWG.Wait → closeConns → connWG.Wait → SaveToDisk`;
  снимок содержит последние изменения от фоновых публикаций.
- Сценарий отказа именно хранителя (`scripts/store_experiment.sh`).

### Этап 4

- Собственный AKE: Ed25519 + X25519 + HKDF-SHA-256 + AES-256-GCM
  (`internal/security/`).
- Типы кадров `0x09` `AKE_INIT`, `0x0A` `AKE_RESP`, `0x0B` `AKEFIN`.
- `SecureConn` — защищённый кадр: AES-256-GCM, nonce
  `direction (0x01 i2r / 0x02 r2i) || 0x00 0x00 0x00 || counter_be64`,
  AAD = `hdr[:20]`.
- Монотонные счётчики направлений и bounded LRU `session_id`:
  replay в текущей и завершённой сессии отвергается; исчерпание
  счётчика отвергается и в `Seal`, и в `Open`.
- Все межузловые RPC (`PING`, `FIND_NODE`, `STORE`, `FIND_VALUE`)
  идут только через `SecureConn`; открытого обхода нет
  (`security_enabled == true` обязателен, `security_aead == "aes-gcm"`).
- `bootstrapPing` переведён на `RPCClient.Call`; `handleConn` требует
  `AKE_INIT` до любого RPC.
- DoS-устойчивость AKE: до `ServerHandshake` сервер ставит
  `conn.SetDeadline(now + connect_timeout_ms)` и снимает его после
  успешного handshake; `RPCClient.Call` оборачивает `ClientHandshake`
  в `context.WithTimeout(ctx, connect_timeout_ms)`; молчащее
  TCP-соединение закрывается сервером по таймауту
  (`TestServerHandshakeTimeout`).
- pcap-сценарий `scripts/security_experiment.sh`: прикладной payload
  не виден в захвате и в логах.
- Модель угроз — `docs/Threat model.md`.

### Этап 5

- Модель маршрута `Route` (`internal/tunnel/route.go`) с валидацией
  длины (`minRelays = 3`, `max_hops = 5`), отсутствия петель,
  инициатора в `Path`, получателя на хвосте и TTL.
- Конечный автомат туннеля (`internal/tunnel/fsm.go`):
  `BUILDING`, `ACTIVE`, `DEGRADED`, `CLOSING`, `DEAD`.
- Типы кадров `0x0C`–`0x13` (`TUNNEL_BUILD`, `TUNNEL_BUILD_OK`,
  `TUNNEL_BUILD_FAIL`, `TUNNEL_DATA`, `TUNNEL_ACK`, `TUNNEL_CLOSE`,
  `APP_MESSAGE`, `APP_ACK`) в кадре версии 1; `ERROR` расширен
  опциональным `failed_node_id`.
- Реальная пошаговая ретрансляция по цепочке из 3 ретрансляторов
  (`hops = 4`) без прямого fallback (`DirectFallback = false`).
- Сквозная E2E-защита поверх `TunnelConn` (`internal/tunnel/e2e.go`,
  `tunnel_conn.go`): отдельный `AKE` между инициатором и получателем с
  раздельными ключами направлений; ретранслятор не видит открытого
  прикладного текста (подтверждено `results/5/tunnel-relay.pcap`).
- Прикладные сообщения (`internal/node/app.go`, `internal/tunnel/dedup.go`):
  `message_id`, подтверждение `AppAckPayload`, дедупликация и локальная
  история `MessageHistory()`.
- Восстановление после отказа ретранслятора (`HopError` с `FailedNodeID`,
  переход в `DEGRADED`, автоматическое переключение на резервный туннель
  из пула или перестроение с исключением отказавшего узла).
- Выбор ретрансляторов (`random` и `rating`) с журналированием принятых
  и отклонённых кандидатов в `results/5/selector-log.jsonl`.
- Пул из 3 активных/резервных туннелей (`EnsurePool`, `ActiveFromPool`,
  `StandbyFromPool`).
- Скрипт экспериментов `scripts/tunnel_experiment.sh` (`all`, `recovery`,
  `pool`, `rating`, `pcap`) и спецификация `docs/Tunnel protocol.md`.

### Этап 6

- `Dockerfile` и `docker-compose.yml` для запуска 20 независимых узлов
  `node-01..node-20` в сети `seti_net`.
- Оркестратор `cmd/stand/` и единый скрипт `scripts/stage6_run.sh`
  (`stand`, `schemes`, `no-bootstrap`, `failures`).
- Проверка операционной сходимости по ТЗ §15.1 (2 раунда ≥ 95%,
  дрейф контактов ≤ 10%).
- Сравнение 4 bootstrap-схем (`star`, `ring`, `tree`, `multi-seed`)
  при неизменных параметрах (`config-diff-check.json`, `comparison.csv`),
  доказательство невырожденности (`nondegeneracy.json`) и 30 контрольных
  lookup на схему с `lookup-traces.jsonl`.
- Автоматизированные сценарии работы без bootstrap (`FIND_NODE` +
  `FIND_VALUE`, `TestNoBootstrapFindNodeAndFindValue`) и инъекций всех
  трёх отказов (хранитель, кандидат lookup, активный ретранслятор) с
  журналом сырых событий `events.jsonl` и `results/6/manifest.json`.

### Этап 7

- Передача файлов поверх E2E-туннеля (`internal/node/file.go`, кадры
  `0x14–0x17`, `TunnelKindFile = 0x04`, `cmd/stand/stage7_files.go`):
  блоки по 32 КиБ, дедупликация, поблочный и итоговый `SHA-256`,
  санитизация имён, выделенный каталог, очистка неполных `.part` по таймауту.
- Ограниченный underlay: `docker-compose.underlay.yml` (3 изолированные
  внутренние Docker-сети `net_a`, `net_b`, `net_c` + 2 узла-шлюза
  `gateway-ab`, `gateway-bc`) и `scripts/underlay_experiment.sh`.
- Управляемая деградация сети: `scripts/netem_experiment.sh` (4 профиля
  `tc/netem` с безопасным `trap cleanup_netem EXIT`).
- Профилирование ретрансляторов: обновление `ProfileStore` по итогам
  `sendTunnelBuild` и сравнение `random` vs `rating`
  (`cmd/stand/stage7_profile.go`).
- Защита от Sybil/Eclipse: subnet-квота `sybil_max_per_subnet` в
  `RoutingTable`, независимые пути `lookup_disjoint_paths` в `dht.Lookup`
  и стендовый сценарий `cmd/stand/stage7_sybil.go`.
- Сводная регрессия `scripts/stage7_regression.sh` →
  `results/7/regression-report.json`, `results/7/regression-summary.txt`.

### Этап 8

- Единый оркестратор сводных серий `cmd/stand/stage8_suite.go` и скрипт
  `scripts/stage8_run.sh` (`collect`, `analyze`, `all`) с сохранением
  сырых CSV/JSON в `results/8/raw/`, копий конфигураций в
  `results/8/configs/` и машиночитаемого `results/8/manifest.json`
  (`git_commit`, `go_version`, `seed`, `time_base = monotonic_ns`,
  `sha256` всех артефактов).
- Раздельные замеры в `internal/node/app.go`: `tunnel_build_ms`,
  `first_message_ms`, `established_message_ms`, а также `detect_ms`,
  `switch_ms`, `recovery_ms` при отказе ретранслятора.
- Автономный скрипт статистического анализа и графиков
  `scripts/stage8_analyze.py` (`--self-test`, проверка `sha256`,
  `p95` строго при `n >= 20`, без `p99`, `outliers_iqr` без удаления
  выбросов) → `results/8/tables/` и `results/8/charts/`.
- План эксперимента (`docs/Stage 8 experiment plan.md`), черновик
  результатов и интерпретации (`docs/Stage 8 results.md`) и отчёт
  `docs/sprints/8.md`.

### Что НЕ реализовано (границы этапов 1–8)

- Глобальная согласованность записей (quorum, vector clock, anti-entropy).
- NAT traversal.

---

## 2. Требования

- **Go** 1.27 (`go.mod`: `go 1.27.0`).
- **jq** — для разбора JSON-дампов в скриптах
  (`demo.sh`, `lookup.sh`, `check_non_degenerate.sh`,
  `bootstrap_schemes.sh`, `compare_bootstrap_schemes.sh`,
  `store_experiment.sh`).
- **bash** 4+ — для скриптов демонстрации и экспериментов.
- **Linux** или **macOS** — скрипты используют `mapfile`, `shuf`,
  `date +%s%N`.
- (Опционально) **column** (util-linux) — для выравнивания
  `bootstrap-comparison.txt`; при отсутствии используется `cat`.
- (Опционально) **tcpdump** — для pcap-сценария `security_experiment.sh`.
  Требует `cap_net_raw,cap_net_admin` (`sudo setcap
  cap_net_raw,cap_net_admin+eip $(which tcpdump)`); без capability
  запускайте скрипт через `sudo`.
- (Опционально) **tshark** — для извлечения TCP-payload в
  `security_experiment.sh`; при отсутствии используется `tcpdump -A`.
- (Опционально) **Docker** и **docker compose v2** — для контейнерного
  развёртывания `docker-compose.yml` (этап 6) и сценария ограниченного
  underlay `scripts/underlay_experiment.sh` (этап 7).
- (Опционально) **tc** (`iproute2`) и **sudo** — для сценария управляемой
  деградации сети `scripts/netem_experiment.sh` (этап 7, Linux).
- (Опционально) **Python 3** и **matplotlib** (`>= 3.8`) — для
  статистической обработки и построения графиков этапа 8
  (`scripts/stage8_analyze.py`). Установка:
  `python3 -m pip install matplotlib`.

---

## 3. Сборка

```bash
git clone https://github.com/serblowup/seti-p2p
cd seti-p2p
go build -o bin/node ./cmd/node
```

Бинарник появится в `bin/node`.

Проверка сборки и тестов:

```bash
go build ./...
go vet ./...
go test ./tests/unit/... -v
go test ./tests/integration/... -v
```

Ожидаемый результат: **все unit- и integration-тесты** проходят без
ошибок, включая security-тесты (`TestAKE*`, `TestSecureConn*`,
`TestSecurityNegative_*`, `TestSecureDHTRegression`,
`TestSessionCounterExhausted`, `TestServerHandshakeTimeout`). Точные
числа можно получить:

```bash
go test ./tests/unit/ -v | grep -c '^--- PASS'
go test ./tests/integration/ -v | grep -c '^--- PASS'
```

`tests/integration` на продвинутом уровне (`N = 20, K = 4`) идёт
~25–30 секунд из-за подъёма 20 узлов в `dht_ops_test.go`,
`e2e_test.go` и security-тестах.

---

## 4. Быстрый старт и главная приёмочная последовательность (ТЗ §19, §23)

### Главная приёмочная команда (чистый запуск)

Одна последовательность команд, которая на чистой среде собирает проект,
запускает сеть `N = 20, K = 4, ALPHA = 3`, проверяет операционную
сходимость и невырожденность DHT, выполняет многопереходный `FIND_NODE`,
`STORE`/`FIND_VALUE` после отказа хранителя, защищённую E2E-доставку
через 3 ретранслятора, инъекцию отказа активного ретранслятора и
автоматическое восстановление, сохраняя результаты в **новый** каталог
`results/9/acceptance-<timestamp>/`:

```bash
git clone https://github.com/serblowup/seti-p2p
cd seti-p2p
./scripts/run_all_tests.sh
./scripts/acceptance.sh
```

### Короткое интерактивное демо (5 узлов)

Запустить сеть из 5 узлов по схеме `star` и выполнить контрольный
lookup:

```bash
NODES=5 K=3 SCHEME=star ./scripts/demo.sh
```

Скрипт:

1. Генерирует JSON-конфиги в `state-star/configs/`.
2. Собирает `bin/node`.
3. Запускает 5 процессов на портах `9101…9105`.
4. Ждёт маркеры готовности в `state-star/ready/`.
5. Собирает initial-дампы таблиц маршрутизации в `state-star/dump/`.
6. Выбирает пару «инициатор — цель», где цель отсутствует в таблице
   инициатора.
7. Запускает `FIND_NODE` (через `SecureConn`) и печатает результат.
8. Проверяет невырожденность DHT (результат в `results/2/star-nondegeneracy.json`).
9. Убивает seed-узел и повторяет lookup.
10. Печатает сводку таблиц.

Остановка сети — автоматическая по `trap EXIT`.

---

## 5. Основные сценарии

### 5.1. Демонстрация на продвинутом уровне (20 узлов, K=4)

```bash
NODES=20 K=4 SCHEME=star ./scripts/demo.sh
NODES=20 K=4 SCHEME=ring ./scripts/demo.sh
NODES=20 K=4 SCHEME=tree ./scripts/demo.sh
NODES=20 K=4 SCHEME=multi-seed ./scripts/demo.sh
```

Каждый прогон:

- создаёт каталог `state-<scheme>/` с конфигами, логами, дампами;
- печатает `PASS: DHT is non-degenerate` или `FAIL`;
- печатает результат lookup и post-failure lookup (оба — через
  `SecureConn`);
- сохраняет результат проверки невырожденности в
  `results/2/<scheme>-nondegeneracy.json`.

### 5.2. Серия контрольных lookup

```bash
NODES=20 K=4 SCHEME=star RUNS=30 ./scripts/lookup.sh
NODES=20 K=4 SCHEME=ring RUNS=30 ./scripts/lookup.sh
NODES=20 K=4 SCHEME=tree RUNS=30 ./scripts/lookup.sh
NODES=20 K=4 SCHEME=multi-seed RUNS=30 ./scripts/lookup.sh
```

Результаты сохраняются в:

- `results/2/<scheme>-lookups.csv` — построчные данные;
- `results/2/<scheme>-lookups.txt` — сводка с агрегатами.

Все lookup идут через `SecureConn`; открытого режима нет.

### 5.3. Проверка невырожденности DHT

```bash
SCHEME=star NODES=20 ./scripts/check_non_degenerate.sh
```

Скрипт проверяет три критерия из ТЗ (раздел 6):

1. Не менее 80% узлов имеют `contacts < N-1`.
2. Ни у одного узла нет полного каталога.
3. Не менее 80% узлов имеют ≥2 непустых bucket.

Результат сохраняется в `results/2/<scheme>-nondegeneracy.json`.

Если число дампов не совпадает с `NODES`, скрипт завершается с
`exit 2` — это защита от ложного PASS при неполном наборе данных.

### 5.4. Bootstrap-схемы и артефакты

```bash
NODES=20 K=4 ALPHA=3 ./scripts/bootstrap_schemes.sh
./scripts/compare_bootstrap_schemes.sh
cat results/2/bootstrap-schemes/bootstrap-comparison.txt
```

Для каждой из четырёх схем (`star`, `ring`, `tree`, `multi-seed`)
скрипт `bootstrap_schemes.sh`:

1. Поднимает сеть `N=20, K=4, ALPHA=3`.
2. Ждёт готовности всех узлов.
3. Снимает initial-дампы таблиц маршрутизации.
4. Вызывает `check_non_degenerate.sh` (результат —
   `results/2/bootstrap-schemes/<scheme>-nondegeneracy.json`).
5. Копирует конфиги и дампы в
   `results/2/bootstrap-schemes/<scheme>/{configs,dumps}/`.
6. Строит `results/2/bootstrap-schemes/<scheme>/buckets.csv` с полями
   `node_id,total_contacts,nonempty_buckets,bucket_index,contacts_in_bucket`.
7. Пишет `results/2/bootstrap-schemes/<scheme>/summary.json` с полями
   `scheme`, `N`, `K`, `alpha`, `avg_contacts`, `avg_nonempty_buckets`,
   `nondegeneracy_pass`.

`compare_bootstrap_schemes.sh` сводит четыре `summary.json` в
`results/2/bootstrap-schemes/bootstrap-comparison.txt` (tab-separated,
выровнено `column -t`).

### 5.5. Сравнение форматов сериализации

```bash
./scripts/bench.sh
```

Скрипт запускает:

- `TestSerializationSizes` — размеры payload в JSON/MsgPack/CBOR;
- `BenchmarkPing_*`, `BenchmarkFindNode_*` — скорости и аллокации
  (три прогона каждый).

Бенчмарки JSON используют **реальный путь протокола**:
`protocol.EncodePayload`, `protocol.DecodePing`,
`protocol.DecodeFindNodeResponse`, а не прямой
`json.Marshal`/`json.Unmarshal`.

Результаты: `results/1/serialization-sizes.txt`,
`results/1/serialization-bench.txt`.

### 5.6. Эксперимент `STORE` / `FIND_VALUE`

```bash
# Одна схема
NODES=20 K=4 SCHEME=star RUNS=50 KILL_REPLICA=1 ./scripts/store_experiment.sh

# Все четыре схемы
for s in star ring tree multi-seed; do
  NODES=20 K=4 ALPHA=3 SCHEME=$s RUNS=50 KILL_REPLICA=1 ./scripts/store_experiment.sh
done
```

Скрипт:

1. Поднимает сеть `N = 20, K = 4`.
2. Каждый узел публикует свою запись через `-publish-self`.
3. Собирает ключи из логов.
4. При `KILL_REPLICA=1` находит в логе `store put` список
   подтвердивших (`stored_at`) и убивает **именно хранителя**
   (не владельца и не `node-01`). Жертва выбирается только среди
   ключей, у которых `stored_at` содержит ровно три shortID
   (`acks = 3`): после отказа остаётся хотя бы один живой
   удалённый хранитель.
5. Для каждого прогона поднимает reader-узел с `-get-key`,
   bootstrap через три первых узла (чтобы отказ хранителя не
   блокировал bootstrap).
6. Собирает CSV: `run,initiator,target_key,is_victim_key,success,seq,rpcs,iters,duration_ms`.
7. Печатает в summary строку
   `victim_key=<short> reads=<N> success=<M>` — прямое
   подтверждение E3-5 из сырых данных.

Все `STORE`/`FIND_VALUE` идут через `SecureConn`; открытого режима нет.

Результаты: `results/3/<scheme>-store.csv`,
`results/3/<scheme>-store.txt`.

### 5.7. pcap-сценарий (этап 4)

```bash
sudo setcap cap_net_raw,cap_net_admin+eip $(which tcpdump)   # однократно
./scripts/security_experiment.sh
```

Скрипт:

1. Поднимает два узла (`a` и `b`), `b` с `bootstrap_peers` на `a`.
2. Запускает `tcpdump -i lo -w results/4/secure.pcap` **до** старта `b`.
3. Даёт `b` 2.5 с на bootstrap и self-lookup, затем останавливает `tcpdump`.
4. Извлекает TCP-payload через `tshark -T fields -e data.data`
   (fallback — `tcpdump -A`) в `results/4/payload.bin` или
   `results/4/payload.txt`.
5. Проверяет отсутствие `"sender":`, `"target_node_id":`, `"record":`,
   `"contacts":`, `"stored":` в payload и логах.
6. Печатает `PASS: no plaintext application payload in pcap` и
   `PASS: no plaintext application payload in logs`.

`AKE_INIT`/`AKE_RESP` содержат публичные поля и допустимы в pcap;
прикладной payload после `AKEFIN` зашифрован AES-256-GCM.

### 5.8. Туннельные эксперименты (этап 5)

```bash
./scripts/tunnel_experiment.sh all        # recovery + pool + rating
./scripts/tunnel_experiment.sh recovery   # 30 прогонов отказа ретранслятора
./scripts/tunnel_experiment.sh pool       # 30 прогонов переключения пула
./scripts/tunnel_experiment.sh rating     # 5+5 прогонов random vs rating
./scripts/tunnel_experiment.sh pcap       # 21 узел + захват pcap (нужен tcpdump)
```

Артефакты сохраняются в `results/5/`:
- `tunnel-recovery.csv`, `tunnel-recovery.txt`;
- `tunnel-pool.csv`, `tunnel-pool.txt`;
- `rating-random.jsonl`, `rating-rating.jsonl`, `selector-log.jsonl`,
  `rating-comparison.txt`;
- `tunnel-relay.pcap`, `tunnel-pcap.txt`, `tunnel-pcap-init.log`.

### 5.9. Масштабированные прогоны (этап 6, `N = 20–21, K = 4`)

```bash
NODES=20 K=4 ALPHA=3 SCHEME=star RUNS=5 ./scripts/stage6_run.sh stand
NODES=20 K=4 ALPHA=3 RUNS=5 LOOKUP_RUNS=30 SCHEMES=star,ring,tree,multi-seed ./scripts/stage6_run.sh schemes
NODES=20 K=4 ALPHA=3 ./scripts/stage6_run.sh no-bootstrap
NODES=20 K=4 ALPHA=3 RUNS=5 ./scripts/stage6_run.sh failures
docker compose up -d --build
```

Артефакты сохраняются в `results/6/` (`manifest.json`, `run-*/`,
`schemes/`, `no-bootstrap/`, `failures/`).

### 5.10. Этап 7 (файлы, underlay, `tc/netem`, профиль, Sybil/Eclipse, регрессия)

```bash
NODES=20 K=4 ALPHA=3 RUNS=5 ./scripts/stage6_run.sh files
NODES=20 K=4 ALPHA=3 LOOKUP_RUNS=30 ./scripts/stage6_run.sh relay-profile
NODES=20 K=4 ALPHA=3 LOOKUP_RUNS=30 ./scripts/stage6_run.sh sybil-eclipse
./scripts/underlay_experiment.sh
sudo ./scripts/netem_experiment.sh
./scripts/stage7_regression.sh
```

Артефакты сохраняются в `results/7/` (`files/`, `underlay/`, `netem/`,
`relay-profile/`, `sybil-eclipse/`, `regression-report.json`,
`regression-summary.txt`).

### 5.11. Этап 8 (сводный эксперимент, статистика и графики)

```bash
./scripts/stage8_run.sh all
python3 scripts/stage8_analyze.py --self-test
python3 scripts/stage8_analyze.py --input results/8 --output results/8
```

Артефакты сохраняются в `results/8/` (`manifest.json`, `configs/`, `raw/`,
`tables/`, `charts/`).

---

## 6. Конфигурация

Каждый узел принимает JSON-конфиг через флаг `-config`:

```json
{
  "state_dir": "./state/node-01",
  "listen_host": "127.0.0.1",
  "listen_port": 9101,
  "bootstrap_peers": [],
  "node_id_bits": 256,
  "k_bucket_size": 4,
  "alpha": 3,
  "connect_timeout_ms": 3000,
  "read_timeout_ms": 5000,
  "ping_timeout_ms": 5000,
  "write_timeout_ms": 5000,
  "max_frame_payload": 65536,
  "protocol_version": 1,
  "log_level": "INFO",
  "ttl_seconds": 180,
  "security_enabled": true,
  "security_aead": "aes-gcm",
  "security_session_replay_lru": 1024
}
```

| Параметр | Смысл |
|---|---|
| `state_dir` | Каталог состояния узла (ключи, логи, маркеры, `dht-store.json`) |
| `listen_host`, `listen_port` | Адрес TCP-сервера |
| `bootstrap_peers` | Начальные контакты (`host`, `port`, опционально закреплённый `node_id` из 64 hex-символов для проверки в AKE, E4-2); пустой список — только для seed |
| `k_bucket_size` | Ёмкость одного k-bucket |
| `alpha` | Параллелизм итеративного lookup |
| `connect_timeout_ms` | Таймаут TCP-соединения и AKE |
| `read_timeout_ms` | Таймаут чтения кадра |
| `ping_timeout_ms` | Таймаут ожидания `PONG` |
| `write_timeout_ms` | Таймаут записи кадра |
| `max_frame_payload` | Максимальный размер payload (65536) |
| `protocol_version` | Версия протокола (1) |
| `ttl_seconds` | TTL записи DHT; переопубликование раз в `TTL/2` |
| `security_enabled` | Защищённый канал; `false` отклоняется `Validate` |
| `security_aead` | AEAD; только `"aes-gcm"` |
| `security_session_replay_lru` | Размер bounded LRU `session_id`, ≥ 1 |
| `tunnel_min_relays` | Минимальное число ретрансляторов в туннеле (по умолчанию `3`) |
| `tunnel_max_hops` | Максимальное число хопов маршрута (по умолчанию `5`) |
| `tunnel_ttl_seconds` | Время жизни туннеля в секундах (по умолчанию `120`) |
| `tunnel_ack_timeout_ms` | Таймаут подтверждения туннельного кадра (по умолчанию `3000`) |
| `tunnel_relay_rating_enabled` | Выбор ретрансляторов по рейтингу вместо случайного (`false`) |
| `tunnel_subnet_diversity` | Ограничение на совпадение подсетей ретрансляторов (`false`) |
| `tunnel_pool_size` | Размер пула активных/резервных туннелей (по умолчанию `3`) |
| `tunnel_degrade_threshold` | Порог отказов для деградации туннеля (по умолчанию `2`) |
| `results_dir` | Каталог сохранения артефактов экспериментов (`"results"`) |
| `tunnel_experiment` | Включает запись `selector-log.jsonl` (`false`) |
| `file_transfer_enabled` | Включает приём и отправку файлов поверх E2E-туннеля (`true`) |
| `file_chunk_bytes` | Размер блока файла в байтах (по умолчанию `32768`, диапазон `[1024, 49152]`) |
| `file_max_bytes` | Максимальный размер принимаемого файла в байтах (по умолчанию `10485760` = 10 МБ) |
| `file_dir` | Каталог приёма файлов (по умолчанию `state_dir/received-files`) |
| `file_timeout_ms` | Таймаут сборки файла до удаления неполного `.part` (по умолчанию `30000`) |
| `sybil_max_per_subnet` | Максимум контактов из одной подсети (`/24` IPv4, `/48` IPv6) в одном k-bucket (`0` = выкл.) |
| `lookup_disjoint_paths` | Число независимых путей итеративного lookup (`1..8`, по умолчанию `1`) |

Готовые конфиги для экспериментов генерируются автоматически
скриптами `scripts/demo.sh`, `scripts/lookup.sh`,
`scripts/bootstrap_schemes.sh`, `scripts/store_experiment.sh`
в каталоге `state-<scheme>/configs/`.

### Переопределение через переменные окружения

```bash
export SETI_STATE_DIR=./state/node-01
export SETI_LISTEN_HOST=127.0.0.1
export SETI_LISTEN_PORT=9101
export SETI_BOOTSTRAP_PEERS=127.0.0.1:9101,127.0.0.1:9102
# или с закреплением NodeID (E4-2):
# export SETI_BOOTSTRAP_PEERS=<64-hex-node-id>@127.0.0.1:9101
export SETI_K_BUCKET_SIZE=4
export SETI_ALPHA=3
export SETI_TTL_SECONDS=180
export SETI_WRITE_TIMEOUT_MS=5000
export SETI_SECURITY_ENABLED=true
export SETI_SECURITY_AEAD=aes-gcm
export SETI_SECURITY_SESSION_REPLAY_LRU=1024
export SETI_FILE_TRANSFER_ENABLED=true
export SETI_FILE_CHUNK_BYTES=32768
export SETI_FILE_MAX_BYTES=10485760
export SETI_FILE_DIR=./state/node-01/received-files
export SETI_FILE_TIMEOUT_MS=30000
export SETI_SYBIL_MAX_PER_SUBNET=1
export SETI_LOOKUP_DISJOINT_PATHS=2
```

Все значения `SETI_*` валидируются: нераспарсенное значение
(`SETI_ALPHA=abc`, `SETI_LISTEN_PORT=70000`, `SETI_BOOTSTRAP_PEERS`
без порта, `SETI_BOOTSTRAP_PEERS=127.0.0.1:abc`,
`SETI_SECURITY_ENABLED=notabool` и т. п.) возвращает ошибку из
`config.Load`, узел не стартует.

Адреса в `SETI_BOOTSTRAP_PEERS` проходят через
`netutil.ValidateHostPort`: поддерживаются IPv4, IPv6 в скобках
(`[::1]:9101`), RFC 1123 hostname; «почти IPv4» (`127.000.000.001`)
и мусор отклоняются.

---

## 7. Запуск одного узла

```bash
./bin/node -config state-star/configs/node-01.json
```

Флаги `cmd/node`:

| Флаг | Назначение |
|---|---|
| `-config` | Путь к JSON-конфигу (по умолчанию — `Default()` + env) |
| `-dump-dir` | Каталог для дампов таблицы маршрутизации |
| `-dump-interval` | Интервал периодического дампа (например, `2s`) |
| `-ready-file` | Файл-маркер готовности |
| `-lookup` | Hex `NodeID` для запуска `FIND_NODE` после bootstrap |
| `-boot-delay` | Задержка перед bootstrap (по умолчанию `200ms`) |
| `-publish-self` | Построить и опубликовать свою запись через `Put` |
| `-put-record` | Hex-encoded JSON `NodeRecord` для публикации |
| `-get-key` | Hex DHT-ключ для `FIND_VALUE` |
| `-get-alias` | Псевдоним для `GetAlias` |
| `-send-message-to` | Hex `NodeID` получателя для отправки сообщения через туннель |
| `-message-text` | Текст прикладного сообщения |
| `-require-e2e` | Требовать сквозную E2E-сессию поверх туннеля |
| `-send-file` | Путь к локальному файлу для отправки поверх E2E-туннеля (этап 7) |
| `-send-file-to` | Hex `NodeID` получателя файла (этап 7) |

Пример:

```bash
# Сначала запустите demo.sh с HOLD=1, чтобы получить конфиги
NODES=2 K=4 SCHEME=star HOLD=1 ./scripts/demo.sh

# В другом терминале запустите узел вручную
./bin/node \
  -config state-star/configs/node-02.json \
  -dump-dir /tmp/dumps \
  -dump-interval 2s \
  -ready-file /tmp/node-02.ready
```

---

## 8. Триггер lookup через файловую систему

Для запуска `FIND_NODE` без перезапуска узла используется файл-триггер
в каталоге состояния:

```bash
echo -n "6acf086a..." > state-star/node-02/lookup.trigger
```

Узел раз в 200 мс проверяет файл, выполняет lookup, пишет результат
в журнал и переименовывает файл в `lookup.done`.

---

## 9. Структура проекта

```text
seti-p2p/
├── cmd/
│   ├── node/
│   │   └── main.go
│   └── stand/
│       ├── main.go
│       ├── schemes.go
│       ├── nobootstrap_failures.go
│       ├── stage7_files.go
│       ├── stage7_profile.go
│       ├── stage7_sybil.go
│       ├── stage8_suite.go
│       └── perturb.go
├── experiments/
│   ├── menu.sh
│   └── experiments.md
├── docs/
│   ├── Architecture.md
│   ├── Protocol.md
│   ├── Tunnel protocol.md
│   ├── Node record.md
│   ├── Threat model.md
│   ├── Serialization comparison.md
│   ├── Stage 7 experiment plan.md
│   ├── Stage 8 experiment plan.md
│   ├── Stage 8 results.md
│   ├── Traceability matrix.md
│   └── sprints/
│       ├── 1.md
│       ├── 2.md
│       ├── 3.md
│       ├── 4.md
│       ├── 5.md
│       ├── 6.md
│       ├── 7.md
│       ├── 8.md
│       └── 9.md
├── internal/
│   ├── config/
│   ├── identity/
│   ├── netutil/
│   ├── protocol/
│   ├── routing/
│   ├── transport/
│   ├── security/
│   ├── dht/
│   ├── store/
│   ├── node/
│   │   └── (вкл. file.go, app.go, tunnel*.go, lookup.go, ...)
│   └── tunnel/
├── scripts/
│   ├── demo.sh
│   ├── lookup.sh
│   ├── bench.sh
│   ├── check_non_degenerate.sh
│   ├── bootstrap_schemes.sh
│   ├── compare_bootstrap_schemes.sh
│   ├── store_experiment.sh
│   ├── security_experiment.sh
│   ├── tunnel_experiment.sh
│   ├── stage6_run.sh
│   ├── underlay_experiment.sh
│   ├── netem_experiment.sh
│   ├── stage7_regression.sh
│   ├── stage8_run.sh
│   ├── stage8_analyze.py
│   ├── run_all_tests.sh
│   ├── acceptance.sh
│   └── make_release_bundle.sh
├── .github/
│   └── workflows/
│       └── ci.yml
├── results/
│   ├── 1/
│   │   ├── serialization-bench.txt
│   │   └── serialization-sizes.txt
│   ├── 2/
│   │   ├── bootstrap-schemes/
│   │   │   ├── bootstrap-comparison.txt
│   │   │   ├── star/
│   │   │   ├── ring/
│   │   │   ├── tree/
│   │   │   ├── multi-seed/
│   │   │   ├── star-nondegeneracy.json
│   │   │   ├── ring-nondegeneracy.json
│   │   │   ├── tree-nondegeneracy.json
│   │   │   └── multi-seed-nondegeneracy.json
│   │   ├── star-lookups.csv
│   │   ├── ring-lookups.csv
│   │   ├── tree-lookups.csv
│   │   └── multi-seed-lookups.csv
│   ├── 3/
│   │   ├── star-store.csv
│   │   ├── ring-store.csv
│   │   ├── tree-store.csv
│   │   ├── multi-seed-store.csv
│   │   ├── star-store.txt
│   │   ├── ring-store.txt
│   │   ├── tree-store.txt
│   │   └── multi-seed-store.txt
│   ├── 4/
│   │   ├── secure.pcap
│   │   ├── payload.bin   (при наличии tshark)
│   │   ├── payload.txt   (fallback)
│   │   └── tcpdump.err
│   ├── 5/
│   │   ├── selector-log.jsonl
│   │   ├── rating-random.jsonl
│   │   ├── rating-rating.jsonl
│   │   ├── rating-comparison.txt
│   │   ├── tunnel-recovery.csv
│   │   ├── tunnel-recovery.txt
│   │   ├── tunnel-pool.csv
│   │   ├── tunnel-pool.txt
│   │   ├── tunnel-relay.pcap
│   │   ├── tunnel-pcap.txt
│   │   └── tunnel-pcap-init.log
│   ├── 6/
│   │   ├── manifest.json
│   │   ├── run-20261217-141604-star-n20/
│   │   ├── schemes/
│   │   ├── no-bootstrap/
│   │   └── failures/
│   ├── 7/
│   │   ├── files/
│   │   ├── underlay/
│   │   ├── netem/
│   │   ├── relay-profile/
│   │   ├── sybil-eclipse/
│   │   ├── regression-report.json
│   │   └── regression-summary.txt
│   ├── 8/
│   │   ├── manifest.json
│   │   ├── configs/
│   │   ├── raw/
│   │   ├── tables/
│   │   └── charts/
│   └── 9/
│       ├── test-report.json
│       ├── test-summary.txt
│       ├── acceptance-*/
│       ├── SHA256SUMS.txt
│       └── release-manifest.json
├── tests/
│   ├── unit/
│   │   ├── ake_test.go
│   │   ├── bucket_test.go
│   │   ├── config_test.go
│   │   ├── config_stage7_test.go
│   │   ├── file_transfer_test.go
│   │   ├── find_value_validation_test.go
│   │   ├── frame_test.go
│   │   ├── identity_test.go
│   │   ├── negative_post_ake_test.go
│   │   ├── negative_test.go
│   │   ├── netutil_test.go
│   │   ├── pong_validation_test.go
│   │   ├── protocol_test.go
│   │   ├── routing_test.go
│   │   ├── rpc_timeout_test.go
│   │   ├── secure_conn_test.go
│   │   ├── security_helpers_test.go
│   │   ├── store_record_test.go
│   │   ├── store_stage3_fixes_test.go
│   │   ├── store_test.go
│   │   ├── sybil_eclipse_test.go
│   │   └── tunnel_*_test.go
│   └── integration/
│       ├── address_update_test.go
│       ├── alias_test.go
│       ├── app_message_test.go
│       ├── bootstrap_pinning_test.go
│       ├── dht_ops_test.go
│       ├── e2e_test.go
│       ├── file_transfer_test.go
│       ├── helpers_test.go
│       ├── lookup_stop_test.go
│       ├── negative_sender_test.go
│       ├── observe_async_test.go
│       ├── observe_test.go
│       ├── relay_profile_test.go
│       ├── republish_test.go
│       ├── security_negative_test.go
│       ├── security_test.go
│       ├── stage6_no_bootstrap_test.go
│       ├── store_test.go
│       ├── sybil_eclipse_test.go
│       └── tunnel_*_test.go
├── Dockerfile
├── docker-compose.yml
├── docker-compose.underlay.yml
├── requirements-analysis.txt
├── .gitignore
├── go.mod
├── go.sum
├── USERGUIDE.md
├── PASSPORT.md
├── AI-DECLARATION.md
└── README.md
```

Артефакты запуска (`state-*/`, `bin/`, `*.log`, `*.key`,
`identity.pub`, `*.tmp`, `*.swp`) в `.gitignore`.
Каталог `results/` **не исключается**: артефакты экспериментов
хранятся в репозитории.

---

## 10. Тестирование

### Unit-тесты

```bash
go test ./tests/unit/... -v
go test ./internal/security/... -v
```

Покрывают:

- кадрирование: round-trip, поток 100 кадров со случайным разбиением,
  завышенная длина, неверная версия, payload переменной длины;
- сервер: выживание при ошибках (`TestServerSurvives*`), partial header,
  bad → good на одном соединении;
- идентичность: устойчивость `NodeID`, соответствие ключу, сверка
  `priv.Public()` с загруженным `pub`, отклонение рассинхронизированных
  `identity.key`/`identity.pub`, падение `node.New`;
- адреса: `TestValidateHostPortIPv4`, `TestValidateHostPortIPv6`,
  `TestValidateHostPortIPv6Unbracketed`, `TestValidateHostPortHostname`,
  `TestValidateHostPortRejects`;
- payload: round-trip всех типов, строгая валидация;
- XOR-метрика и k-bucket: вставка, `Touch`, `LRU`, `ReplaceLRU`,
  `Remove`;
- `RoutingTable`: полный bucket с живым LRU, с мёртвым LRU,
  отклонение self-контакта, `TouchVerified`, обновление адреса;
- `FromWire`: accept valid, bad DER, `NodeID` mismatch, mismatched
  key+NodeID, short/long `NodeID`, bad algorithm, empty host, zero port;
- `PONG`: валидация в `pingContact`;
- `NodeRecord`: канонизация, подпись, `Validate`;
- локальное хранилище: `Put`/`Get`, откат версии, TTL, персистентность;
- `dht.FindValue.Run`: `TestFindValueRejectsExpiredRemoteRecord`;
- конфигурация: `TestConfigValidateRejects`, `TestConfigLoad*`,
  `TestConfigSecurityDefaults`, `TestConfigValidateRejectsBadSecurity`,
  `TestConfigLoadRejectsInvalidEnvSecurity`;
- **AKE и SecureConn (этап 4):** `TestAKEHandshakeSuccess`,
  `TestAKEWrongPeerID`, `TestAKETamperedInitRejected`,
  `TestAKEReplayedSessionIDRejected`, `TestTranscriptCanonical`,
  `TestTranscriptHasDomainPrefix`, `TestSessionReplayCache`,
  `TestTestVectors`, `TestSecureConnRoundTrip`,
  `TestSecureConnTamperedCiphertext`, `TestSecureConnReplayRejected`,
  `TestSessionCloseRejectsOps`, `TestNoPayloadInLogs`,
  `TestSecureConnDeliversMismatchedRequestID`,
  `TestServerHandshakeTimeout`;
- **внутренний тест `internal/security`:** `TestSessionCounterExhausted`
  (прямой доступ к приватным полям `Session`, `package security`);
- **туннель (этап 5):** `tunnel_route_test.go`, `tunnel_fsm_test.go`,
  `tunnel_messages_test.go`, `tunnel_profile_test.go`,
  `tunnel_selector_test.go`, `tunnel_selector_log_test.go`,
  `tunnel_dedup_test.go`;
- **доработки этапов 1–4:** `rpc_timeout_test.go`
  (`TestRPCCallRespectsShortContextDeadline`),
  `negative_post_ake_test.go` (`TestServerSurvivesPostAKEUnknownType`,
  `TestServerSurvivesPostAKEBadPayload`,
  `TestServerSurvivesSingleConnOverload`),
  `TestNodeIDTestVector` (`identity_test.go`),
  `store_stage3_fixes_test.go` (`TestStoreEqualSeqDifferentContentRejected`,
  `TestAliasConflictTwoOwners`, `TestValidateRejectsOversizedRecord`);
- **расширения (этап 7):** `config_stage7_test.go`
  (`TestConfigStage7Defaults`, `TestConfigStage7ValidateRejectsInvalid`,
  `TestConfigStage7EnvOverrides`), `file_transfer_test.go`
  (`TestSanitizeFileName`, `TestFileTransferNegativeAndDedup`),
  `sybil_eclipse_test.go` (`TestSybilSubnetQuotaLimitsBucketCapture`).

### Integration-тесты

```bash
go test ./tests/integration/... -v
```

Покрывают:

- `TestBootstrapAndLookup` — `smoke_N5_K3` и `advanced_N20_K4`;
- `TestSeedFailureDoesNotBlockLookup`;
- `TestLookupDistinguishesDiscoveredAndResponded`,
  `TestLookupDoesNotQueryFailed`, `TestLookupStopsOnRespondedKClosest`,
  `TestLookupSuccessWithDeadIntermediate`;
- `TestPingRejectsBadSenderContact`, `TestFindNodeRejectsBadSenderContact`,
  `TestPingRejectsBadSenderAndClosesConn`;
- `TestPingDoesNotBlockOnLRUCheck`, `TestBackgroundLRUCheckLimited`,
  `TestObservePromotesAliveLRUAsync`, `TestObserveReplacesDeadLRUAsync`;
- `TestObservePromotesAliveLRU`, `TestObserveReplacesDeadLRU`,
  `TestObserveTouchDoesNotPing`, `TestObserveAddToNonFullBucketDoesNotPing`;
- `TestNodeObserveUpdatesAddressAfterPing`,
  `TestNodeObserveKeepsOldAddressIfNewUnreachable`;
- `TestStoreThenFindValue`, `TestFindValueMissReturnsContacts`,
  `TestStoreRejectsRollbackOverNetwork`, `TestStorePersistsAcrossRestart`,
  `TestFindValueDropsInvalidStoredRecord`;
- `TestPutThenGetAcrossNodes`, `TestGetAfterReplicaFailure`,
  `TestPutLocalOnlyOnThreeNodes`, `TestPutReplicasByXOR`,
  `TestPutOwnerLocalEvenIfNotInReplicaSet`,
  `TestGetRejectsExpiredRemoteRecord`;
- `TestPutAliasThenGetByAlias`, `TestAliasLastWriterWins`,
  `TestPutAliasRejects*`, `TestGetAlias*`;
- `TestRepublishExtendsTTL`, `TestStopSavesFinalStoreState`;
- **security (этап 4):** `TestSecureDHTRegression`,
  `TestSecurityNegative_DHTRecordRollback`,
  `TestSecurityNegative_ExpiredRecord`,
  `TestSecurityNegative_RecordTampered`,
  `TestBootstrapPinnedNodeID` (`bootstrap_pinning_test.go`);
- **туннель (этап 5):** `TestTunnelBuildAndSend`,
  `TestTunnelE2EHandshake`, `TestSendMessageE2E`,
  `TestTunnelRecovery`, `TestSelectorLogWritten`, `TestTunnelPool`;
- **масштабирование (этап 6):** `TestNoBootstrapFindNodeAndFindValue`
  (`stage6_no_bootstrap_test.go`);
- **расширения (этап 7):** `file_transfer_test.go`
  (`TestSendFileE2EMultipleSizes`), `relay_profile_test.go`
  (`TestRelayRatingAvoidsFailedRelays`), `sybil_eclipse_test.go`
  (`TestDisjointLookupPathsMitigatesEclipse`).

### Бенчмарки

```bash
go test ./internal/protocol/ -bench . -benchmem -run '^$' -count=3
```

### Все тесты одной командой

```bash
go test ./... -count=1
```

При `go test -short ./tests/integration/...` пропускаются длинные
тесты (`TestRepublishExtendsTTL`, `TestStopSavesFinalStoreState`),
но `dht_ops_test.go`, `e2e_test.go` и security-тесты **всегда** идут
с `N = 20, K = 4` (без `-short`-вариантов).

---

## 11. Документация

- **`USERGUIDE.md`** — руководство пользователя: требования, сборка,
  запуск узлов, полный справочник CLI-флагов и `SETI_*`, триггер
  `lookup.trigger`, типовые сценарии и диагностика ошибок.
- **`docs/Traceability matrix.md`** — матрица прослеживаемости
  «требование ТЗ / чек-листа — код — тест — артефакт результата».

- **`docs/Architecture.md`** — модульная структура, слои, ключевые
  инженерные решения, ограничения, задел на этап 5.
- **`docs/Protocol.md`** — формат кадра, типы сообщений, схемы payload
  (включая `AKE_*`), правила `NodeID`, устройство `RoutingTable`,
  алгоритм lookup, схемы bootstrap, `STORE`/`FIND_VALUE`,
  `NodeRecord`, IPv6 в адресах, `LocalStored`, AKE и защищённый кадр
  (§16.7), DoS-устойчивость AKE (§16.7.6).
- **`docs/Node record.md`** — формат подписанной адресной записи,
  канонизация, подпись, TTL, псевдонимы, ограничения модели.
- **`docs/Threat model.md`** — модель угроз этапа 4: перехват,
  MITM, подмена ключа/кадра, replay, подмена и откат DHT-записи,
  отказ ретранслятора, DoS на AKE; явные ограничения.
- **`docs/Serialization comparison.md`** — сравнение JSON, MessagePack,
  CBOR с числами по размеру, скорости и аллокациям.
- **`docs/Tunnel protocol.md`** — спецификация туннельного протокола
  (кадры `0x0C`–`0x13`, `Route`, FSM, E2E поверх `TunnelConn`, выбор
  ретрансляторов, пул и восстановление).
- **`docs/sprints/1.md`**, **`docs/sprints/2.md`**,
  **`docs/sprints/3.md`**, **`docs/sprints/4.md`**,
  **`docs/sprints/5.md`**, **`docs/sprints/6.md`**,
  **`docs/sprints/7.md`**, **`docs/sprints/8.md`** — отчёты по этапам с таблицами
  «требование → где реализовано».
- **`docs/Stage 7 experiment plan.md`** — план расширений, гипотезы и
  критерии успешности этапа 7.
- **`docs/Stage 8 experiment plan.md`** и **`docs/Stage 8 results.md`** —
  формальный план сводного эксперимента (S1–S11) и черновик раздела
  результатов, таблиц, графиков и ограничений для пояснительной записки.

---

## 12. Результаты этапов 1–2

### Невырожденность DHT (`N=20, K=4, ALPHA=3`)

| Схема | `contacts < N-1` | full catalog | `buckets ≥ 2` | avg contacts | avg non-empty buckets | Вердикт |
|---|---|---|---|---|---|---|
| `star` | 20/20 | 0 | 18/20 | 4.65 | 2.85 | PASS |
| `ring` | 20/20 | 0 | 17/20 | 5.05 | 2.70 | PASS |
| `tree` | 20/20 | 0 | 16/20 | 4.85 | 2.95 | PASS |
| `multi-seed` | 20/20 | 0 | 18/20 | 5.05 | 2.85 | PASS |

Артефакты: `results/2/bootstrap-schemes/bootstrap-comparison.txt`,
`results/2/bootstrap-schemes/<scheme>/{configs,dumps,buckets.csv,summary.json}`,
`results/2/bootstrap-schemes/<scheme>-nondegeneracy.json`.

### Серия lookup (30 запросов на схему)

| Схема | Success | avg rpcs | avg iters | median duration |
|---|---|---|---|---|
| `star` | 30/30 | 5.70 | 1.93 | 1.00 ms |
| `ring` | 30/30 | 5.03 | 1.70 | 1.00 ms |
| `tree` | 30/30 | 5.47 | 1.83 | 1.00 ms |
| `multi-seed` | 30/30 | 5.67 | 1.90 | 1.00 ms |

Все 120 lookup завершились успешно. Диапазон RPC (3–9) и итераций
(1–3) соответствует Kademlia с `ALPHA=3`, `K=4`.
Артефакты: `results/2/<scheme>-lookups.csv`,
`results/2/<scheme>-lookups.txt`.

### Отказ seed

Во всех схемах после убийства `node-01` повторный lookup между
`node-02` и `node-03` даёт `success=true`.

---

## 13. Результаты этапа 3

### `store_experiment.sh` на `N=20, K=4, R=3, KILL_REPLICA=1, RUNS=50`

| Схема | Success | avg rpcs | avg iters | avg duration | median duration | `victim_key` reads / success | `non_victim` reads / success |
|---|---:|---:|---:|---:|---:|---|---|
| `star` | 49/50 | 7.02 | 2.49 | 1.20 ms | 1.00 ms | 27 / 27 (100%) | 23 / 22 (96%) |
| `ring` | 49/50 | 7.90 | 2.80 | 1.18 ms | 1.00 ms | 25 / 25 (100%) | 25 / 24 (96%) |
| `tree` | 50/50 | 7.12 | 2.56 | 1.12 ms | 1.00 ms | 26 / 26 (100%) | 24 / 24 (100%) |
| `multi-seed` | 39/50 | 7.95 | 2.74 | 1.41 ms | 2.00 ms | 25 / 15 (60%) | 25 / 24 (96%) |

Столбец `is_victim_key` в CSV (`1`, если `target_key == VICTIM_KEY`)
позволяет автоматически подсчитать, сколько раз читался ключ убитого
хранителя и сколько из этих чтений были успешными. В summary
печатается строка `victim_key=<short> reads=<N> success=<M>`.

Артефакты: `results/3/<scheme>-store.csv`,
`results/3/<scheme>-store.txt`.

### `TestRepublishExtendsTTL`

`TTL = 4 с`, `republishInterval = 2 с`. Через 5 секунд после
`PutLocal` запись жива, `ExpiresAt` сдвинут вперёд, `SequenceNumber`
увеличен. При `N=2` лог показывает `replicas=1 acks=1 success=false
local_stored=true`.

### `TestStopSavesFinalStoreState`

Узел с `TTL = 4 с`, `republishInterval = 2 с`. Через 3 секунды после
`PutLocal` `republishOnce` срабатывает, `SequenceNumber` увеличивается.
Затем `Stop()`: `cancel → bgWG.Wait → closeConns → connWG.Wait →
SaveToDisk`. После рестарта из того же `StateDir` `StoreGet` возвращает
**последнюю** версию.

### Псевдонимы

- `PutAlias` / `GetAlias` на `N = 20`: `alice` → `ALICE` → `alice`,
  `source=remote`.
- `TestAliasLastWriterWins` подтверждает локальный last-writer-wins
  на стороне хранителя.
- `PutAlias` отклоняет чужую запись (`ErrAliasNotOwn`), запись
  с уже установленным `alias` (`ErrAliasAlreadySet`) и запись,
  не прошедшую `Validate`.

---

## 14. Результаты этапа 4

### `security_experiment.sh`

На `N=2` (узлы `a` и `b`), `tcpdump -i lo`:

```
pcap packets: 28
PASS: no plaintext application payload in pcap
PASS: no plaintext application payload in logs
```

`AKE_INIT`/`AKE_RESP` содержат публичные поля (`node_id`,
`identity_public_key`, X25519 pubkey, nonce, `session_id`) и допустимы
в pcap; прикладной payload после `AKEFIN` не виден ни в pcap, ни в
логах. Артефакты: `results/4/secure.pcap`, `results/4/payload.bin`
(или `results/4/payload.txt`), `results/4/tcpdump.err`.

### Регрессия DHT через защищённые сессии

```bash
NODES=5 K=3 SCHEME=star RUNS=3 ./scripts/lookup.sh
NODES=5 K=3 SCHEME=star RUNS=3 KILL_REPLICA=0 ./scripts/store_experiment.sh
```

- `lookup.sh`: `summary: 3/3 successful`, avg rpcs=3.00, avg iters=1.00,
  median 1.00 ms;
- `store_experiment.sh`: `summary: 3/3 successful`, avg rpcs=4.33,
  avg iters=2.00, median 1.00 ms.

Все RPC идут через `SecureConn`; открытого режима нет.

### Negative suite

`tests/unit/ake_test.go`:

- `TestAKEWrongPeerID` — неверный ожидаемый `NodeID`;
- `TestAKETamperedInitRejected` — подмена поля handshake ломает
  подпись;
- `TestAKEReplayedSessionIDRejected` — повтор `session_id`
  отвергается;
- `TestSecureConnTamperedCiphertext` — подмена байта ciphertext;
- `TestSecureConnReplayRejected` — повтор кадра в текущей сессии;
- `TestSessionCounterExhausted` — исчерпание счётчика в `Seal`/`Open`
  отвергается (внутренний тест `internal/security`);
- `TestNoPayloadInLogs` — payload не попадает в лог;
- `TestServerHandshakeTimeout` — молчащее TCP-соединение закрывается
  сервером через `connect_timeout_ms`.

`tests/integration/security_negative_test.go`:

- `TestSecurityNegative_DHTRecordRollback` — откат
  `sequence_number` не применяется;
- `TestSecurityNegative_ExpiredRecord` — истёкшая запись не
  возвращается;
- `TestSecurityNegative_RecordTampered` — запись с испорченным байтом
  подписи не сохраняется.

---

## 15. Результаты этапа 5

| Сценарий | Результат | Артефакты |
|---|---|---|
| Восстановление после отказа ретранслятора (E5-6) | `30/30 delivered`, `30/30 recovered`, `rtt_ms`: 11–14 мс (медиана 12 мс) | `results/5/tunnel-recovery.csv`, `tunnel-recovery.txt` |
| Пул туннелей и переключение без прямого fallback (E5-8) | `30/30 delivered`, `30/30 switched`, `standby_count=3`, `rtt_ms`: 4–16 мс (медиана 6 мс) | `results/5/tunnel-pool.csv`, `tunnel-pool.txt` |
| Выбор кандидатов `random` vs `rating` (E5-7) | `random: 5`, `rating: 5` (`mode=random`/`mode=rating`, `n=20`, `k=4`, `alpha=3`) | `results/5/rating-random.jsonl`, `rating-rating.jsonl`, `selector-log.jsonl`, `rating-comparison.txt` |
| Захват pcap на 21-узловом стенде (E5-4) | `PASS: no plaintext application payload in pcap` (16 275 байт, 70 пакетов) | `results/5/tunnel-relay.pcap`, `tunnel-pcap.txt`, `tunnel-pcap-init.log` |

Все тесты (`go test ./... -count=1`) зелёные: `internal/protocol`,
`internal/security`, `tests/unit`, `tests/integration`.

---

## 16. Результаты этапа 6 (`N = 20–21, K = 4, ALPHA = 3, R = 3`)

- **Стенд и сходимость (E6-1):** `5/5` (`converged=true`, `round1=100%`, `round2=100%`, `contacts=201->214`, `drift=6.47%`, `duration=12065ms`) — `results/6/run-20261217-154554-star-n20/`.
- **4 bootstrap-схемы (E6-2, E6-3, E6-4, E6-7):** `star`, `ring`, `tree`, `multi-seed` — `config-diff-check.json` (`identical=true`), `nondegeneracy=PASS` на всех 4 схемах, `30/30` (120/120) контрольных lookup через промежуточный узел (`rpcs_avg` `6.37–6.87`, `iters_avg` `2.17–2.30`, медиана `3.00 мс`, p95 `4.00–5.00 мс`) — `results/6/schemes/comparison.csv`.
- **Работа без bootstrap (E6-5):** после остановки seed `FIND_NODE 10/10`, `FIND_VALUE 10/10` — `results/6/no-bootstrap/`.
- **Инъекции 3 отказов (E6-6):** `keeper_failure 5/5` (медиана `3.0 мс`), `lookup_candidate_failure 5/5` (`3.0 мс`), `relay_failure 5/5` (`26.0 мс`, `recovered=true`, `direct_fallback=false`) — `results/6/failures/`.
- **Итоговый манифест (E6-8):** `results/6/manifest.json`.

---

## 17. Результаты этапа 7

- **Регрессия (E7-1):** `./scripts/stage7_regression.sh` — все 4 пакета `PASS`:
  `internal/protocol` (`0.004s`), `internal/security` (`0.005s`),
  `tests/unit` (`4.186s`), `tests/integration` (`47.733s`) →
  `results/7/regression-report.json`, `results/7/regression-summary.txt`.
- **Передача файлов (E7-4):** 20/20 `sha256_ok=true` поверх 3 ретрансляторов + E2E
  (`results/7/files/file-transfer.csv`, `file-transfer-summary.txt`):
  - `1 KiB`: `5/5`, медиана `13.0 мс`, goodput `76.9 KiB/s`, overhead `0.804`;
  - `64 KiB`: `5/5`, медиана `23.0 мс`, goodput `2 782.6 KiB/s`, overhead `0.344`;
  - `256 KiB`: `5/5`, медиана `76.0 мс`, goodput `3 368.4 KiB/s`, overhead `0.341`;
  - `1 MiB`: `5/5`, медиана `280.0 мс`, goodput `3 657.1 KiB/s`, overhead `0.340`.
- **Ограниченный underlay (E7-5):** 3 изолированные внутренние Docker-сети
  (`net_a`, `net_b`, `net_c`) и шлюзы `gateway-ab`, `gateway-bc`; матрица
  `results/7/underlay/reachability-matrix.csv` подтверждает 3 `REACHABLE` и
  3 `UNREACHABLE` пары.
- **Деградация `tc/netem` (E7-6):** 4 профиля с безопасной очисткой `trap`
  (`tc qdisc show dev lo` → `noqueue`, `results/7/netem/netem-summary.txt`):
  - `baseline`: lookup `30/30` (med `3.00 мс`, p95 `4.00 мс`), file 64 KiB `5/5` (`2 782.6 KiB/s`);
  - `delay_25ms` (`delay 25ms 5ms`): lookup `30/30` (`332.00 / 488.65 мс`), file `5/5` (`17.1 KiB/s`);
  - `loss_2pct` (`delay 10ms loss 2%`): lookup `30/30` (`424.00 / 1 422.35 мс`), file `5/5` (`19.1 KiB/s`);
  - `degraded` (`delay 50ms 10ms loss 5%`): lookup `30/30` (`1 797.50 / 2 922.20 мс`), file `3/5` (`5.9 KiB/s`).
- **Профилирование ретрансляторов (E7-7):** при 6 отказавших ретрансляторах
  (`N = 21, K = 4`, 30 попыток на режим, `results/7/relay-profile/comparison.txt`)
  `random` дал `2/30` (`6.7%`, доля выбора отказавших `50.0%`, `2.0 / 3.1 / 9.8 мс` — быстрый отказ),
  `rating` дал **`30/30` (`100%`)**, доля выбора отказавших **`0.0%`** (`13.0 / 12.7 / 14.0 мс`).
- **Sybil/Eclipse (E7-8):** `results/7/sybil-eclipse/summary.txt` —
  subnet-квота снизила захват k-bucket со `100.0%` до **`25.0%`**;
  независимые пути `lookup_disjoint_paths=2` повысили успешность Eclipse lookup
  с `18/30` (`60.0%`) до `19/30` (`63.3%`), а при точечном затмении top-`k` цели
  (`TestDisjointLookupPathsMitigatesEclipse`) находят цель при полной блокировке `disjoint=1`.

---

## 18. Результаты этапа 8

- **Манифест и сырые данные (E8-2, E8-3):** `results/8/manifest.json` (`experiment_id = stage8-20261218-145146-n20-k4`, `seed = 20261217`, `N=20`, `K=4`, `ALPHA=3`, `R=3`, `timeouts_ms`: connect 3000, read/ping/write 5000, tunnel_ack 3000, file 30000; `24` артефакта с `sha256` + `raw/security_negative.json`, `14/14 PASS`; `git_commit = "unknown"` — прогон вне корня репозитория).
- **Bootstrap (`5/5` сходимость × 4 схемы, `120/120` lookup):** `star` `rpcs 6.57`, `iters 2.20`, `med 3.00 мс`, `p95 4.00 мс`; `ring` `6.53 / 2.23 / 3.00 / 5.00`; `tree` `6.63 / 2.23 / 3.00 / 4.00`; `multi-seed` `6.83 / 2.30 / 3.00 / 4.55`; `avg_contacts` `8.20 / 10.25 / 8.65 / 8.80`; `avg_buckets` `4.40 / 4.35 / 4.25 / 4.40`; медиана сходимости `11 833–12 068 мс` (`n=5`). Различия между схемами в пределах `0.3` RPC и `1.5 мс` `p95`.
- **Сообщения (`n=30`, `30/30`):** `tunnel_build_ms` медиана `16.02 мс` (`mean 16.23`, `p95 17.90`), `first_message_ms` `22.81 мс` (`mean 22.93`, `p95 24.56`), `established_message_ms` `6.36 мс` (`mean 6.48`, `p95 7.27`) — в 3.6× быстрее на установленной E2E-сессии.
- **Отказы (`n=10`):** хранитель `10/10` (`find_value_duration_ms` med `5.00`, mean `4.70`, max `6.00`), кандидат lookup `10/10` (`find_node_duration_ms` med `4.00`, mean `3.90`, max `5.00`), ретранслятор: `detect_ms` `1.71–1.95 мс`; `pool_switch` `10/10` (`detect 1.95 / switch 6.55 / total 8.71 мс`) против `rebuild` `9/10` (`detect 1.71 / recovery 22.27 / total 24.22 мс`) — переключение пула в 3.4× быстрее перестроения.
- **Файлы (`20/20 SHA-256 OK`):** `1 KiB` `13.0 мс / 76.9 KiB/s / overhead 0.805`; `64 KiB` `24.0 / 2 666.7 / 0.344`; `256 KiB` `76.0 / 3 368.4 / 0.341`; `1 MiB` `279.0 / 3 670.2 / 0.340`; рост goodput в 47.7×.
- **Профиль (`n=30`):** `random` `1/30` (`3.3%`, выбор отказавших `64.4%`, `dur_med 0.0` — быстрый отказ) vs `rating` `30/30` (`100.0%`, `0.0%`, `13.0 / 13.1 / 14.0 мс`).
- **Sybil/Eclipse:** захват bucket `100.0% → 25.0%`; Eclipse lookup `17/30 (56.7%) → 27/30 (90.0%)`; рост RPC `4.87 → 14.33` (в 2.9×).
- **Анализ и графики (E8-4, E8-5, E8-7, E8-8):** `scripts/stage8_analyze.py` (`--self-test PASS`, проверен чистый повтор генерации `results/8/tables/` и `results/8/charts/`); `p95` только при `n >= 20`, `p99` не приводится, `outliers_iqr` без удаления выбросов; 6 графиков (`fig1..fig6`, PNG 300 DPI + SVG).

---

## 19. Ограничения

- **Loopback-развёртывание.** Нулевые задержки, отсутствие реальных
  сетевых эффектов. Метрики времени (1 мс) не переносятся на реальные
  сети без поправки. `AKE` на loopback почти не влияет на тайминги,
  но в реальной сети добавит X25519 + Ed25519 на каждое соединение.
- **AKE_INIT/AKE_RESP открыты.** Содержат только публичные поля
  (`NodeID`, DER SPKI, X25519 pubkey, nonce, `session_id`) и
  допустимы в pcap.
- **Компрометация identity-ключа.** Позволяет выдать себя за узел в
  будущих сессиях; прошлые сессии защищены эфемерными X25519.
- **Нет глобальной согласованности.** Локальный last-writer-wins по
  `sequence_number` на каждом хранителе; anti-entropy отсутствует.
- **Ограниченная защита от Sybil/Eclipse.** Квота `sybil_max_per_subnet`
  ограничивает захват k-bucket из одной подсети (`/24` IPv4 / `/48` IPv6), а
  `lookup_disjoint_paths >= 2` смягчает Eclipse-изоляцию lookup, но
  распределённый атакующий со множеством независимых подсетей остаётся вне модели.
- **Нет защиты от захвата псевдонимов.** Любой узел может опубликовать
  запись по любому ключу `SHA-256("alias:" || x)`.
- **Нет NAT traversal.** Работает только в loopback/LAN.
- **Случайность `NodeID`.** Каждый прогон генерирует новые ключи,
  поэтому структура XOR-распределения меняется. Учтено: серии из
  50 наблюдений.
- **`TestBackgroundLRUCheckLimited`** использует «немой» TCP-listener
  и синтетический контакт (`NodeID` от `b`, порт от listener'а) —
  тестовая конструкция, а не сценарий рабочей сети.
- **IPv6 поддерживается** в скобках (`[::1]:9101`); unbracketed IPv6
  (`::1:9101`) отклоняется, IPv4-mapped IPv6 (`::ffff:127.0.0.1`)
  нормализуется в IPv4.
- **`multi-seed` при `KILL_REPLICA=1`.** Жертвой может стать seed-узел
  (`node-02..node-04`); victim 60% — ограничение модели `multi-seed`,
  не дефект `FIND_VALUE`.
- **`outliers_iqr` при IQR=0.** В `summary_stats.md` при `IQR=0`
  (`S2 lookup (star)` `outliers_iqr=10`, `S6 pool_switch switch_ms=0`
  `outliers_iqr=1`, `S7 1 MiB` `outliers_iqr=2`) формально в «выбросы»
  попадают значения ≠ медианы; выбросы не удаляются, все наблюдения
  участвуют в статистике.

Полная модель угроз — `docs/Threat model.md`.

---

## 20. Дальнейшие этапы

- **Этап 10.** Финальная защита: живая демонстрация из чистого клона по
  тегу `v1.0-final`, ответы на вопросы и меню возмущений.

Архитектура готова к этим расширениям без переписывания базовых
модулей.
