// Command demo-wasm is smologdb in a browser tab, for the hosted demo. It makes up a day of
// logs and answers the UI's /select and /hits requests over them with the real query parser,
// filters and aggregation from package storage. Nothing leaves the page.
//
// Build it with make demo-wasm. serve mirrors newSelectHandler and newHitsHandler in
// cmd/smologdb: keep the two in step.
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/niladrix719/smologdb/storage"
)

// How far back the made-up logs go, and how many arrive in an average second.
const (
	history = 24 * time.Hour
	perSec  = 1.2
)

type service struct {
	name   string
	share  float64 // of all requests
	ms     float64 // typical duration
	errs   float64 // share of requests that fail
	routes []string
	fails  []string
}

var services = []service{
	{"checkout", 0.30, 120, 0.04, []string{"POST /cart/checkout", "GET /cart", "POST /cart/items"}, []string{"payment step timed out", "cart not found"}},
	{"search", 0.28, 70, 0.02, []string{"GET /search", "GET /search/suggest"}, []string{"index shard unavailable"}},
	{"auth", 0.20, 35, 0.03, []string{"POST /login", "POST /token/refresh"}, []string{"invalid token", "too many attempts"}},
	{"payments", 0.12, 280, 0.05, []string{"POST /charge", "POST /refund"}, []string{"charge failed: card_declined", "charge failed: gateway timeout"}},
	{"inventory", 0.10, 55, 0.02, []string{"GET /stock", "PUT /stock"}, []string{"stock lookup failed"}},
}

// splitmix64: a few lines, fast, and the same numbers for the same seed everywhere.
type rng uint64

func (r *rng) next() uint64 {
	*r += 0x9e3779b97f4a7c15
	z := uint64(*r)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *rng) float() float64 { return float64(r.next()>>11) / (1 << 53) }

// generate makes the logs with timestamps in [from, to], newest first. Each second's logs
// depend only on that second, so overlapping windows agree. Traffic follows the clock, and
// two incidents repeat through the day: payments failing for 15 minutes every 6 hours, and
// checkout running 3x slower for 20 minutes every 4 hours.
func generate(from, to int64) []storage.Row {
	var rows []storage.Row
	for sec := to / 1e9; sec >= from/1e9; sec-- {
		r := rng(sec)
		hour := float64(sec%86400) / 3600
		n := perSec * (1 + 0.5*math.Sin((hour-9)/24*2*math.Pi)) // busiest mid-afternoon UTC
		count := int(n)
		if r.float() < n-float64(count) {
			count++
		}
		for range count {
			ts := sec*1e9 + int64(r.next()%1e9)
			if ts < from || ts > to {
				continue
			}
			rows = append(rows, logLine(&r, sec, ts))
		}
	}
	slices.SortFunc(rows, func(a, b storage.Row) int { return cmp.Compare(b.Timestamp, a.Timestamp) })
	return rows
}

func logLine(r *rng, sec, ts int64) storage.Row {
	pick := r.float()
	s := services[len(services)-1]
	for _, c := range services {
		if pick < c.share {
			s = c
			break
		}
		pick -= c.share
	}
	errs, ms := s.errs, s.ms
	if s.name == "payments" && sec%(6*3600) < 15*60 {
		errs = 0.6
	}
	if s.name == "checkout" && sec%(4*3600) < 20*60 {
		ms *= 3
	}
	// log-normal around ms: most requests near it, a long slow tail
	u1, u2 := max(r.float(), 1e-12), r.float()
	dur := int(ms * math.Exp(0.35*math.Sqrt(-2*math.Log(u1))*math.Cos(2*math.Pi*u2)))
	route := s.routes[r.next()%uint64(len(s.routes))]
	host := fmt.Sprintf("web-%d", 1+r.next()%4)

	level, status, msg := "INFO", 200, ""
	switch {
	case r.float() < errs:
		level, status = "ERROR", []int{500, 502, 503}[r.next()%3]
		msg = fmt.Sprintf("ERROR %s %d %s", route, status, s.fails[r.next()%uint64(len(s.fails))])
	case float64(dur) > 2.5*s.ms:
		level = "WARN"
		msg = fmt.Sprintf("WARN %s %d slow request in %dms", route, status, dur)
	default:
		msg = fmt.Sprintf("INFO %s %d in %dms", route, status, dur)
	}
	return storage.Row{Timestamp: ts, Fields: []storage.Field{
		{Name: "_msg", Value: msg},
		{Name: "service", Value: s.name},
		{Name: "level", Value: strings.ToLower(level)},
		{Name: "status", Value: strconv.Itoa(status)},
		{Name: "duration", Value: strconv.Itoa(dur)},
		{Name: "host", Value: host},
	}}
}

// serve answers one of the router's URLs, as the router would: status and body.
func serve(u *url.URL, now int64) (int, string) {
	params := u.Query()
	pq, err := storage.ParseQuery(params.Get("q"), "_msg")
	if err != nil {
		return 400, "bad q: " + err.Error()
	}
	var since, offset time.Duration
	if v := params.Get("since"); v != "" {
		if since, err = time.ParseDuration(v); err != nil || since < 0 || (since == 0 && u.Path == "/hits") {
			return 400, "bad since"
		}
	}
	if v := params.Get("offset"); v != "" {
		if offset, err = time.ParseDuration(v); err != nil || offset < -14*time.Hour || offset > 14*time.Hour {
			return 400, "bad offset"
		}
	}
	from := now - int64(history)
	if since > 0 {
		from = max(from, now-int64(since))
	}
	q := &storage.Query{MinTimestamp: from, MaxTimestamp: math.MaxInt64, Filters: pq.Filters}
	var rows []storage.Row
	for _, r := range generate(from, now) {
		if q.MatchesRow(&r) {
			rows = append(rows, r)
		}
	}

	// The time span the logs cover, as both handlers work it out.
	start, end := now, now
	if since > 0 {
		start = now - int64(since)
	}
	for _, r := range rows {
		if since == 0 {
			start = min(start, r.Timestamp)
		}
		end = max(end, r.Timestamp)
	}

	switch u.Path {
	case "/select":
		limit := 100
		if v := params.Get("limit"); v != "" {
			if limit, err = strconv.Atoi(v); err != nil {
				return 400, "bad limit"
			}
			limit = min(limit, 10000)
		}
		if pq.Stats != nil {
			pq.Stats.Offset = offset
			if pq.Stats.Every && pq.Stats.Step == 0 {
				pq.Stats.Step = time.Duration(autoStep(end - start))
			}
			rows = storage.Aggregate(pq.Stats, rows)
		}
		if limit > 0 && len(rows) > limit {
			rows = rows[:limit]
		}
		var out []byte
		for _, r := range rows {
			out = append(out, '{')
			add := func(k, v string) {
				if len(out) > 0 && out[len(out)-1] != '{' {
					out = append(out, ',')
				}
				kb, _ := json.Marshal(k)
				vb, _ := json.Marshal(v)
				out = append(append(append(out, kb...), ':'), vb...)
			}
			if pq.Stats == nil || pq.Stats.Every {
				add("_time", time.Unix(0, r.Timestamp).UTC().Format(time.RFC3339Nano))
			}
			for _, f := range r.Fields {
				add(f.Name, f.Value)
			}
			out = append(out, '}', '\n')
		}
		return 200, string(out)

	case "/hits":
		if pq.Stats != nil {
			return 400, "bad q: hits doesn't support a | part use /select"
		}
		step := autoStep(end - start)
		first := storage.BucketStart(start, time.Duration(step), offset)
		counts := make([]int, (end-first)/step+1)
		for _, r := range rows {
			counts[(r.Timestamp-first)/step]++
		}
		body, _ := json.Marshal(map[string]any{"start": first / 1e6, "step": step / 1e6, "counts": counts, "stats": nil})
		return 200, string(body)
	}
	return 404, "not found"
}

// autoStep is cmd/smologdb's: about 60 buckets over span.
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
