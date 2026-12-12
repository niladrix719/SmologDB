// Command smologdb runs a storage node, a router or an agent.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/niladrix719/smologdb/agent"
	"github.com/niladrix719/smologdb/auth"
	"github.com/niladrix719/smologdb/internalapi"
	"github.com/niladrix719/smologdb/netstorage"
	"github.com/niladrix719/smologdb/storage"
)

const usage = `usage:
  smologdb storage -data DIR [-listen ADDR] [-retention-days N] [-tls-cert FILE -tls-key FILE]
  smologdb router  -nodes ADDR,ADDR [-listen ADDR] [-tls-cert FILE -tls-key FILE] [-tls-ca FILE]
  smologdb agent   -send-to ADDR[,ADDR] -dir DIR [-tail FILE,FILE] [-listen ADDR] [-tls-cert FILE -tls-key FILE] [-tls-ca FILE]
  smologdb auth    -config FILE [-listen ADDR] [-tls-cert FILE -tls-key FILE] [-tls-ca FILE]
  smologdb version
`

var creds = auth.Creds{Username: os.Getenv("SMOLOGDB_AUTH_USERNAME"), Password: os.Getenv("SMOLOGDB_AUTH_PASSWORD")}
var tlsCert, tlsKey, tlsCA string
var version = "dev"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	if (creds.Username == "") != (creds.Password == "") {
		log.Fatal("set both SMOLOGDB_AUTH_USERNAME and SMOLOGDB_AUTH_PASSWORD, or neither")
	}
	if creds.Username == "" && os.Args[1] != "auth" {
		log.Printf("warning: SMOLOGDB_AUTH_USERNAME is not set, so this %s has no login", os.Args[1])
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	listen := fs.String("listen", "127.0.0.1:9000", "HTTP listen address")
	fs.StringVar(&tlsCert, "tls-cert", "", "certificate file; serves HTTPS")
	fs.StringVar(&tlsKey, "tls-key", "", "key file for -tls-cert")
	fs.StringVar(&tlsCA, "tls-ca", "", "call other processes over HTTPS, trusting this certificate")
	switch os.Args[1] {
	case "storage":
		data := fs.String("data", "", "data directory")
		retention := fs.Int("retention-days", 0, "keep today and the days before it, this many days in all; 0 keeps everything")
		fs.Parse(os.Args[2:])
		if *data == "" {
			log.Fatal("-data is required")
		}
		if *retention < 0 {
			log.Fatal("-retention-days must be 0 or more")
		}
		runStorageNode(*data, *listen, *retention)
	case "router":
		nodes := fs.String("nodes", "", "comma-separated storage node addresses")
		fs.Parse(os.Args[2:])
		if *nodes == "" {
			log.Fatal("-nodes is required")
		}
		runRouter(strings.Split(*nodes, ","), *listen)
	case "agent":
		sendTo := fs.String("send-to", "", "comma-separated router addresses; every block goes to each")
		dir := fs.String("dir", "", "directory for the send queues and tail checkpoints")
		tail := fs.String("tail", "", "comma-separated log files to follow")
		fs.Parse(os.Args[2:])
		if *sendTo == "" || *dir == "" {
			log.Fatal("-send-to and -dir are required")
		}
		runAgent(strings.Split(*sendTo, ","), *dir, *tail, *listen)
	case "auth":
		config := fs.String("config", "", "path for auth config")
		fs.Parse(os.Args[2:])
		if *config == "" {
			log.Fatal("-config is required")
		}
		cf, err := auth.LoadConfig(*config)
		if err != nil {
			log.Fatalf("config: %v", err)
		}
		runAuth(cf.Users, *listen)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

func listenAndServe(srv *http.Server) error {
	if tlsCert != "" || tlsKey != "" {
		return srv.ListenAndServeTLS(tlsCert, tlsKey)
	}
	return srv.ListenAndServe()
}

func loadCA() *tls.Config {
	if tlsCA == "" {
		return nil
	}
	pem, err := os.ReadFile(tlsCA)
	if err != nil {
		log.Fatalf("-tls-ca: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		log.Fatalf("-tls-ca: no certificate in %s", tlsCA)
	}
	return &tls.Config{RootCAs: pool}
}

func runAuth(users []auth.User, listenAddr string) {
	au := auth.NewProxy(&auth.Config{
		Users:        users,
		BackendCreds: creds,
		BackendTLS:   loadCA(),
	})
	srv := &http.Server{Addr: listenAddr, Handler: withAdmin(au)}
	go func() {
		if err := listenAndServe(srv); err != nil && err != http.ErrServerClosed {
			log.Fatalf("auth http server stopped %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
}

func runAgent(destinations []string, dir, tailPaths, listenAddr string) {
	ag := agent.NewAgent(&agent.Config{
		Addrs:    destinations,
		DataPath: dir,
		Creds:    creds,
		TLS:      loadCA(),
	})
	srv := &http.Server{Addr: listenAddr, Handler: auth.Require(creds, withAdmin(agent.NewReceiver(ag, nil)))}
	go func() {
		if err := listenAndServe(srv); err != nil && err != http.ErrServerClosed {
			log.Fatalf("agent http server stopped: %v", err)
		}
	}()
	var tl *agent.Tailer
	if tailPaths != "" {
		tl = agent.NewTailer(&agent.TailerConfig{
			Paths:          strings.Split(tailPaths, ","),
			CheckpointPath: filepath.Join(dir, "checkpoints.json"),
		}, ag)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Stop HTTP, then the tailer, then the agent, so each one's last rows go into something still open.
	srv.Shutdown(ctx)
	if tl != nil {
		tl.MustClose()
	}
	ag.MustClose()
}

func runStorageNode(dataPath, listenAddr string, retentionDays int) {
	s := storage.MustOpenStorage(dataPath, &storage.Config{FlushInterval: 5 * time.Second, RetentionDays: retentionDays})
	handler := internalapi.NewStorageNodeHandler(s)
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		err := listenAndServe(&http.Server{Addr: listenAddr, Handler: auth.Require(creds, withAdmin(handler))})
		if err != nil {
			log.Fatalf("storage http server stopped: %v", err)
		}
	}()
	<-sigCh
	s.MustClose()
}

type routerHandler struct {
	s *netstorage.Storage
}

func (n *routerHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var q storage.Query
	var rows []storage.Row
	var bytes []byte
	var resBytes []byte
	var err error
	switch r.Method {
	case "GET":
		bytes, err = io.ReadAll(r.Body)
		if err != nil {
			failedText := "failed to read request"
			http.Error(w, failedText, http.StatusBadRequest)
			return
		}
		err = json.Unmarshal(bytes, &q)
		if err != nil {
			failedText := "failed to unmarshal query"
			http.Error(w, failedText, http.StatusBadRequest)
			return
		}
		rows, ss := n.s.Search(&q)
		resp := struct {
			Rows  []storage.Row        `json:"rows"`
			Stats *storage.SearchStats `json:"stats"`
		}{Rows: rows, Stats: ss}
		resBytes, err = json.Marshal(resp)
		if err != nil {
			failedText := "failed to marshal response"
			http.Error(w, failedText, http.StatusBadRequest)
			return
		}
		_, err = w.Write(resBytes)
		if err != nil {
			log.Printf("failed to send response: %v", err)
		}
	case "POST":
		bytes, err = io.ReadAll(r.Body)
		if err != nil {
			failedText := "failed to read request"
			http.Error(w, failedText, http.StatusBadRequest)
			return
		}
		err = json.Unmarshal(bytes, &rows)
		if err != nil {
			failedText := "failed to unmarshal rows"
			http.Error(w, failedText, http.StatusBadRequest)
			return
		}
		n.s.MustAddRows(rows)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
		return
	}
}

//go:embed all:ui
var uiFiles embed.FS

func runRouter(nodeAddrs []string, listenAddr string) {
	s := netstorage.NewStorage(&netstorage.Config{
		Addrs: nodeAddrs,
		Creds: creds,
		TLS:   loadCA(),
	})
	handler := &routerHandler{s: s}
	mux := http.NewServeMux()
	mux.Handle("/internal/", internalapi.NewStorageNodeHandler(s))
	mux.Handle("/select", newSelectHandler(s))
	mux.Handle("/hits", newHitsHandler(s))
	mux.Handle("/", handler)
	ui, err := fs.Sub(uiFiles, "ui")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/ui/", http.StripPrefix("/ui/", http.FileServerFS(ui)))
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		err := listenAndServe(&http.Server{Addr: listenAddr, Handler: auth.Require(creds, http.NewCrossOriginProtection().Handler(withAdmin(mux)))})
		if err != nil {
			log.Fatalf("router http server stopped: %v", err)
		}
	}()
	<-sigCh
	done := make(chan struct{})
	go func() {
		s.MustClose()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		log.Printf("router close timed out after 5s; exiting anyway")
	}
}

// newSelectHandler serves GET /select?q=...&limit=N&since=DURATION as newline-delimited
// JSON, one row per line, newest first.
func newSelectHandler(s storage.LogStorage) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "use GET", http.StatusMethodNotAllowed)
			return
		}
		params := r.URL.Query()
		query := params.Get("q")

		pq, err := storage.ParseQuery(query, "_msg")
		if err != nil {
			http.Error(w, "bad q: "+err.Error(), http.StatusBadRequest)
			return
		}
		limit := 100
		if v := params.Get("limit"); v != "" {
			if limit, err = strconv.Atoi(v); err != nil {
				http.Error(w, "bad limit", http.StatusBadRequest)
				return
			}
			limit = min(limit, 10000)
		}
		q := &storage.Query{MaxTimestamp: math.MaxInt64, Filters: pq.Filters, Limit: limit, Newest: true, AllowPartialResponse: true}
		if pq.Stats != nil {
			q.Limit = 0
		}
		var d, offset time.Duration
		if v := params.Get("since"); v != "" {
			if d, err = time.ParseDuration(v); err != nil {
				http.Error(w, "bad since", http.StatusBadRequest)
				return
			}
			q.MinTimestamp = time.Now().Add(-d).UnixNano()
		}
		if v := params.Get("offset"); v != "" {
			if offset, err = time.ParseDuration(v); err != nil || offset < -14*time.Hour || offset > 14*time.Hour {
				http.Error(w, "bad offset", http.StatusBadRequest)
				return
			}
		}
		if pq.Stats != nil {
			pq.Stats.Offset = offset
		}

		rows, ss := s.Search(q)

		if pq.Stats != nil {
			if pq.Stats.Every && pq.Stats.Step == 0 {
				now := time.Now().UnixNano()
				from, to := now, now
				if d > 0 {
					from = now - int64(d)
				}
				for _, row := range rows {
					if d == 0 {
						from = min(from, row.Timestamp)
					}
					to = max(to, row.Timestamp)
				}
				pq.Stats.Step = time.Duration(autoStep(to - from))
			}
			rows = storage.Aggregate(pq.Stats, rows)
			if limit > 0 && len(rows) > limit {
				rows = rows[:limit]
			}
		}
		w.Header().Set("content-type", "application/x-ndjson")
		if ss != nil {
			w.Header().Set("X-Nodes-Failed", strconv.Itoa(ss.NodesFailed))
		}
		for _, row := range rows {
			line := []byte{'{'}
			add := func(k, v string) {
				if len(line) > 1 {
					line = append(line, ',')
				}
				kb, _ := json.Marshal(k)
				vb, _ := json.Marshal(v)
				line = append(line, kb...)
				line = append(line, ':')
				line = append(line, vb...)
			}
			if pq.Stats == nil || pq.Stats.Every {
				add("_time", time.Unix(0, row.Timestamp).UTC().Format(time.RFC3339Nano))
			}
			for _, f := range row.Fields {
				add(f.Name, f.Value)
			}
			w.Write(append(line, '}', '\n'))
		}
	})
}

func newHitsHandler(s storage.LogStorage) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "use GET", http.StatusMethodNotAllowed)
			return
		}
		params := r.URL.Query()
		query := params.Get("q")

		pq, err := storage.ParseQuery(query, "_msg")
		if err != nil {
			http.Error(w, "bad q: "+err.Error(), http.StatusBadRequest)
			return
		}
		if pq.Stats != nil {
			http.Error(w, "bad q: hits doesn't support a | part use /select", http.StatusBadRequest)
			return
		}
		q := &storage.Query{MaxTimestamp: math.MaxInt64, Filters: pq.Filters, AllowPartialResponse: true}
		var since, offset time.Duration
		if v := params.Get("since"); v != "" {
			if since, err = time.ParseDuration(v); err != nil || since <= 0 {
				http.Error(w, "bad since", http.StatusBadRequest)
				return
			}
		}
		if v := params.Get("offset"); v != "" {
			if offset, err = time.ParseDuration(v); err != nil || offset < -14*time.Hour || offset > 14*time.Hour {
				http.Error(w, "bad offset", http.StatusBadRequest)
				return
			}
		}
		now := time.Now().UnixNano()
		if since > 0 {
			q.MinTimestamp = now - int64(since)
		}

		rows, ss := s.Search(q)

		from, to := now, now
		if since > 0 {
			from = now - int64(since)
		}
		for _, row := range rows {
			if since == 0 {
				from = min(from, row.Timestamp)
			}
			to = max(to, row.Timestamp)
		}

		step := autoStep(to - from)
		start := storage.BucketStart(from, time.Duration(step), offset)

		counts := make([]int, (to-start)/step+1)
		for _, row := range rows {
			counts[(row.Timestamp-start)/step]++
		}

		w.Header().Set("content-type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Start  int64                `json:"start"`
			Step   int64                `json:"step"`
			Counts []int                `json:"counts"`
			Stats  *storage.SearchStats `json:"stats"`
		}{Start: start / int64(time.Millisecond), Step: step / int64(time.Millisecond), Counts: counts, Stats: ss})
	})
}

func autoStep(span int64) int64 {
	span = max(span, int64(time.Second))
	for _, s := range []time.Duration{time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second,
		time.Minute, 3 * time.Minute, 5 * time.Minute, 10 * time.Minute, 30 * time.Minute, time.Hour,
		3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour} {
		if span <= 60*int64(s) {
			return int64(s)
		}
	}
	return (span + 60*int64(time.Second) - 1) / (60 * int64(time.Second)) * int64(time.Second)
}

func withAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("ok"))
		case "/metrics":
			w.Header().Set("Content-Type", "text/plain; version=0.0.4")
			fmt.Fprintf(w, "# HELP smologdb_logical_bytes_ingested_total Uncompressed bytes received\n")
			fmt.Fprintf(w, "# TYPE smologdb_logical_bytes_ingested_total counter\n")
			fmt.Fprintf(w, "smologdb_logical_bytes_ingested_total %d\n", storage.Metrics.LogicalBytesIngested.Load())

			fmt.Fprintf(w, "\n# HELP smologdb_bytes_written_to_disk_total Bytes written to disk including write amplification\n")
			fmt.Fprintf(w, "# TYPE smologdb_bytes_written_to_disk_total counter\n")
			fmt.Fprintf(w, "smologdb_bytes_written_to_disk_total %d\n", storage.Metrics.BytesWrittenToDisk.Load())

			fmt.Fprintf(w, "\n# HELP smologdb_bytes_live_on_disk Current on-disk storage size\n")
			fmt.Fprintf(w, "# TYPE smologdb_bytes_live_on_disk gauge\n")
			fmt.Fprintf(w, "smologdb_bytes_live_on_disk %d\n", storage.Metrics.BytesLiveOnDisk.Load())

			fmt.Fprintf(w, "\n# HELP smologdb_parts_created_total Parts written to disk\n")
			fmt.Fprintf(w, "# TYPE smologdb_parts_created_total counter\n")
			fmt.Fprintf(w, "smologdb_parts_created_total %d\n", storage.Metrics.PartsCreated.Load())

			fmt.Fprintf(w, "\n# HELP smologdb_merges_total Merge operations completed\n")
			fmt.Fprintf(w, "# TYPE smologdb_merges_total counter\n")
			fmt.Fprintf(w, "smologdb_merges_total %d\n", storage.Metrics.MergesCount.Load())

			fmt.Fprintf(w, "\n# HELP smologdb_rows_merged_total Rows processed through merges\n")
			fmt.Fprintf(w, "# TYPE smologdb_rows_merged_total counter\n")
			fmt.Fprintf(w, "smologdb_rows_merged_total %d\n", storage.Metrics.RowsMerged.Load())
		default:
			next.ServeHTTP(w, r)
		}
	})
}
