package auth

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"
)

type Proxy struct {
	users       map[string]*User
	client      *http.Client
	failTimeout time.Duration
}

func NewProxy(cfg *Config) *Proxy {
	users := map[string]*User{}
	for i := range cfg.Users {
		u := &cfg.Users[i]
		if u.BearerToken != "" {
			users["Bearer "+u.BearerToken] = u
		}
		if u.Username != "" {
			login := base64.StdEncoding.EncodeToString([]byte(u.Username + ":" + u.Password))
			users["Basic "+login] = u
		}
	}
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.TLSClientConfig = cfg.BackendTLS
	return &Proxy{
		users:       users,
		client:      &http.Client{Transport: &Transport{Creds: cfg.BackendCreds, Base: base}, Timeout: 30 * time.Second},
		failTimeout: 3 * time.Second,
	}
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u := p.users[r.Header.Get("Authorization")]
	if u == nil {
		w.Header().Set("WWW-Authenticate", `Basic realm="smologdb"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	route := &u.Route
	for i := range u.URLMap {
		if slices.Contains(u.URLMap[i].SrcPaths, r.URL.Path) {
			route = &u.URLMap[i].Route
			break
		}
	}
	if len(route.backends) == 0 {
		http.Error(w, "missing route for "+r.URL.Path, http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		http.Error(w, "cannot read the request body", http.StatusBadRequest)
		return
	}
	for range len(route.backends) {
		b := route.pick()
		retry := p.forward(w, r, body, b, route.RetryStatusCodes)
		b.done()
		if !retry {
			return
		}
		b.setBroken(p.failTimeout)
	}
	http.Error(w, fmt.Sprintf("all %d backends are unavailable", len(route.backends)), http.StatusBadGateway)
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, body []byte, b *backend, retryCodes []int) (retry bool) {
	target := b.url.JoinPath(r.URL.EscapedPath())
	target.RawQuery = r.URL.RawQuery

	req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, "cannot build the request to the backend", http.StatusInternalServerError)
		return false
	}
	req.Header = r.Header.Clone()
	req.Header.Del("Authorization")

	resp, err := p.client.Do(req)
	if err != nil {
		return r.Context().Err() == nil
	}
	defer resp.Body.Close()
	if slices.Contains(retryCodes, resp.StatusCode) {
		return true
	}
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
	return false
}
