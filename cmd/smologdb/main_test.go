package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHealthAndMetrics(t *testing.T) {
	srv := httptest.NewServer(withAdmin(http.NotFoundHandler()))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "ok" {
		t.Fatalf("/health: %d %q, want 200 ok", resp.StatusCode, body)
	}

	resp, err = http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	for _, name := range []string{"smologdb_parts_created_total", "smologdb_merges_total", "smologdb_bytes_live_on_disk"} {
		if !strings.Contains(string(body), "\n"+name+" ") && !strings.HasPrefix(string(body), name+" ") {
			t.Errorf("/metrics has no %s line:\n%s", name, body)
		}
	}

	resp, err = http.Get(srv.URL + "/anything-else")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("other paths: status %d, want them passed through to the role's handler", resp.StatusCode)
	}
}
