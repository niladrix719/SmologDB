package storage

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

type aggState struct {
	rows          int
	n             int
	sum, min, max float64
}

type group struct {
	ts     int64
	by     []string
	states []aggState
}

func Aggregate(sq *StatsQuery, rows []Row) []Row {
	var groups []*group
	index := make(map[string]*group)
	for i := range rows {
		vals := make([]string, len(sq.By))
		for j, f := range sq.By {
			vals[j], _ = rows[i].GetField(f)
		}
		key := strings.Join(vals, "\x00")
		var b int64
		if sq.Every {
			b = BucketStart(rows[i].Timestamp, sq.Step, sq.Offset)
			key = strconv.FormatInt(b, 10) + "\x00" + key
		}
		g := index[key]
		if g == nil {
			g = &group{
				by:     vals,
				states: make([]aggState, len(sq.Aggs)),
			}
			if sq.Every {
				g.ts = b
			}
			index[key] = g
			groups = append(groups, g)
		}
		for j, a := range sq.Aggs {
			st := &g.states[j]
			st.rows++
			if a.Field == "" {
				continue
			}
			s, _ := rows[i].GetField(a.Field)
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				continue
			}
			if st.n == 0 || v < st.min {
				st.min = v
			}
			if st.n == 0 || v > st.max {
				st.max = v
			}
			st.sum += v
			st.n++
		}
	}
	if len(groups) == 0 && len(sq.By) == 0 {
		groups = append(groups, &group{states: make([]aggState, len(sq.Aggs))})
	}
	if sq.Top > 0 && sq.Sort == "" {
		slices.SortStableFunc(groups, func(a, b *group) int {
			return cmp.Compare(b.states[0].rows, a.states[0].rows)
		})
	}
	if sq.Every {
		slices.SortStableFunc(groups, func(a, b *group) int {
			return cmp.Compare(a.ts, b.ts)
		})
	}
	out := make([]Row, 0, len(groups))
	for _, g := range groups {
		var r Row
		for j, f := range sq.By {
			r.Fields = append(r.Fields, Field{Name: f, Value: g.by[j]})
		}
		for j, a := range sq.Aggs {
			r.Fields = append(r.Fields, Field{Name: a.Name, Value: g.states[j].result(a.Func)})
		}
		r.Timestamp = g.ts
		out = append(out, r)
	}

	if sq.Sort != "" {
		slices.SortStableFunc(out, func(a, b Row) int {
			va, _ := a.GetField(sq.Sort)
			vb, _ := b.GetField(sq.Sort)
			return compareValues(va, vb, sq.Desc)
		})
	}

	if sq.Top > 0 && len(out) > sq.Top {
		out = out[:sq.Top]
	}

	return out
}

func compareValues(a, b string, desc bool) int {
	v1, e1 := strconv.ParseFloat(a, 64)
	v2, e2 := strconv.ParseFloat(b, 64)
	if math.IsNaN(v1) && !math.IsNaN(v2) {
		return 1
	}
	if !math.IsNaN(v1) && math.IsNaN(v2) {
		return -1
	}
	if math.IsNaN(v1) && math.IsNaN(v2) {
		return 0
	}

	var val int
	if e1 != nil || e2 != nil {
		val = strings.Compare(a, b)
	} else {
		val = cmp.Compare(v1, v2)
	}

	if desc {
		val *= -1
	}

	return val
}

func (st *aggState) result(f AggFunc) string {
	if f == AggCount {
		return strconv.Itoa(st.rows)
	}
	if st.n == 0 {
		return "NaN"
	}
	v := st.sum
	switch f {
	case AggAvg:
		v = v / float64(st.n)
	case AggMin:
		v = st.min
	case AggMax:
		v = st.max
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func BucketStart(ts int64, step, offset time.Duration) int64 {
	s, off := int64(step), int64(offset)
	return (ts+off)/s*s - off
}
