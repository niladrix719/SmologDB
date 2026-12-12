package integration

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/niladrix719/smologdb/agent"
	"github.com/niladrix719/smologdb/auth"
	"github.com/niladrix719/smologdb/internalapi"
	"github.com/niladrix719/smologdb/netstorage"
	"github.com/niladrix719/smologdb/storage"
)

// A cluster where every hop is HTTPS: agent -> router -> storage node, and proxy -> router.
func TestTLSEndToEnd(t *testing.T) {
	creds := auth.Creds{Username: "smologdb", Password: "cluster-secret"}

	st := newStorage(t, nil)
	node := httptest.NewTLSServer(auth.Require(creds, internalapi.NewStorageNodeHandler(st)))
	defer node.Close()

	// Every httptest TLS server uses the same certificate, so one pool trusts them all.
	pool := x509.NewCertPool()
	pool.AddCert(node.Certificate())
	trusted := &tls.Config{RootCAs: pool}

	cluster := netstorage.NewStorage(&netstorage.Config{Addrs: []string{node.Listener.Addr().String()}, Creds: creds, TLS: trusted})
	defer cluster.MustClose()
	router := httptest.NewTLSServer(auth.Require(creds, internalapi.NewStorageNodeHandler(cluster)))
	defer router.Close()

	newAgent := func(c *tls.Config) *agent.Agent {
		return agent.NewAgent(&agent.Config{
			Addrs:            []string{router.Listener.Addr().String()},
			DataPath:         t.TempDir(),
			Creds:            creds,
			TLS:              c,
			RetryMinInterval: 20 * time.Millisecond,
			RetryMaxInterval: 200 * time.Millisecond,
		})
	}
	all := &storage.Query{MinTimestamp: math.MinInt64, MaxTimestamp: math.MaxInt64}
	row := func(msg string) []storage.Row {
		return []storage.Row{testRow(1, time.Now().UnixNano(), "_msg", msg)}
	}

	ag := newAgent(trusted)
	defer ag.MustClose()
	ag.MustAddRows(row("over tls"))
	ag.MustFlush()
	if !ag.WaitDrained(10 * time.Second) {
		t.Fatalf("agent did not drain over HTTPS: %+v", ag.Stats())
	}
	cluster.MustForceFlush() // the router calls force_flush on the node over HTTPS
	st.MustForceFlush()
	if rows, _ := cluster.Search(all); len(rows) != 1 {
		t.Fatalf("%d rows over HTTPS, want 1", len(rows))
	}

	// An agent that doesn't trust the certificate sends nothing, and keeps its rows.
	untrusting := newAgent(&tls.Config{RootCAs: x509.NewCertPool()})
	defer untrusting.MustClose()
	untrusting.MustAddRows(row("never sent"))
	untrusting.MustFlush()
	if untrusting.WaitDrained(500 * time.Millisecond) {
		t.Fatal("an agent that does not trust the router drained its queue")
	}
	if s := untrusting.Stats()[0]; s.Retries == 0 || s.Queue.BlocksDropped != 0 {
		t.Fatalf("want retries and no dropped blocks, got %+v", s)
	}

	// The proxy trusts the router through BackendTLS.
	cfgPath := filepath.Join(t.TempDir(), "auth.json")
	cfgJSON := fmt.Sprintf(`{"users":[{"name":"u","username":"u","password":"p","url_prefix":[%q]}]}`, router.URL)
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := auth.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.BackendCreds, cfg.BackendTLS = creds, trusted
	proxy := httptest.NewServer(auth.NewProxy(cfg))
	defer proxy.Close()

	req, err := http.NewRequest("GET", proxy.URL+internalapi.ForceFlushPath+"?version="+internalapi.ProtocolVersion, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("u", "p")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("proxy -> router over HTTPS answered %d, want 204", resp.StatusCode)
	}
}
