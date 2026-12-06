package storage_test

import (
	"reflect"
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
