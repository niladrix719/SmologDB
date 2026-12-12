<img width="2172" height="724" alt="SmologDB Neon Tech Banner" src="https://github.com/user-attachments/assets/e48393e1-d264-4f96-9f8d-2b7b35a55ba3" />

A small logs storage time series database. Columnar parts with per-block bloom filters, LSM-style merges, sharding across storage nodes, and an agent with a disk queue.

<img width="1902" height="986" alt="Screenshot 2026-12-08 at 2 37 20 AM" src="https://github.com/user-attachments/assets/48fd0b99-5159-4ef2-ba3d-96fde9c9b1b5" />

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

Or download a binary from [Releases](https://github.com/niladrix719/SmologDB/releases), or use the [Docker image](#docker).

To run it by hand:

```sh
make build
./smologdb storage -data ./data-1 -listen 127.0.0.1:9001
./smologdb storage -data ./data-2 -listen 127.0.0.1:9002
./smologdb router  -nodes 127.0.0.1:9001,127.0.0.1:9002 -listen 127.0.0.1:9000
./smologdb agent   -send-to 127.0.0.1:9000 -dir ./agent-data -listen 127.0.0.1:9429 -tail /tmp/app.log
```

Storage keeps everything unless you pass `-retention-days N`.

## Docker

```sh
docker network create smologdb
docker run -d --network smologdb --name storage -v smologdb-data:/data \
  ghcr.io/niladrix719/smologdb storage -data /data -listen 0.0.0.0:9001
docker run -d --network smologdb --name router -p 127.0.0.1:9000:9000 \
  ghcr.io/niladrix719/smologdb router -nodes storage:9001 -listen 0.0.0.0:9000
docker run -d --network smologdb --name agent -p 127.0.0.1:9429:9429 -v smologdb-agent:/agent \
  ghcr.io/niladrix719/smologdb agent -send-to router:9000 -dir /agent -listen 0.0.0.0:9429
```

Inside a container, pass `-listen 0.0.0.0:PORT`; the default `127.0.0.1` can't be reached from outside it. The `-p` flags above open the ports to your machine only. Set a login (see [Security](#security)) before opening them further.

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

Add `|` to turn the matches into numbers, one row per group:

```sh
curl -G 'http://127.0.0.1:9000/select' -d since=1h \
  --data-urlencode 'q=ERROR | count(), avg(duration) by service every 1m'
```

| after `\|` | does |
|---|---|
| `count()` `avg(f)` `sum(f)` `min(f)` `max(f)` | aggregate; `as name` renames the column |
| `by f1, f2` | one row per group; a missing field groups as `""` |
| `every 1m`, `every auto` | one row per time bucket too, its start in `_time` |
| `sort col desc` | order the rows (`asc` by default) |
| `top N` | keep the N groups with the most logs (not with `every` yet) |

## Security

Auth and TLS are both off until you configure them. Set a login, and turn on TLS unless the network is private.

**1. One login for the cluster.** Set the same two variables on the storage nodes, the router, the agent and the `smologdb auth` proxy:

```sh
export SMOLOGDB_AUTH_USERNAME=smologdb
export SMOLOGDB_AUTH_PASSWORD=$(openssl rand -hex 32)
```

The storage nodes, router and agent then answer 401 without that login (`/health` stays open), and each process sends it when it calls another. Call them with `curl -u smologdb:...`. The proxy (below) doesn't take it: it checks its own users and uses the cluster login only for its calls behind it.

**2. A proxy for people and apps.** Give each user their own login, and say which paths they may call. They never learn the cluster password:

```sh
./smologdb auth -config auth.json -listen 127.0.0.1:8427
```

```json
{"users": [
  {"name": "app", "username": "app", "password": "app-pass",
   "url_map": [{"src_paths": ["/ingest"], "url_prefix": ["http://127.0.0.1:9429"]}]},
  {"name": "dashboard", "bearer_token": "dash-token",
   "url_map": [{"src_paths": ["/select", "/hits"], "url_prefix": ["http://127.0.0.1:9000"]}]}
]}
```

- The UI is a user too: add one for it that may call `/select` and `/hits`, point the UI at the proxy and give it that login:
  `SMOLOGDB_ROUTER=http://127.0.0.1:8427 SMOLOGDB_UI_USERNAME=... SMOLOGDB_UI_PASSWORD=... npm run dev`.
- A user has a `username` and `password`, or a `bearer_token`. Paths that match no `url_map` rule go to the user's own `url_prefix`, or are refused with 400 if they have none.
- A `url_prefix` can list several servers (say, two routers). Each request goes to one of them: `load_balancing_policy` is `least_loaded` (default) or `first_available`. A server that fails is skipped until it answers again, and `retry_status_codes` lists answers, like `503`, that try the next one.
- List servers that share the same storage. For two copies of your logs, send them from the agent to both clusters: `-send-to a,b`.

**3. TLS.** Each process takes these flags at startup:

| flag | what it does | who needs it |
|---|---|---|
| `-tls-cert`, `-tls-key` | serve HTTPS | storage, router, agent, auth |
| `-tls-ca` | call others over HTTPS and trust this certificate | router, agent, auth |

For a certificate of your own (it must name the addresses you use):

```sh
openssl req -x509 -newkey rsa:2048 -nodes -days 365 -keyout key.pem -out cert.pem \
  -subj /CN=smologdb -addext "subjectAltName=DNS:localhost,IP:127.0.0.1"

./smologdb storage -data ./data -listen 127.0.0.1:9001 -tls-cert cert.pem -tls-key key.pem
./smologdb router -nodes 127.0.0.1:9001 -tls-cert cert.pem -tls-key key.pem -tls-ca cert.pem
```

- Addresses in `-nodes` and `-send-to` stay `host:port`; in `auth.json`, write `https://` in `url_prefix`.
- Callers need to trust the certificate too: `curl --cacert cert.pem`, or `NODE_EXTRA_CA_CERTS=cert.pem` for the UI, with `https://` in `SMOLOGDB_ROUTER`.
- Give every process its TLS flags at the same time.

## Tests

```sh
make unit
make integration
make race
make crash    # kill -9 / recover loop
make chaos    # node kills on a 4-node cluster
```
