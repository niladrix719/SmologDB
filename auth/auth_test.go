package auth

import (
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var ok = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })

func basic(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// Require refuses requests without the login, and leaves /health open.
func TestRequire(t *testing.T) {
	h := Require(Creds{Username: "agent", Password: "s3cret"}, ok)
	for _, c := range []struct {
		name, path, auth string
		want             int
	}{
		{"no credentials", "/select", "", 401},
		{"wrong password", "/select", basic("agent", "nope"), 401},
		{"wrong user", "/select", basic("root", "s3cret"), 401},
		{"a bearer token instead", "/select", "Bearer s3cret", 401},
		{"right", "/select", basic("agent", "s3cret"), 200},
		{"health stays open", "/health", "", 200},
	} {
		r := httptest.NewRequest("GET", c.path, nil)
		if c.auth != "" {
			r.Header.Set("Authorization", c.auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: status %d, want %d", c.name, w.Code, c.want)
		}
		if w.Code == 401 && !strings.HasPrefix(w.Header().Get("WWW-Authenticate"), "Basic") {
			t.Errorf("%s: 401 without WWW-Authenticate: Basic, so browsers and curl won't ask for a password", c.name)
		}
	}

	w := httptest.NewRecorder()
	Require(Creds{}, ok).ServeHTTP(w, httptest.NewRequest("GET", "/select", nil))
	if w.Code != 200 {
		t.Errorf("empty Creds: status %d, want 200 (auth off)", w.Code)
	}
}

// Transport adds the login to a copy of the request.
func TestTransport(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") }))
	defer srv.Close()

	client := &http.Client{Transport: &Transport{Creds: Creds{Username: "agent", Password: "s3cret"}, Base: http.DefaultTransport}}
	req, _ := http.NewRequest("GET", srv.URL, nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got != basic("agent", "s3cret") {
		t.Errorf("the server got Authorization %q, want the agent's credentials", got)
	}
	if req.Header.Get("Authorization") != "" {
		t.Error("Transport changed the caller's request: clone it first")
	}
}

func loadJSON(t *testing.T, js string) (*Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	return LoadConfig(path)
}

// LoadConfig reads a good file and refuses bad ones.
func TestLoadConfig(t *testing.T) {
	cfg, err := loadJSON(t, `{"users":[
		{"name":"grafana","bearer_token":"tok","url_prefix":["http://r1:9000","http://r2:9000"],"load_balancing_policy":"first_available"},
		{"name":"agent","username":"agent","password":"pw","url_map":[{"src_paths":["/internal/insert"],"url_prefix":["http://r1:9000"]}]}]}`)
	if err != nil {
		t.Fatalf("a good config: %v", err)
	}
	if len(cfg.Users) != 2 {
		t.Fatalf("loaded %d users, want 2: is the file being decoded?", len(cfg.Users))
	}
	if n := len(cfg.Users[0].backends); n != 2 {
		t.Errorf("grafana has %d backends, want 2", n)
	}
	if m := &cfg.Users[1].URLMap[0]; len(m.backends) != 1 {
		t.Errorf("agent's url_map has %d backends, want 1", len(m.backends))
	}

	for name, js := range map[string]string{
		"a misspelled field":       `{"users":[{"bearer_token":"a","pasword":"b","url_prefix":["http://x"]}]}`,
		"no credentials":           `{"users":[{"url_prefix":["http://x"]}]}`,
		"a shared token":           `{"users":[{"bearer_token":"a","url_prefix":["http://x"]},{"bearer_token":"a","url_prefix":["http://y"]}]}`,
		"nowhere to go":            `{"users":[{"bearer_token":"a"}]}`,
		"text after the JSON":      `{"users":[{"bearer_token":"t","url_prefix":["http://a"]}]} {"users":[]}`,
		"a url_map with no paths":  `{"users":[{"bearer_token":"a","url_map":[{"url_prefix":["http://x"]}]}]}`,
		"a path without the slash": `{"users":[{"bearer_token":"a","url_map":[{"src_paths":["select"],"url_prefix":["http://x"]}]}]}`,
		"a url_map with no URLs":   `{"users":[{"bearer_token":"a","url_map":[{"src_paths":["/select"]}]}]}`,
		"a bad URL":                `{"users":[{"bearer_token":"a","url_prefix":["://x"]}]}`,
		"an unknown policy":        `{"users":[{"bearer_token":"a","url_prefix":["http://x"],"load_balancing_policy":"random"}]}`,
	} {
		if _, err := loadJSON(t, js); err == nil {
			t.Errorf("%s: loaded, want an error", name)
		}
	}
}

func route(policy string, n int) *Route {
	r := &Route{LoadBalancingPolicy: policy}
	for i := range n {
		r.backends = append(r.backends, &backend{url: &url.URL{Scheme: "http", Host: fmt.Sprintf("b%d", i)}})
	}
	return r
}

func index(r *Route, b *backend) int {
	for i, x := range r.backends {
		if x == b {
			return i
		}
	}
	return -1
}

// least_loaded takes turns between idle backends and avoids busy and broken ones.
func TestLeastLoaded(t *testing.T) {
	r := route("", 3)
	// Idle backends take turns.
	var order []int
	for range 6 {
		b := r.pick()
		order = append(order, index(r, b))
		if b != nil {
			b.done()
		}
	}
	if fmt.Sprint(order) != "[0 1 2 0 1 2]" {
		t.Errorf("idle backends picked in order %v, want them to take turns", order)
	}

	r.backends[0].concurrent.Store(3)
	r.backends[1].concurrent.Store(1)
	r.backends[2].concurrent.Store(2)
	b := r.pick()
	if index(r, b) != 1 || b.concurrent.Load() != 2 {
		t.Fatalf("all busy: picked %d, want 1 (fewest in flight), counted as one more", index(r, b))
	}
	r.backends[1].broken.Store(true)
	if i := index(r, r.pick()); i != 2 {
		t.Errorf("1 broken: picked %d, want 2, the least loaded of the rest", i)
	}
	for _, b := range r.backends {
		b.broken.Store(true)
	}
	if i := index(r, r.pick()); i != 0 {
		t.Errorf("all broken: picked %d, want 0, the first", i)
	}
}

// first_available sticks to the first healthy backend.
func TestFirstAvailable(t *testing.T) {
	r := route("first_available", 3)
	r.backends[0].concurrent.Store(100)
	if i := index(r, r.pick()); i != 0 {
		t.Errorf("picked %d, want 0 however busy it is", i)
	}
	r.backends[0].broken.Store(true)
	if i := index(r, r.pick()); i != 1 {
		t.Errorf("0 broken: picked %d, want 1", i)
	}
	for _, b := range r.backends {
		b.broken.Store(true)
	}
	if i := index(r, r.pick()); i != 0 {
		t.Errorf("all broken: picked %d, want 0, the first", i)
	}
}

// deadAddr is a local address nothing listens on.
func deadAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

// A broken backend is used again once it accepts connections.
func TestBrokenBackendComesBack(t *testing.T) {
	addr := deadAddr(t)
	b := &backend{url: &url.URL{Scheme: "http", Host: addr}}
	b.setBroken(20 * time.Millisecond)
	b.setBroken(20 * time.Millisecond) // a second failure on a broken backend is fine
	time.Sleep(100 * time.Millisecond)
	if !b.broken.Load() {
		t.Fatal("not broken while nothing listens")
	}

	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("can't listen on %s again: %v", addr, err)
	}
	defer l.Close()
	for deadline := time.Now().Add(2 * time.Second); b.broken.Load(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still broken 2s after the backend came back")
		}
	}
}

// backendNamed answers with its name, the request it got, and the Authorization header it got.
func backendNamed(t *testing.T, name string) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s %s auth=%q body=%q", name, r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func proxyFor(t *testing.T, js string) *Proxy {
	t.Helper()
	cfg, err := loadJSON(t, js)
	if err != nil {
		t.Fatal(err)
	}
	return NewProxy(cfg)
}

func call(p *Proxy, method, target, auth, body string) (int, string) {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if auth != "" {
		r.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// The proxy lets in only users from its config.
func TestProxyAuth(t *testing.T) {
	a := backendNamed(t, "a")
	p := proxyFor(t, fmt.Sprintf(`{"users":[
		{"name":"grafana","bearer_token":"tok","url_prefix":[%q]},
		{"name":"agent","username":"agent","password":"pw","url_prefix":[%q]}]}`, a, a))
	for _, c := range []struct {
		auth string
		want int
	}{
		{"", 401},
		{"Bearer nope", 401},
		{"Bearer ", 401},
		{basic("agent", "nope"), 401},
		{basic("", ""), 401},
		{"Bearer tok", 200},
		{basic("agent", "pw"), 200},
	} {
		if code, body := call(p, "GET", "/select", c.auth, ""); code != c.want {
			t.Errorf("Authorization %q: status %d (%s), want %d", c.auth, code, body, c.want)
		}
	}
	if _, body := call(p, "GET", "/select", "Bearer tok", ""); !strings.Contains(body, `auth=""`) {
		t.Errorf("the backend got the caller's Authorization header: %s", body)
	}
}

// src_paths picks the backends, the user's url_prefix is the default.
func TestProxyRoutes(t *testing.T) {
	sel, ins, def := backendNamed(t, "select"), backendNamed(t, "insert"), backendNamed(t, "default")
	p := proxyFor(t, fmt.Sprintf(`{"users":[{"bearer_token":"tok","url_prefix":[%q],"url_map":[
		{"src_paths":["/select","/hits"],"url_prefix":[%q]},
		{"src_paths":["/internal/insert"],"url_prefix":[%q]}]}]}`, def, sel, ins))
	for path, want := range map[string]string{
		"/select?q=ERROR+-debug&limit=5": "select GET /select?q=ERROR+-debug&limit=5 ",
		"/hits":                          "select GET /hits ",
		"/internal/insert":               "insert GET /internal/insert ",
		"/select2":                       "default GET /select2 ", // the whole path has to be equal, not just start the same
		"/":                              "default GET / ",
	} {
		if code, body := call(p, "GET", path, "Bearer tok", ""); code != 200 || !strings.HasPrefix(body, want) {
			t.Errorf("%s: %d %q, want 200 from %q", path, code, body, want)
		}
	}

	noDefault := proxyFor(t, fmt.Sprintf(`{"users":[{"bearer_token":"tok","url_map":[{"src_paths":["/select"],"url_prefix":[%q]}]}]}`, sel))
	if code, _ := call(noDefault, "GET", "/internal/insert", "Bearer tok", ""); code != 400 {
		t.Errorf("a path no route matches: status %d, want 400", code)
	}
}

// A request to a dead backend goes to the next one, body included.
func TestProxyRetriesOnADeadBackend(t *testing.T) {
	live := backendNamed(t, "live")
	p := proxyFor(t, fmt.Sprintf(`{"users":[{"bearer_token":"tok","url_prefix":["http://%s",%q]}]}`, deadAddr(t), live))
	for i := range 4 {
		code, body := call(p, "POST", "/internal/insert", "Bearer tok", "rows")
		if code != 200 || !strings.HasPrefix(body, `live POST /internal/insert auth="" body="rows"`) {
			t.Errorf("request %d: %d %q, want it sent on to live with its body", i, code, body)
		}
	}
}

// With every backend down the caller gets 502.
func TestProxyAllBackendsDown(t *testing.T) {
	p := proxyFor(t, fmt.Sprintf(`{"users":[{"bearer_token":"tok","url_prefix":["http://%s","http://%s"]}]}`, deadAddr(t), deadAddr(t)))
	if code, body := call(p, "GET", "/select", "Bearer tok", ""); code != 502 {
		t.Errorf("status %d (%s), want 502", code, body)
	}
}

// Listed statuses are retried, others are passed to the caller.
func TestProxyRetryStatusCodes(t *testing.T) {
	var busyHits atomic.Int32
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		busyHits.Add(1)
		w.Header().Set("Retry-After", "1")
		http.Error(w, "busy", 503)
	}))
	defer busy.Close()
	live := backendNamed(t, "live")

	retrying := proxyFor(t, fmt.Sprintf(`{"users":[{"bearer_token":"tok","load_balancing_policy":"first_available",
		"retry_status_codes":[503],"url_prefix":[%q,%q]}]}`, busy.URL, live))
	if code, body := call(retrying, "POST", "/internal/insert", "Bearer tok", "rows"); code != 200 || !strings.Contains(body, `body="rows"`) {
		t.Errorf("503 listed in retry_status_codes: %d %q, want 200 from live with the body", code, body)
	}

	plain := proxyFor(t, fmt.Sprintf(`{"users":[{"bearer_token":"tok","load_balancing_policy":"first_available","url_prefix":[%q,%q]}]}`, busy.URL, live))
	r := httptest.NewRequest("GET", "/select", nil)
	r.Header.Set("Authorization", "Bearer tok")
	w := httptest.NewRecorder()
	plain.ServeHTTP(w, r)
	if w.Code != 503 || w.Header().Get("Retry-After") != "1" {
		t.Errorf("503 not listed: status %d, Retry-After %q, want the backend's 503 and headers passed through", w.Code, w.Header().Get("Retry-After"))
	}
	if busyHits.Load() != 2 {
		t.Errorf("the busy backend got %d requests, want 2", busyHits.Load())
	}
}

// The backend gets the cluster's login, never the caller's. TODO 5.2, NewProxy's client.
func TestProxySendsTheClusterLogin(t *testing.T) {
	a := backendNamed(t, "a")
	cfg, err := loadJSON(t, fmt.Sprintf(`{"users":[{"name":"app","username":"app","password":"app-pass","url_prefix":[%q]}]}`, a))
	if err != nil {
		t.Fatal(err)
	}
	cfg.BackendCreds = Creds{Username: "smologdb", Password: "cluster-secret"}
	_, body := call(NewProxy(cfg), "GET", "/select", basic("app", "app-pass"), "")
	if want := fmt.Sprintf("auth=%q", basic("smologdb", "cluster-secret")); !strings.Contains(body, want) {
		t.Errorf("the backend saw %s, want the cluster login %s", body, want)
	}
	if strings.Contains(body, basic("app", "app-pass")) {
		t.Error("the caller's own login reached the backend")
	}
}
