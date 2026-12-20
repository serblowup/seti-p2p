# Эксперименты с варьированием параметров («Меню возмущений» к защите)

Каталог `experiments/` содержит готовый параметризуемый раннер `menu.sh` для всех **16 пунктов меню возмущений** из `Сценарий защиты.md` (§6). Любой пункт запускается в одну строку без правки кода, с подстановкой любых параметров через переменные окружения.

## Быстрый старт

Из корня `seti_p2p/`:

```bash
./experiments/menu.sh list
./experiments/menu.sh <1..16>
```

По умолчанию используется кластер `NODES=20`, `K=4`, `ALPHA=3`, `MIN_RELAYS=3`, `MAX_HOPS=5`, `TTL=180`. При первом запуске скрипт автоматически собирает `bin/stand` (или `bin/stand.exe` на Windows).

---

## Сводная таблица всех 16 возмущений

| № | Возмущение (`Сценарий защиты.md` §6) | Готовая команда (с варьированием) | Что говорить («Ожидаю…, потому что…») |
|---|---|---|---|
| **1** | Изменить ключ записи и повторить `STORE`/`FIND_VALUE` | `ALIAS=custom-defense-key ./experiments/menu.sh 1` | Ожидаю `replicas=3, acks=3, find_value_ok=true, owner_match=true`, потому что `key = SHA-256(alias)` определяет 3 ближайших хранителя по XOR-метрике и запись подписывается Ed25519. |
| **2** | Изменить фразу сообщения и отправить сообщение около `MAX_FRAME_PAYLOAD` / сверх лимита | `MSG="новая фраза" MSG_SIZE=32768 ./experiments/menu.sh 2` | Ожидаю, что кастомное сообщение и 32 KiB доставятся (`status=delivered, direct_fallback=false`), а 70 000 байт будет отклонено (`rejected=true`), потому что после JSON+E2E AEAD+base64 кадр превышает `MAX_FRAME_PAYLOAD = 65536`. |
| **3** | Изменить целевой `NodeID` поиска, в том числе на отсутствующий | `TARGET=missing ./experiments/menu.sh 3` (или `TARGET=existing`, либо hex `NodeID`) | Ожидаю для `existing` `success=true` за ~2–3 итерации, а для `missing` `success=false` с возвратом `K=4` ближайших по XOR-метрике узлов без зацикливания. |
| **4** | Изменить `ALPHA` (степень параллелизма поиска) | `ALPHA=1 ./experiments/menu.sh 4` vs `ALPHA=5 ./experiments/menu.sh 4` | Ожидаю при `ALPHA=1` больше итераций (4 против 2), а при `ALPHA=5` меньше итераций, но больше параллельных RPC на раунд, потому что `ALPHA` задаёт число одновременных запросов в итеративном `FIND_NODE`. |
| **5** | Изменить таймаут RPC при остановленном узле | `PING_TIMEOUT_MS=300 READ_TIMEOUT_MS=500 ./experiments/menu.sh 5` | Ожидаю, что обрыв остановленного узла не подвесит поиск, и `FIND_NODE` завершится в пределах заданного таймаута (`read/ping`), потому что чтение кадра и соединение ограничены дедлайном контекста. |
| **6** | Изменить `K_BUCKET_SIZE` (`K`) | `K=2 ./experiments/menu.sh 6` vs `K=8 ./experiments/menu.sh 6` | Ожидаю уменьшение `table` и `closest=2` при `K=2` (и рост заполнения таблицы при `K=8`), потому что `K` ограничивает ёмкость каждого k-bucket и размер возвращаемого списка ближайших узлов. |
| **7** | Параметр репликации `R` (демонстрация фиксации `R=3`) | `./experiments/menu.sh 7` | Ожидаю `R=3, ack_threshold=2, replicas=3, acks=3, find_value_ok=true`, потому что в коде (`internal/node/dht_ops.go`) `ReplicationFactor = 3` и `StoreAckThreshold = 2` зафиксированы константами под ТЗ §10.1. |
| **8** | Остановить 1, 2 или все 3 узла-хранителя | `KILL_COUNT=1 ./experiments/menu.sh 8`, `KILL_COUNT=2 ./experiments/menu.sh 8`, `KILL_COUNT=3 ./experiments/menu.sh 8` | Ожидаю `find_value_ok=true` при остановке 1 и 2 хранителей (живая реплика остаётся), и `find_value_ok=false` при остановке всех 3 хранителей, потому что `R = 3`. |
| **9** | Остановить первый, средний или последний ретранслятор туннеля | `RELAY_POS=first ./experiments/menu.sh 9`, `RELAY_POS=middle ./experiments/menu.sh 9`, `RELAY_POS=last ./experiments/menu.sh 9` | Ожидаю `status=delivered, switched=true, direct_fallback=false` и новый `new_tun != old_tun` для любой позиции отказавшего ретранслятора, потому что пул держит 3 резервных маршрута и переключается без прямого отката. |
| **10** | Остановить узел-назначение | `./experiments/menu.sh 10` | Ожидаю `status=failed, recovered=false, switched=false, direct_fallback=false`, потому что ни один резервный маршрут и перестроение не могут доставить сообщение до выключенного адресата. |
| **11** | Изменить число ретрансляторов в маршруте | `MIN_RELAYS=2 ./experiments/menu.sh 11`, `MIN_RELAYS=4 MAX_HOPS=6 ./experiments/menu.sh 11` | Ожидаю `actual_relays=2, hops=3` и `actual_relays=4, hops=5` соответственно с пропорциональным ростом `dur`, потому что каждый дополнительный ретранслятор добавляет hop-by-hop AKE и пересылку кадра. |
| **12** | Повторно отправить захваченный кадр после перезапуска / в новой сессии | `./experiments/menu.sh 12` | Ожидаю `PASS` на тестах `TestAKEReplayedSessionIDRejected`, `TestSecureConnReplayRejected`, `TestDedup*`, потому что `SecureConn` привязывает nonce к счётчику и направлению, а AKE кэширует `session_id` и генерирует свежие эфемерные X25519-ключи. |
| **13** | Запустить узел с тем же `NodeID`, но другим ключом | `./experiments/menu.sh 13` | Ожидаю `PASS` на `TestIdentityLoadRejectsMismatchedKeys`, `TestAKEWrongPeerID`, `TestBootstrapPinnedNodeID` с отказом `responder node_id mismatch`, потому что `NodeID = SHA-256(Ed25519_pub)` криптографически связан с ключом. |
| **14** | Остановить bootstrap-узел (seed) и повторить поиск | `./experiments/menu.sh 14` | Ожидаю успешный поиск `FIND_NODE` и `FIND_VALUE` после полной остановки `seed` (артефакты в `results/9/perturb-no-bootstrap/`), потому что маршрутные таблицы уже наполнены и поиск децентрализован. |
| **15** | Уменьшить TTL записи и дождаться истечения | `TTL=3 ./experiments/menu.sh 15` | Ожидаю `before_expiry_found=true`, а после ожидания `TTL + 2 с` — `after_expiry_found=false`, потому что истёкшие записи отбрасываются при чтении и очистке хранилища. |
| **16** | Подключить новый узел с новым ключом в работающую сеть | `./experiments/menu.sh 16` | Ожидаю успешное присоединение через закреплённый `seed` (`NodeID`-pinning) и наполнение таблицы контактов (`table_contacts > 0`) за миллисекунды после `self-lookup`. |

---

## Поддерживаемые переменные окружения `menu.sh`

| Переменная | По умолчанию | В каких пунктах используется |
|---|---|---|
| `NODES` | `20` | `1–11`, `14–16` |
| `K` | `4` | `1–11`, `14–16` |
| `ALPHA` | `3` | `1–11`, `14–16` |
| `ALIAS` | `defense-key` | `1` |
| `MSG` | `defense-demo-message` | `2`, `9–11` |
| `MSG_SIZE` | `32768` | `2` |
| `TARGET` | `""` (`existing` / `missing` / hex `NodeID`) | `3`, `4`, `6` |
| `KILL_COUNT` | `1` (`0..3`) | `8` |
| `RELAY_POS` | `last` (`first` / `middle` / `last`) | `9` |
| `MIN_RELAYS` | `3` | `9–11` |
| `MAX_HOPS` | `5` | `9–11` |
| `TTL` | `180` | `15` |
| `PING_TIMEOUT_MS` | `5000` | `5` |
| `READ_TIMEOUT_MS` | `5000` | `5` |
