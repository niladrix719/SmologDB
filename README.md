<img width="2172" height="724" alt="SmologDB Neon Tech Banner" src="https://github.com/user-attachments/assets/e48393e1-d264-4f96-9f8d-2b7b35a55ba3" />

A small logs storage time series database. Columnar parts with per-block bloom filters, LSM-style merges, sharding across storage nodes, and an agent with a disk queue.

<img width="1920" height="986" alt="Screenshot 2026-12-08 at 2 36 12 AM" src="https://github.com/user-attachments/assets/85691f7f-b332-4aca-89cd-ffa78f35ff13" />

```
 app.log ──tail──┐
                 ├──> agent :9429 ──> router :9000 ──┬──> storage :9001
 curl ──HTTP─────┘    (disk queue)                   └──> storage :9002
```

## Quick start

```sh
make demo
```

Starts two storage nodes, a router and an agent on localhost, feeds them fake logs, and runs a few queries. Ctrl+C to stop.

To run it by hand:

```sh
make build
./smologdb storage -data ./data-1 -listen 127.0.0.1:9001
./smologdb storage -data ./data-2 -listen 127.0.0.1:9002
./smologdb router  -nodes 127.0.0.1:9001,127.0.0.1:9002 -listen 127.0.0.1:9000
./smologdb agent   -send-to 127.0.0.1:9000 -dir ./agent-data -listen 127.0.0.1:9429 -tail /tmp/app.log
```

Storage keeps everything unless you pass `-retention-days N`.

## Ingest

```sh
curl -X POST --data-binary @app.jsonl \
  'http://127.0.0.1:9429/ingest?stream=service,host&time_field=ts'
```

Nested objects are flattened (`http.status`). `time_field` accepts RFC 3339 or unix s/ms/µs/ns. A bad line rejects the whole request.

## Query

```sh
curl 'http://127.0.0.1:9000/select?q=ERROR%20-debug&since=15m&limit=20'
```

| term | matches |
|---|---|
| `ERROR` | word in `_msg` |
| `level:error` | word in `level` |
| `level:=error` | `level` is exactly `error` |
| `"disk full"` | phrase |
| `pay*` | prefix |
| `-debug` | negation, works on any term |

Terms are ANDed and case-sensitive.

There's also a web UI: `make ui`, then open http://127.0.0.1:3000.

## Tests

```sh
make unit
make integration
make race
make crash    # kill -9 / recover loop
make chaos    # node kills on a 4-node cluster
```
