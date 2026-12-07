package storage_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/niladrix719/smologdb/storage"
)

func TestParseStats(t *testing.T) {
	count := storage.Agg{Func: storage.AggCount, Name: "count"}
	cases := []struct {
		in      string // the whole query; ParseStats gets the part after "|", as ParseQuery will pass it
		want    *storage.StatsQuery
		wantErr string
	}{
		{in: "ERROR | count()", want: &storage.StatsQuery{Aggs: []storage.Agg{count}}},
		{in: "ERROR | count(), avg(duration) as d", want: &storage.StatsQuery{Aggs: []storage.Agg{
			count, {Func: storage.AggAvg, Field: "duration", Name: "d"},
		}}},
		{in: "ERROR | max(bytes)", want: &storage.StatsQuery{Aggs: []storage.Agg{
			{Func: storage.AggMax, Field: "bytes", Name: "max_bytes"},
		}}},
		{in: "ERROR | count() by service top 5", want: &storage.StatsQuery{Aggs: []storage.Agg{count}, By: []string{"service"}, Top: 5}},
		{in: "ERROR | count() by a, b every auto", want: &storage.StatsQuery{Aggs: []storage.Agg{count}, By: []string{"a", "b"}, Every: true}},
		{in: "ERROR | count() every 5m", want: &storage.StatsQuery{Aggs: []storage.Agg{count}, Every: true, Step: 5 * time.Minute}},
		{in: "ERROR | count() sort count desc", want: &storage.StatsQuery{Aggs: []storage.Agg{count}, Sort: "count", Desc: true}},
		{in: "ERROR | count() sort count asc", want: &storage.StatsQuery{Aggs: []storage.Agg{count}, Sort: "count"}},
		{in: "ERROR | count() sort count", want: &storage.StatsQuery{Aggs: []storage.Agg{count}, Sort: "count"}},
		{in: "ERROR | COUNT() BY service SORT count DESC", want: &storage.StatsQuery{Aggs: []storage.Agg{count}, By: []string{"service"}, Sort: "count", Desc: true}},
		// clauses come in any order, so sort may name a by field that comes after it
		{in: "ERROR | count() sort service by service", want: &storage.StatsQuery{Aggs: []storage.Agg{count}, By: []string{"service"}, Sort: "service"}},
		{in: "ERROR | count() as n sort n", want: &storage.StatsQuery{Aggs: []storage.Agg{{Func: storage.AggCount, Name: "n"}}, Sort: "n"}},
		{in: "ERROR | count() every 1m sort count", want: &storage.StatsQuery{Aggs: []storage.Agg{count}, Every: true, Step: time.Minute, Sort: "count"}},

		{in: "ERROR | foo()", wantErr: "col 9: unknown function foo"},
		{in: "ERROR | count(), foo()", wantErr: "col 18: unknown function foo"},
		{in: "ERROR | count(", wantErr: "col 15: expected )"},
		{in: "ERROR | avg()", wantErr: "col 13: expected a field name"},
		{in: "ERROR | count() by", wantErr: "col 19: expected a field name after by"},
		{in: "ERROR | count() top x", wantErr: "col 21: top needs a positive number"},
		{in: "ERROR | count() top 0", wantErr: "col 21: top needs a positive number"},
		{in: "ERROR | count() every 5x", wantErr: "col 23: bad duration 5x"},
		{in: "ERROR | count() banana", wantErr: "col 17: unknown clause banana"},
		{in: "ERROR | count() )", wantErr: "col 17: expected by, every, top or sort"},
		{in: `ERROR | count() by "svc`, wantErr: "col 20: unclosed quote"},

		// each clause at most once; the error points at the second one
		{in: "ERROR | count() top 5 top 10", wantErr: "col 23: top given twice"},
		{in: "ERROR | count() TOP 5 top 6", wantErr: "col 23: top given twice"},
		{in: "ERROR | count() every 1m every 5m", wantErr: "col 26: every given twice"},
		{in: "ERROR | count() by a by b", wantErr: "col 22: by given twice"},
		{in: "ERROR | count() sort count sort count", wantErr: "col 28: sort given twice"},
		// sort must name a by field or an aggregation, wherever the by clause is
		{in: "ERROR | count() by service sort nope", wantErr: "col 33: sort: no column named nope"},
		{in: "ERROR | count() sort nope by service", wantErr: "col 22: sort: no column named nope"},
		// top would cut (bucket, group) rows, not whole series; points at top
		{in: "ERROR | count() by service every 1m top 5", wantErr: "col 37: top can't be combined with every yet"},
		{in: "ERROR | count() top 5 by service every 1m", wantErr: "col 17: top can't be combined with every yet"},
		// two output columns with one name: one would overwrite the other
		{in: "ERROR | count(), count()", wantErr: "col 18: two columns named count"},
		{in: "ERROR | count() as n, avg(d) as n", wantErr: "col 23: two columns named n"},
		{in: "ERROR | count() as service by service", wantErr: "col 31: two columns named service"},
		{in: "ERROR | count() by a, a", wantErr: "col 23: two columns named a"},
	}
	for _, c := range cases {
		pipe := strings.IndexByte(c.in, '|')
		got, err := storage.ParseStats(c.in[pipe+1:], pipe+1)
		if c.wantErr != "" {
			if err == nil || err.Error() != c.wantErr {
				t.Errorf("%q: err = %v, want %q", c.in, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got  %+v\n want %+v", c.in, got, c.want)
		}
	}
}

func TestParseQuery(t *testing.T) {
	word := func(tok string) storage.Filter { return storage.Filter{Column: "_msg", Token: tok} }
	cases := []struct {
		in        string
		filters   []storage.Filter
		wantStats bool
		wantErr   string
	}{
		{in: "ERROR", filters: []storage.Filter{word("ERROR")}},
		{in: "ERROR | count()", filters: []storage.Filter{word("ERROR")}, wantStats: true},
		{in: "| count()", wantStats: true}, // no filters: every log
		// a | inside quotes is part of the search, not the split
		{in: `"a|b" | count()`, filters: []storage.Filter{{Column: "_msg", Token: "a|b", Kind: storage.MatchPhrase}}, wantStats: true},
		{in: `service:"x | y"`, filters: []storage.Filter{{Column: "service", Token: "x | y", Kind: storage.MatchPhrase}}},

		{in: "ERROR |", wantErr: "col 8: nothing after |"},
		{in: "ERROR |   ", wantErr: "col 8: nothing after |"},
		{in: `"oops | count()`, wantErr: "unclosed quote"}, // the | is inside the open quote, so ParseFilters sees it all
		// errors after the | count columns from the start of the whole query
		{in: "ERROR | foo()", wantErr: "col 9: unknown function foo"},
		// a bare | always splits now: foo|bar is the filter foo and the analysis bar
		{in: "foo|bar", wantErr: "col 8: expected ("},
	}
	for _, c := range cases {
		pq, err := storage.ParseQuery(c.in, "_msg")
		if c.wantErr != "" {
			if err == nil || err.Error() != c.wantErr {
				t.Errorf("%q: err = %v, want %q", c.in, err, c.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if !slices.Equal(pq.Filters, c.filters) {
			t.Errorf("%q: filters %+v, want %+v", c.in, pq.Filters, c.filters)
		}
		if (pq.Stats != nil) != c.wantStats {
			t.Errorf("%q: stats %+v, want stats: %v", c.in, pq.Stats, c.wantStats)
		}
	}
}
