<img width="2172" height="724" alt="SmologDB" src="https://github.com/user-attachments/assets/e48393e1-d264-4f96-9f8d-2b7b35a55ba3" />

A small log database in Go: columnar storage with bloom filters, sharding, an agent and a web UI, all in one binary.

<img width="1902" height="986" alt="The SmologDB search page" src="https://github.com/user-attachments/assets/48fd0b99-5159-4ef2-ba3d-96fde9c9b1b5" />

```
 app.log ──tail──┐
                 ├──> agent :9429 ──> router :9000 ──┬──> storage :9001
 curl ──HTTP─────┘                                   └──> storage :9002
```

## Quick start

Get a binary from [Releases](https://github.com/niladrix719/SmologDB/releases), or build one with `make build`. Then run each in its own terminal:

```sh
./smologdb storage -data ./data -listen 127.0.0.1:9001
./smologdb router  -nodes 127.0.0.1:9001
./smologdb agent   -send-to 127.0.0.1:9000 -dir ./agent-data -listen 127.0.0.1:9429 -tail app.log
```

Open <http://127.0.0.1:9000/ui/>.

`make demo` starts a cluster with fake logs. `-retention-days N` on storage deletes old days.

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

## Send logs

One JSON object per line:

```sh
curl -X POST --data-binary @app.jsonl 'http://127.0.0.1:9429/ingest?stream=service,host&time_field=ts'
```

## Search

```sh
curl -G http://127.0.0.1:9000/select -d since=1h \
  --data-urlencode 'q=ERROR -debug | count(), avg(duration) by service every 1m'
```

| query | matches |
|---|---|
| `ERROR` | word in `_msg` |
| `level:error` | word in `level` |
| `level:=error` | exact value |
| `"disk full"` | phrase |
| `pay*` | prefix |
| `-debug` | not |

Terms are ANDed and case-sensitive. After `|`: `count()`, `avg(f)`, `sum(f)`, `min(f)`, `max(f)` (rename with `as`), `by f1, f2`, `every 1m` or `every auto`, `sort col desc`, `top N`.

## Security

Auth and TLS are off by default.

**Login.** Set these for every process:

```sh
export SMOLOGDB_AUTH_USERNAME=smologdb
export SMOLOGDB_AUTH_PASSWORD=$(openssl rand -hex 32)
```

Then call it with `curl -u smologdb:$SMOLOGDB_AUTH_PASSWORD`.

**TLS.** Serve HTTPS with `-tls-cert` and `-tls-key`. On the router, agent and auth proxy, add `-tls-ca` to call the others over HTTPS:

```sh
openssl req -x509 -newkey rsa:2048 -nodes -days 365 -keyout key.pem -out cert.pem \
  -subj /CN=smologdb -addext "subjectAltName=DNS:localhost,IP:127.0.0.1"

./smologdb storage -data ./data -listen 127.0.0.1:9001 -tls-cert cert.pem -tls-key key.pem
./smologdb router  -nodes 127.0.0.1:9001 -tls-cert cert.pem -tls-key key.pem -tls-ca cert.pem
```

Call it with `curl --cacert cert.pem`.

**Auth proxy.** Give people and apps their own logins, so they never learn the cluster password:

```sh
./smologdb auth -config auth.json -listen 127.0.0.1:8427
```

```json
{"users": [
  {"username": "me", "password": "me-pass", "url_prefix": ["http://127.0.0.1:9000"]},
  {"bearer_token": "app-token",
   "url_map": [{"src_paths": ["/ingest"], "url_prefix": ["http://127.0.0.1:9429"]}]}
]}
```

`me` can use everything on the router, including the UI at `:8427/ui/`. The app can only send logs. A `url_prefix` can list several servers; see `load_balancing_policy` and `retry_status_codes` in [`auth/config.go`](auth/config.go). With TLS, write `https://` there.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Licensed under [MIT](LICENSE).
