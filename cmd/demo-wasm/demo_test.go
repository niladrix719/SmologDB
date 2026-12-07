package main

import (
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func get(t *testing.T, now int64, path string, params url.Values) (int, string) {
	t.Helper()
	return serve(&url.URL{Path: path, RawQuery: params.Encode()}, now)
}

func TestGenerateIsStable(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).UnixNano()
	hour := generate(now-int64(time.Hour), now)
	if len(hour) < 2000 || len(hour) > 8000 {
		t.Fatalf("%d logs in an hour, want about %v", len(hour), perSec*3600)
	}
	for i := 1; i < len(hour); i++ {
		if hour[i].Timestamp > hour[i-1].Timestamp {
			t.Fatalf("not newest first at %d", i)
		}
	}
	// A later, overlapping window has the same logs where they overlap: Live adds lines on top
	// and never rewrites the past.
	later := generate(now-int64(30*time.Minute), now+int64(time.Minute))
	var overlap []any
	for _, r := range later {
		if r.Timestamp <= now {
			overlap = append(overlap, r)
		}
	}
	var want []any
	for _, r := range hour {
		if r.Timestamp >= now-int64(30*time.Minute) {
			want = append(want, r)
		}
	}
	if !reflect.DeepEqual(overlap, want) {
		t.Errorf("the last 30 minutes differ between two windows: %d vs %d logs", len(overlap), len(want))
	}
}

func TestServe(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).UnixNano()

	// /hits counts what /select would list
	code, body := get(t, now, "/hits", url.Values{"q": {"ERROR"}, "since": {"1h"}, "offset": {"330m"}})
	var hits struct{ Counts []int }
	if code != 200 || json.Unmarshal([]byte(body), &hits) != nil {
		t.Fatalf("/hits: %d %s", code, body)
	}
	total := 0
	for _, n := range hits.Counts {
		total += n
	}
	_, lines := get(t, now, "/select", url.Values{"q": {"ERROR"}, "since": {"1h"}, "limit": {"0"}})
	if n := strings.Count(lines, "\n"); n != total || n == 0 {
		t.Errorf("/hits counts %d ERROR logs, /select lists %d", total, n)
	}
	if !strings.HasPrefix(lines, `{"_time":"`) || !strings.Contains(lines, `"level":"error"`) {
		t.Errorf("/select line: %.200s", lines)
	}

	// a | query: by fields first, then the aggregations in query order
	_, body = get(t, now, "/select", url.Values{"q": {"| count(), avg(duration) by service sort count desc"}, "since": {"1h"}})
	first := body[:strings.IndexByte(body, '\n')]
	if !strings.HasPrefix(first, `{"service":"checkout","count":"`) || !strings.Contains(first, `"avg_duration":"`) {
		t.Errorf("first group %s, want checkout (the busiest) with count then avg_duration", first)
	}

	for _, bad := range []url.Values{{"q": {"ERROR | foo()"}}, {"since": {"soon"}}, {"offset": {"99h"}}} {
		if code, _ := get(t, now, "/select", bad); code != 400 {
			t.Errorf("%v: status %d, want 400", bad, code)
		}
	}
	if code, _ := get(t, now, "/hits", url.Values{"q": {"| count()"}, "since": {"1h"}}); code != 400 {
		t.Errorf("/hits with a | query: status %d, want 400", code)
	}
}

// A whole day is what "all time" asks for; it has to answer fast enough to feel live.
func TestServeADay(t *testing.T) {
	now := time.Now().UnixNano()
	began := time.Now()
	code, _ := get(t, now, "/select", url.Values{"q": {"| count() by service every auto"}})
	if took := time.Since(began); code != 200 || took > 2*time.Second {
		t.Errorf("a day of logs: status %d in %v", code, took)
	}
	t.Logf("a day of logs, aggregated, in %v", time.Since(began))
}
