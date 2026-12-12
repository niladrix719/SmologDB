package integration

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/niladrix719/smologdb/agent"
	"github.com/niladrix719/smologdb/auth"
	"github.com/niladrix719/smologdb/internalapi"
	"github.com/niladrix719/smologdb/netstorage"
	"github.com/niladrix719/smologdb/storage"
)

// A cluster with the cluster login set: every port refuses a caller without it, and logs still
// travel proxy -> agent -> router -> storage node, because each hop sends the login.
func TestAuthEndToEnd(t *testing.T) {
	creds := auth.Creds{Username: "smologdb", Password: "cluster-secret"}

	st := newStorage(t, nil)
	node := httptest.NewServer(auth.Require(creds, internalapi.NewStorageNodeHandler(st)))
	defer node.Close()

	cluster := netstorage.NewStorage(&netstorage.Config{Addrs: []string{node.Listener.Addr().String()}, Creds: creds})
	defer cluster.MustClose()
	router := httptest.NewServer(auth.Require(creds, internalapi.NewStorageNodeHandler(cluster)))
	defer router.Close()

	newAgent := func(c auth.Creds) *agent.Agent {
		return agent.NewAgent(&agent.Config{
			Addrs:            []string{router.Listener.Addr().String()},
			DataPath:         t.TempDir(),
			Creds:            c,
			RetryMinInterval: 20 * time.Millisecond,
			RetryMaxInterval: 200 * time.Millisecond,
		})
	}
	ag := newAgent(creds)
	defer ag.MustClose()
	receiver := httptest.NewServer(auth.Require(creds, agent.NewReceiver(ag, &agent.ParseParams{StreamFields: []string{"app"}})))
	defer receiver.Close()

	// The proxy's one user may only ingest, and the proxy swaps their login for the cluster's.
	cfgPath := filepath.Join(t.TempDir(), "auth.json")
	cfgJSON := fmt.Sprintf(`{"users":[{"name":"writer","username":"writer","password":"w-pass",
		"url_map":[{"src_paths":["/ingest"],"url_prefix":[%q]}]}]}`, receiver.URL)
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := auth.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.BackendCreds = creds
	proxy := httptest.NewServer(auth.NewProxy(cfg))
	defer proxy.Close()

	do := func(method, url, user, pass, body string) int {
		t.Helper()
		req, err := http.NewRequest(method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	for name, base := range map[string]string{"storage node": node.URL, "router": router.URL, "agent": receiver.URL, "proxy": proxy.URL} {
		if got := do("POST", base+"/ingest", "", "", `{"_msg":"x"}`); got != http.StatusUnauthorized {
			t.Errorf("%s with no login answered %d, want 401", name, got)
		}
		if got := do("POST", base+"/ingest", "smologdb", "wrong", `{"_msg":"x"}`); got != http.StatusUnauthorized {
			t.Errorf("%s with a wrong password answered %d, want 401", name, got)
		}
	}
	if got := do("GET", node.URL+"/health", "", "", ""); got == http.StatusUnauthorized {
		t.Error("/health must stay open for load balancers")
	}
	if got := do("POST", proxy.URL+"/ingest", "writer", "w-pass", `{"_msg":"x"}`); got != http.StatusOK {
		t.Fatalf("the proxy's user got %d, want 200", got)
	}
	if got := do("GET", proxy.URL+"/select?q=x", "writer", "w-pass", ""); got != http.StatusBadRequest {
		t.Errorf("a user who may only ingest got %d from /select, want 400", got)
	}
	ag.WaitDrained(10 * time.Second)

	// A log goes through all four hops and is stored.
	const n = 300
	var sb strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, `{"_msg":"auth e2e","app":"app-%02d","seq":"%06d"}`+"\n", i%5, i)
	}
	if got := do("POST", proxy.URL+"/ingest", "writer", "w-pass", sb.String()); got != http.StatusOK {
		t.Fatalf("ingest through the proxy answered %d", got)
	}
	if !ag.WaitDrained(20 * time.Second) {
		t.Fatalf("agent did not drain to the router: %+v", ag.Stats())
	}
	cluster.MustForceFlush()
	st.MustForceFlush()
	all := &storage.Query{MinTimestamp: math.MinInt64, MaxTimestamp: math.MaxInt64}
	rows, _ := cluster.Search(all) // the router asks the node with the cluster login
	if want := n + 1; len(rows) != want {
		t.Fatalf("%d rows stored, want %d", len(rows), want)
	}

	// An agent with the wrong password must not lose its rows: they stay queued and it retries.
	bad := newAgent(auth.Creds{Username: "smologdb", Password: "wrong"})
	defer bad.MustClose()
	bad.MustAddRows([]storage.Row{testRow(1, time.Now().UnixNano(), "_msg", "never delivered")})
	bad.MustFlush()
	if bad.WaitDrained(500 * time.Millisecond) {
		t.Fatal("an agent with the wrong password drained its queue")
	}
	if s := bad.Stats()[0]; s.Retries == 0 || s.Queue.BlocksDropped != 0 {
		t.Fatalf("want retries and no dropped blocks, got %+v", s)
	}
	if rows, _ := cluster.Search(all); len(rows) != n+1 {
		t.Fatalf("a refused agent stored rows: %d, want %d", len(rows), n+1)
	}
}
