package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/niladrix719/smologdb/storage"
)

func row(ts int64, msg string) storage.Row {
	return storage.Row{Timestamp: ts, StreamID: 1, Fields: []storage.Field{{Name: "_msg", Value: msg}}}
}

func get(t *testing.T, srv *httptest.Server, path string) (int, http.Header, []map[string]string) {
	t.Helper()
	resp, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var lines []map[string]string
	if resp.StatusCode == http.StatusOK {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			var m map[string]string
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Fatalf("GET %s: line %q is not a JSON object of strings: %v", path, sc.Text(), err)
			}
			lines = append(lines, m)
		}
	} else {
		io.Copy(io.Discard, resp.Body)
	}
	return resp.StatusCode, resp.Header, lines
}

func TestSelectEndpoint(t *testing.T) {
	s := storage.MustOpenStorage(t.TempDir(), &storage.Config{ShardsCount: 1})
	defer s.MustClose()
	now := time.Now().UnixNano()
	sec := int64(time.Second)
	s.MustAddRows([]storage.Row{
		row(now-2*int64(time.Hour), "ERROR ancient"),
		row(now-5*sec, "boot ok"),
		row(now-4*sec, "ERROR disk full"),
		row(now-3*sec, "request served"),
		row(now-2*sec, "ERROR timeout"),
		row(now-1*sec, "ERROR disk full again"),
	})
	s.MustForceFlush()
	srv := httptest.NewServer(newSelectHandler(s))
	defer srv.Close()

	code, header, lines := get(t, srv, "/select?q=ERROR&limit=2&since=1h")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if ct := header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-ndjson") {
		t.Errorf("Content-Type %q, want application/x-ndjson", ct)
	}
	if len(lines) != 2 || lines[0]["_msg"] != "ERROR disk full again" || lines[1]["_msg"] != "ERROR timeout" {
		t.Fatalf("got %v, want the 2 newest ERROR rows, newest first", lines)
	}
	if _, err := time.Parse(time.RFC3339Nano, lines[0]["_time"]); err != nil {
		t.Errorf("_time %q is not RFC 3339: %v", lines[0]["_time"], err)
	}

	if _, _, lines := get(t, srv, "/select?q=ancient&since=1h"); len(lines) != 0 {
		t.Errorf("since=1h returned %v, want nothing older than an hour", lines)
	}
	if _, _, lines := get(t, srv, "/select?q=ancient"); len(lines) != 1 {
		t.Errorf("no since returned %d rows for 'ancient', want 1 (no since means all time)", len(lines))
	}
	if _, _, lines := get(t, srv, "/select?q="+url.QueryEscape(`"disk full" -again`)); len(lines) != 1 || lines[0]["_msg"] != "ERROR disk full" {
		t.Errorf(`q="disk full" -again returned %v, want just "ERROR disk full"`, lines)
	}

	// A "|" query answers one line per group. It counts every match (limit=2 doesn't cut the
	// input, only the groups) and a group has no single time, so there's no _time.
	if _, _, lines := get(t, srv, "/select?limit=2&since=1h&q="+url.QueryEscape("ERROR | count()")); len(lines) != 1 || lines[0]["count"] != "3" {
		t.Errorf("ERROR | count() returned %v, want one line with count 3", lines)
	} else if _, ok := lines[0]["_time"]; ok {
		t.Errorf("ERROR | count() returned %v, want no _time on a stats row", lines)
	}
	if _, _, lines := get(t, srv, "/select?since=1h&q="+url.QueryEscape("disk | count() by _msg")); len(lines) != 2 || lines[0]["count"] != "1" || lines[1]["count"] != "1" {
		t.Errorf("disk | count() by _msg returned %v, want 2 groups of 1", lines)
	}
	if _, _, lines := get(t, srv, "/select?since=1h&limit=1&q="+url.QueryEscape("disk | count() by _msg")); len(lines) != 1 || lines[0]["count"] != "1" {
		t.Errorf("disk | count() by _msg with limit=1 returned %v, want 1 group (limit cuts the groups, like VictoriaLogs)", lines)
	}
	for _, limit := range []string{"0", "-1"} { // like a plain search, limit <= 0 means no limit
		if code, _, lines := get(t, srv, "/select?since=1h&limit="+limit+"&q="+url.QueryEscape("disk | count() by _msg")); code != http.StatusOK || len(lines) != 2 {
			t.Errorf("disk | count() by _msg with limit=%s: status %d, %v, want 200 and 2 groups", limit, code, lines)
		}
	}
	if code, _, lines := get(t, srv, "/select?q="+url.QueryEscape("nomatch | count() by _msg")); code != http.StatusOK || len(lines) != 0 {
		t.Errorf("nomatch | count() by _msg: status %d, %v, want 200 and no lines", code, lines)
	}

	// every: one line per time bucket, _time at the bucket start (shifted by offset), counts add up to all matches
	for _, c := range []struct {
		params       string
		step, offset time.Duration
	}{
		{"q=" + url.QueryEscape("ERROR | count() every 1m"), time.Minute, 0},
		{"q=" + url.QueryEscape("ERROR | count() every auto"), time.Minute, 0}, // since=1h: auto picks 1m, like /hits
		{"offset=30m&q=" + url.QueryEscape("ERROR | count() every 1h"), time.Hour, 30 * time.Minute},
	} {
		_, _, lines := get(t, srv, "/select?since=1h&"+c.params)
		total := 0
		for _, l := range lines {
			ts, err := time.Parse(time.RFC3339Nano, l["_time"])
			if err != nil {
				t.Errorf("%s: _time %q: %v", c.params, l["_time"], err)
				continue
			}
			if (ts.UnixNano()+int64(c.offset))%int64(c.step) != 0 {
				t.Errorf("%s: _time %s is not on a %v boundary with offset %v", c.params, ts, c.step, c.offset)
			}
			n, _ := strconv.Atoi(l["count"])
			total += n
		}
		if total != 3 {
			t.Errorf("%s: counts add up to %d in %v, want the 3 ERROR rows", c.params, total, lines)
		}
	}

	for _, bad := range []string{"/select?limit=abc", "/select?since=yesterday", "/select?offset=99h", "/select?q=" + url.QueryEscape(`"unclosed`), "/select?q=" + url.QueryEscape("ERROR | foo()")} {
		if code, _, _ := get(t, srv, bad); code != http.StatusBadRequest {
			t.Errorf("GET %s: status %d, want 400", bad, code)
		}
	}
}

// Each /select line keeps the row's field order, _time first: for a "|" query that's the by
// fields, then the aggregations in query order, which is how the UI knows the column order.
func TestSelectKeyOrder(t *testing.T) {
	s := storage.MustOpenStorage(t.TempDir(), &storage.Config{ShardsCount: 1})
	defer s.MustClose()
	s.MustAddRows([]storage.Row{row(time.Now().UnixNano(), "ERROR disk full")})
	s.MustForceFlush()
	srv := httptest.NewServer(newSelectHandler(s))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/select?since=1h&q=" + url.QueryEscape("ERROR | count(), avg(nope) as a by _msg every 1m"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	// A map would lose the order, so read the first line's keys as tokens.
	dec := json.NewDecoder(resp.Body)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		t.Fatalf("first token %v (%v), want {", tok, err)
	}
	var names []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			t.Fatal(err)
		}
		var v string
		if err := dec.Decode(&v); err != nil {
			t.Fatal(err)
		}
		names = append(names, k.(string))
	}
	if want := []string{"_time", "_msg", "count", "a"}; !slices.Equal(names, want) {
		t.Errorf("keys %q, want %q", names, want)
	}
}

// /hits draws a histogram of matching logs; it can't answer a "|" query, so it must refuse
// one instead of drawing the histogram of the filter part alone.
func TestHitsRejectsStatsQuery(t *testing.T) {
	s := storage.MustOpenStorage(t.TempDir(), &storage.Config{ShardsCount: 1})
	defer s.MustClose()
	srv := httptest.NewServer(newHitsHandler(s))
	defer srv.Close()

	// http.Get, not get(): get reads a 200 body as JSON lines of strings, and /hits answers numbers.
	for q, want := range map[string]int{"ERROR | count()": http.StatusBadRequest, "ERROR": http.StatusOK} {
		resp, err := http.Get(srv.URL + "/hits?q=" + url.QueryEscape(q))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("/hits?q=%s: status %d, want %d", q, resp.StatusCode, want)
		}
	}
}
