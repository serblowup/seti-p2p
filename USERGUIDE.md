# Руководство пользователя seti-p2p (`USERGUIDE.md`)

**Версия:** этапы 1–9 (продвинутый уровень: `N = 20–21`, `K = 4`, `ALPHA = 3`, `R = 3`, 3 ретранслятора, собственный AKE + AES-256-GCM, передача файлов с SHA-256).

---

## 1. Требования к окружению

| Компонент | Минимальная версия | Назначение |
|---|---|---|
| **Go** | `1.27` (`go.mod`: `go 1.27.0`) | Сборка `bin/node`, `bin/stand` и запуск тестов |
| **bash** | `4.0+` | Скрипты экспериментов, регрессии и приёмки |
| **jq** | `1.6+` | Разбор JSON-дампов таблиц маршрутизации |
| **Python 3** + `matplotlib` | `3.10+`, `matplotlib>=3.8` | Статистический анализ и построение графиков (`scripts/stage8_analyze.py`) |
| **Docker** + `docker compose v2` *(опц.)* | актуальный | Контейнерный стенд (`docker-compose.yml`) и ограниченный underlay (`docker-compose.underlay.yml`) |
| **tcpdump** / **tshark** *(опц.)* | актуальный | Захват и проверка pcap (`security_experiment.sh`, `tunnel_experiment.sh pcap`) |
| **tc** (`iproute2`) + `sudo` *(опц., Linux)* | актуальный | Управляемая деградация канала (`scripts/netem_experiment.sh`) |

---

## 2. Сборка и проверка установки

```bash
git clone https://github.com/serblowup/seti-p2p
cd seti-p2p
go build -o bin/node ./cmd/node
go build -o bin/stand ./cmd/stand
```

Полная проверка форматирования, статического анализа и всех unit-/integration-/negative-тестов одной командой:

```bash
./scripts/run_all_tests.sh
```

Отчёты сохраняются в `results/9/test-report.json` и `results/9/test-summary.txt`.

---

## 3. Быстрый приёмочный запуск (ТЗ §19, §23)

Одна команда для проверки всей системы на чистой среде (`N = 20, K = 4, ALPHA = 3`, сходимость, невырожденность DHT, многопереходный lookup, `STORE`/`FIND_VALUE` после отказа хранителя, E2E-туннель через 3 ретранслятора, отказ ретранслятора и автоматическое восстановление):

```bash
./scripts/acceptance.sh
```

Каждый запуск создаёт **новый** каталог `results/9/acceptance-<YYYYMMDD-HHMMSS>/` со сводкой `acceptance-summary.txt` и манифестом `acceptance-manifest.json`.

---

## 4. Запуск одного узла

### 4.1. Первый узел (seed)

```bash
SETI_STATE_DIR=./state/seed \
SETI_LISTEN_HOST=127.0.0.1 \
SETI_LISTEN_PORT=9101 \
./bin/node
```

В журнале появится строка `node id: <64-hex-символа>`. Этот `NodeID` можно закрепить на подключающихся узлах (`<node_id>@host:port`, защита от MITM при bootstrap, E4-2).

### 4.2. Подключение второго узла к seed

```bash
SETI_STATE_DIR=./state/node-02 \
SETI_LISTEN_HOST=127.0.0.1 \
SETI_LISTEN_PORT=9102 \
SETI_BOOTSTRAP_PEERS=<64-hex-seed-id>@127.0.0.1:9101 \
./bin/node -publish-self
```

### 4.3. Запуск с JSON-конфигурацией

```bash
./bin/node -config ./node.json -dump-dir ./dumps -dump-interval 5s -ready-file ./node.ready
```

Остановка узла: `Ctrl+C` (`SIGINT`) или `SIGTERM`. Узел корректно останавливает фоновые циклы (`republishLoop`, `expireLoop`), закрывает активные TCP-соединения и атомарно сохраняет локальное DHT-хранилище в `state_dir/dht-store.json`.

---

## 5. Справочник CLI-флагов `cmd/node`

| Флаг | По умолчанию | Назначение |
|---|---|---|
| `-config` | `""` | Путь к JSON-конфигурации (если пусто — `config.Default()` + переменные `SETI_*`) |
| `-dump-dir` | `""` | Каталог дампов таблицы маршрутизации (initial + периодические) |
| `-dump-interval` | `0` | Интервал периодических дампов (например, `2s`; `0` — только initial) |
| `-ready-file` | `""` | Создать файл-маркер с `NodeID` после завершения bootstrap |
| `-boot-delay` | `200ms` | Пауза перед началом bootstrap |
| `-lookup` | `""` | Выполнить итеративный `FIND_NODE` для указанного 64-hex `NodeID` |
| `-publish-self` | `false` | Построить, подписать и опубликовать собственную `NodeRecord` через `Put` (`R = 3`) |
| `-put-record` | `""` | Опубликовать готовую `NodeRecord` (hex-кодированный JSON) |
| `-get-key` | `""` | Выполнить `FIND_VALUE` по 64-hex DHT-ключу |
| `-get-alias` | `""` | Найти запись по псевдониму (`GetAlias`, нормализация + `SHA-256("alias:" \|\| norm)`) |
| `-build-tunnel` | `""` | Построить 3-ретрансляторный туннель до указанного 64-hex `NodeID` |
| `-send-message-to` | `""` | Отправить прикладное сообщение указанному 64-hex `NodeID` через туннель |
| `-message-text` | `""` | Текст прикладного сообщения для `-send-message-to` |
| `-require-e2e` | `false` | Требовать сквозную E2E-сессию поверх туннеля |
| `-send-via-tunnel` | `""` | Отправить сырой payload (`-message-hex`) по существующему 32-hex `tunnel_id` |
| `-message-hex` | `""` | Hex-encoded payload для `-send-via-tunnel` |
| `-send-file` | `""` | Путь к локальному файлу для отправки поверх E2E-туннеля (этап 7) |
| `-send-file-to` | `""` | 64-hex `NodeID` получателя файла |
| `-tunnel-stats` | `""` | Записать снимок активных туннелей в JSON-файл |
| `-tunnel-experiment` | `false` | Включить логирование выбора ретрансляторов в `selector-log.jsonl` |

---

## 6. Справочник параметров конфигурации и переменных `SETI_*`

| Поле JSON | Переменная окружения | По умолчанию | Описание и валидация |
|---|---|---:|---|
| `state_dir` | `SETI_STATE_DIR` | `""` | Каталог ключей (`identity.key`, `identity.pub`), логов и `dht-store.json` |
| `listen_host` | `SETI_LISTEN_HOST` | `"127.0.0.1"` | IP-адрес привязки TCP-сервера |
| `advertise_host` | `SETI_ADVERTISE_HOST` | `""` | Публикуемый в `SelfContact` адрес/DNS (для Docker при `listen_host=0.0.0.0`) |
| `listen_port` | `SETI_LISTEN_PORT` | `0` | TCP-порт узла (`0..65535`) |
| `bootstrap_peers` | `SETI_BOOTSTRAP_PEERS` | `[]` | Список `host:port` или `<64-hex-node_id>@host:port` через запятую |
| `k_bucket_size` | `SETI_K_BUCKET_SIZE` | `4` | Ёмкость одного k-bucket (`>= 1`) |
| `alpha` | `SETI_ALPHA` | `3` | Параллелизм итеративного lookup (`>= 1`) |
| `ttl_seconds` | `SETI_TTL_SECONDS` | `180` | TTL записей DHT (`>= 2`); переопубликование раз в `TTL/2` |
| `connect_timeout_ms` | — | `3000` | Таймаут TCP-соединения и AKE (`> 0`) |
| `read_timeout_ms` | — | `5000` | Таймаут чтения кадра (`> 0`) |
| `ping_timeout_ms` | — | `5000` | Таймаут `PONG` (`> 0`) |
| `write_timeout_ms` | `SETI_WRITE_TIMEOUT_MS` | `5000` | Таймаут записи кадра (`> 0`) |
| `security_enabled` | `SETI_SECURITY_ENABLED` | `true` | Обязательно `true` (`false` отклоняется `Validate`) |
| `security_aead` | `SETI_SECURITY_AEAD` | `"aes-gcm"` | Только `"aes-gcm"` |
| `security_session_replay_lru` | `SETI_SECURITY_SESSION_REPLAY_LRU` | `1024` | Размер LRU-кэша `session_id` (`>= 1`) |
| `tunnel_min_relays` | — | `3` | Минимум ретрансляторов в маршруте |
| `tunnel_max_hops` | — | `5` | Максимум хопов в маршруте |
| `tunnel_ttl_seconds` | — | `120` | Время жизни туннеля |
| `tunnel_ack_timeout_ms` | — | `3000` | Таймаут подтверждения туннельного кадра |
| `tunnel_relay_rating_enabled` | — | `false` | Включает `RatingSelector` вместо `RandomSelector` |
| `tunnel_subnet_diversity` | — | `false` | Запрет повторения `/24` подсети среди ретрансляторов маршрута |
| `tunnel_pool_size` | `SETI_TUNNEL_POOL_SIZE` | `3` | Размер пула активных/резервных туннелей |
| `tunnel_experiment` | `SETI_TUNNEL_EXPERIMENT` | `false` | Включает запись `selector-log.jsonl` |
| `network_size` | `SETI_NETWORK_SIZE` | `0` | Размер сети `N` для метаданных `selector-log.jsonl` |
| `results_dir` | `SETI_RESULTS_DIR` | `"results"` | Базовый каталог артефактов |
| `file_transfer_enabled` | `SETI_FILE_TRANSFER_ENABLED` | `true` | Включает передачу файлов поверх E2E-туннеля |
| `file_chunk_bytes` | `SETI_FILE_CHUNK_BYTES` | `32768` | Размер блока файла (`[1024, 49152]`) |
| `file_max_bytes` | `SETI_FILE_MAX_BYTES` | `10485760` | Максимальный размер принимаемого файла (10 МБ) |
| `file_dir` | `SETI_FILE_DIR` | `state_dir/received-files` | Выделенный каталог сохранения принятых файлов |
| `file_timeout_ms` | `SETI_FILE_TIMEOUT_MS` | `30000` | Таймаут сборки файла до удаления неполного `.part` |
| `sybil_max_per_subnet` | `SETI_SYBIL_MAX_PER_SUBNET` | `0` | Квота контактов одной подсети (`/24` IPv4, `/48` IPv6) в k-bucket (`0` = выкл.) |
| `lookup_disjoint_paths` | `SETI_LOOKUP_DISJOINT_PATHS` | `1` | Число независимых путей lookup (`1..8`) |

---

## 7. Оперативное управление работающим узлом

Чтобы инициировать `FIND_NODE` на уже запущенном узле без его перезапуска, запишите 64-hex `NodeID` в файл-триггер внутри `state_dir`:

```bash
printf '%s' "<64-hex-target-node-id>" > ./state/node-02/lookup.trigger
```

Узел опрашивает `lookup.trigger` каждые `200 мс`, выполняет поиск, пишет трассировку в журнал и переименовывает файл в `lookup.done` (при некорректном hex — в `lookup.done.invalid`).

---

## 8. Основные пользовательские и экспериментальные сценарии

| Задача | Команда | Где смотреть результат |
|---|---|---|
| Приёмочный чистый прогон | `./scripts/acceptance.sh` | `results/9/acceptance-<ts>/` |
| Все тесты + статический анализ | `./scripts/run_all_tests.sh` | `results/9/test-report.json`, `test-summary.txt` |
| Интерактивное демо (`N=20, K=4`) | `NODES=20 K=4 SCHEME=star ./scripts/demo.sh` | `results/2/star-nondegeneracy.json` |
| Сравнение 4 bootstrap-схем | `NODES=20 K=4 ALPHA=3 ./scripts/stage6_run.sh schemes` | `results/6/schemes/comparison.csv` |
| Проверка pcap без открытого текста | `./scripts/security_experiment.sh` | `results/4/secure.pcap` |
| Туннельные эксперименты | `./scripts/tunnel_experiment.sh all` | `results/5/` |
| Ограниченный underlay (Docker) | `./scripts/underlay_experiment.sh` | `results/7/underlay/` |
| Деградация `tc/netem` (Linux) | `sudo ./scripts/netem_experiment.sh` | `results/7/netem/` |
| Сводный эксперимент и графики | `./scripts/stage8_run.sh all` | `results/8/{manifest.json,tables/,charts/}` |
| Повтор генерации таблиц и графиков | `python3 scripts/stage8_analyze.py --input results/8 --output results/8` | `results/8/tables/`, `results/8/charts/` |

---

## 9. Типовые ошибки и диагностика

- **`config: security_enabled must be true`** — открытый режим запрещён протоколом; задайте `SETI_SECURITY_ENABLED=true`.
- **`identity: public key does not match private key`** — файлы `identity.key` и `identity.pub` в `state_dir` рассинхронизированы; используйте чистый `state_dir` или восстановите согласованную пару.
- **`bootstrap peer node_id ... mismatch`** — фактический `NodeID` seed-узла не совпадает с закреплённым в `bootstrap_peers`; проверьте 64-hex идентификатор seed.
- **`bind: address already in use`** — порт `listen_port` занят другим процессом; выберите свободный порт через `SETI_LISTEN_PORT`.
- **`file_transfer: file too large` / `sha256 mismatch`** — размер файла превышает `file_max_bytes` либо блок повреждён; неполный `.part`-файл удаляется автоматически.
