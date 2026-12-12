package main

import (
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestRouterServesUI(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	// runRouter waits for a signal, so it lives until the test binary exits.
	go runRouter([]string{"127.0.0.1:1"}, addr)

	client := &http.Client{Timeout: 5 * time.Second}
	get := func(path string) (int, string) {
		t.Helper()
		var res *http.Response
		for range 100 {
			if res, err = client.Get("http://" + addr + path); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(body)
	}

	code, page := get("/ui/")
	if code != 200 || !strings.Contains(page, "<title>SmologDB</title>") {
		t.Fatalf("GET /ui/: %d %.80q, want the UI page", code, page)
	}
	// The scripts live under _next/, which go:embed leaves out without "all:".
	script := regexp.MustCompile(`/ui/_next/[^"\\ ]+\.js`).FindString(page)
	if code, _ := get(script); script == "" || code != 200 {
		t.Errorf("GET script %q: %d, want 200", script, code)
	}

	// Another website must not be able to write with the browser's saved login.
	req, err := http.NewRequest("POST", "http://"+addr+"/select", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("cross-site POST: %d, want 403", res.StatusCode)
	}
}
