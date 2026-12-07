package storage_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/niladrix719/smologdb/storage"
)

func TestAggregate(t *testing.T) {
	rows := []storage.Row{
		testRow(1, 1, "service", "checkout", "level", "error", "duration", "120"),
		testRow(1, 2, "service", "auth", "level", "error", "duration", "30"),
		testRow(1, 3, "service", "checkout", "level", "info", "duration", "80"),
		testRow(1, 4, "service", "checkout", "level", "error"), // no duration
		testRow(1, 5, "level", "error", "duration", "abc"),     // no service, duration isn't a number
	}
	cases := []struct {
		query string
		rows  []storage.Row
		want  []string // one line per group: "name=value" fields in output order
	}{
		{"count()", rows, []string{"count=5"}},
		// avg only sees the 3 numbers: (120+30+80)/3
		{"count(), avg(duration)", rows, []string{"count=5 avg_duration=76.66666666666667"}},
		// groups come out in first-seen order; a row without the field lands in the "" group
		{"count() by service", rows, []string{
			"service=checkout count=3",
			"service=auth count=1",
			"service= count=1",
		}},
		{"count(), avg(duration) by service, level", rows, []string{
			"service=checkout level=error count=2 avg_duration=120",
			"service=auth level=error count=1 avg_duration=30",
			"service=checkout level=info count=1 avg_duration=80",
			"service= level=error count=1 avg_duration=NaN", // no number in the group
		}},
		{"sum(duration) as total, min(duration), max(duration) by service", rows, []string{
			"service=checkout total=200 min_duration=80 max_duration=120",
			"service=auth total=30 min_duration=30 max_duration=30",
			"service= total=NaN min_duration=NaN max_duration=NaN",
		}},
		{"count() by nosuchfield", rows, []string{"nosuchfield= count=5"}},

		// no rows: without by there's still one row, with by there are none (like VictoriaLogs)
		{"count(), avg(duration)", nil, []string{"count=0 avg_duration=NaN"}},
		{"count() by service", nil, nil},
	}
	for _, c := range cases {
		sq, err := storage.ParseStats(c.query, 0)
		if err != nil {
			t.Fatalf("ParseStats(%q): %v", c.query, err)
		}
		var got []string
		for _, r := range storage.Aggregate(sq, c.rows) {
			var fields []string
			for _, f := range r.Fields {
				fields = append(fields, f.Name+"="+f.Value)
			}
			got = append(got, strings.Join(fields, " "))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q on %d rows:\n got  %q\n want %q", c.query, len(c.rows), got, c.want)
		}
	}
}

func TestAggregateSortTop(t *testing.T) {
	// groups in first-seen order: auth (count 1, avg 100), checkout (3, 20), search (2, 60), "" (1, NaN)
	rows := []storage.Row{
		testRow(1, 1, "service", "auth", "duration", "100"),
		testRow(1, 2, "service", "checkout", "duration", "10"),
		testRow(1, 3, "service", "search", "duration", "50"),
		testRow(1, 4, "service", "checkout", "duration", "20"),
		testRow(1, 5, "level", "error"), // no service, no duration
		testRow(1, 6, "service", "search", "duration", "70"),
		testRow(1, 7, "service", "checkout", "duration", "30"),
	}
	codes := []storage.Row{
		testRow(1, 1, "code", "200"),
		testRow(1, 2, "code", "1000"),
		testRow(1, 3, "code", "404"),
	}
	cases := []struct {
		query string
		rows  []storage.Row
		col   string   // the by field to read from each output row
		want  []string // its value in each output row, in order
	}{
		{"count() by service", rows, "service", []string{"auth", "checkout", "search", ""}}, // no sort: first-seen

		// ties (auth and "" both have count 1) keep first-seen order, in both directions
		{"count() by service sort count desc", rows, "service", []string{"checkout", "search", "auth", ""}},
		{"count() by service sort count", rows, "service", []string{"auth", "", "search", "checkout"}},
		{"count() by service sort count asc", rows, "service", []string{"auth", "", "search", "checkout"}},

		// NaN goes last whatever the direction
		{"count(), avg(duration) by service sort avg_duration desc", rows, "service", []string{"auth", "search", "checkout", ""}},
		{"count(), avg(duration) by service sort avg_duration", rows, "service", []string{"checkout", "search", "auth", ""}},

		// sort by a by field: strings compare as strings...
		{"count() by service sort service", rows, "service", []string{"", "auth", "checkout", "search"}},
		{"count() by service sort service desc", rows, "service", []string{"search", "checkout", "auth", ""}},
		// ...and numbers as numbers (as strings it would be 1000, 200, 404)
		{"count() by code sort code", codes, "code", []string{"200", "404", "1000"}},

		// top without sort keeps the N groups with the most logs, most first (like VictoriaLogs' top pipe)
		{"count() by service top 2", rows, "service", []string{"checkout", "search"}},
		{"count() by service top 10", rows, "service", []string{"checkout", "search", "auth", ""}},
		{"avg(duration), count() by service top 1", rows, "service", []string{"checkout"}},  // not auth, the highest avg
		{"avg(duration) by service top 2", rows, "service", []string{"checkout", "search"}}, // ranks by logs even with no count() column
		// top with sort keeps the first N in the sort order
		{"count() by service sort count asc top 2", rows, "service", []string{"auth", ""}},
		{"count() by service sort service top 2", rows, "service", []string{"", "auth"}},
	}
	for _, c := range cases {
		sq, err := storage.ParseStats(c.query, 0)
		if err != nil {
			t.Fatalf("ParseStats(%q): %v", c.query, err)
		}
		var got []string
		for _, r := range storage.Aggregate(sq, c.rows) {
			v, _ := r.GetField(c.col)
			got = append(got, v)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q:\n got  %q\n want %q", c.query, got, c.want)
		}
	}
}

func TestAggregateEvery(t *testing.T) {
	at := func(h, m, s int) int64 { return time.Date(2026, 1, 1, h, m, s, 0, time.UTC).UnixNano() }
	// newest first, the way /select hands rows to Aggregate
	rows := []storage.Row{
		testRow(1, at(10, 2, 10), "service", "checkout"),
		testRow(1, at(10, 1, 20), "service", "auth"),
		testRow(1, at(10, 1, 10), "service", "checkout"),
		testRow(1, at(10, 0, 10), "service", "checkout"),
	}
	halfHours := []storage.Row{
		testRow(1, at(10, 40, 0), "service", "checkout"),
		testRow(1, at(10, 10, 0), "service", "checkout"),
	}
	cases := []struct {
		query  string
		offset time.Duration
		rows   []storage.Row
		want   []string // "HH:MM" of the bucket start (UTC), then the fields
	}{
		// one row per bucket, oldest bucket first even though the rows come newest first
		{"count() every 1m", 0, rows, []string{"10:00 count=1", "10:01 count=2", "10:02 count=1"}},
		{"count() every 5m", 0, rows, []string{"10:00 count=4"}},
		// the bucket is part of the group: the same service in two minutes is two groups
		{"count() by service every 1m", 0, rows, []string{
			"10:00 service=checkout count=1",
			"10:01 service=auth count=1",
			"10:01 service=checkout count=1",
			"10:02 service=checkout count=1",
		}},
		// an explicit sort wins over time order; ties keep time order
		{"count() every 1m sort count desc", 0, rows, []string{"10:01 count=2", "10:00 count=1", "10:02 count=1"}},

		// offset aligns buckets to local time: at UTC+0:30 an hour starts at :30 UTC
		{"count() every 1h", 0, halfHours, []string{"10:00 count=2"}},
		{"count() every 1h", 30 * time.Minute, halfHours, []string{"09:30 count=1", "10:30 count=1"}},
	}
	for _, c := range cases {
		sq, err := storage.ParseStats(c.query, 0)
		if err != nil {
			t.Fatalf("ParseStats(%q): %v", c.query, err)
		}
		sq.Offset = c.offset // set by the handler from the URL
		var got []string
		for _, r := range storage.Aggregate(sq, c.rows) {
			line := time.Unix(0, r.Timestamp).UTC().Format("15:04")
			for _, f := range r.Fields {
				line += " " + f.Name + "=" + f.Value
			}
			got = append(got, line)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q offset %v:\n got  %q\n want %q", c.query, c.offset, got, c.want)
		}
	}
}
