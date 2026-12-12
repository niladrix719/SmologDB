# SmologDB UI

Search and chart your logs. `smologdb router` serves it at `/ui/`.

To work on it, start a cluster, then from the repository root:

```sh
make ui        # dev server at http://127.0.0.1:3000
```

The dev server sends `/select` and `/hits` to `http://127.0.0.1:9000`; set `SMOLOGDB_ROUTER` to use another.

The router serves the built files in `cmd/smologdb/ui`. Before a release, if `ui/` changed, run `make ui-build` and commit them.
