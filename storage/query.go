package storage

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type AggFunc uint8

const (
	AggCount AggFunc = iota
	AggCountDistinct
	AggSum
	AggAvg
	AggMin
	AggMax
	AggQuantile
	AggRate
)

type Agg struct {
	Func  AggFunc
	Field string
	Q     float64
	Name  string
}

type StatsQuery struct {
	Aggs   []Agg
	By     []string
	Every  bool
	Step   time.Duration
	Top    int
	Sort   string
	Desc   bool
	Offset time.Duration
}

type ParsedQuery struct {
	Filters []Filter
	Stats   *StatsQuery
}

type QueryError struct {
	Pos int
	Msg string
}

func (e *QueryError) Error() string { return fmt.Sprintf("col %d: %v", e.Pos+1, e.Msg) }

func ParseQuery(s, defaultColumn string) (*ParsedQuery, error) {
	pipe := splitPipe(s)
	filterPart := s
	if pipe >= 0 {
		filterPart = filterPart[:pipe]
	}
	filters, err := ParseFilters(filterPart, defaultColumn)
	if err != nil {
		return nil, err
	}
	pq := &ParsedQuery{Filters: filters}
	if pipe < 0 {
		return pq, nil
	}
	if strings.TrimSpace(s[pipe+1:]) == "" {
		return nil, &QueryError{Pos: pipe + 1, Msg: "nothing after |"}
	}
	pq.Stats, err = ParseStats(s[pipe+1:], pipe+1)
	if err != nil {
		return nil, err
	}
	return pq, nil
}

func ParseFilters(s, defaultColumn string) ([]Filter, error) {
	var filters []Filter
	var err error
	i := 0
	for {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		if i >= len(s) {
			break
		}
		not := false
		if s[i] == '-' {
			i++
			not = true
		}
		colStart := i
		colEnd := colStart
		var columnName string
		var kind FilterKind
		var token string
		for colEnd < len(s) && s[colEnd] != ' ' && s[colEnd] != '"' && s[colEnd] != '*' {
			if s[colEnd] == ':' {
				columnName = s[colStart:colEnd]
				i = colEnd + 1
				if i < len(s) && s[i] == '=' {
					kind = MatchExact
					i++
				}
				break
			}
			colEnd++
		}
		if columnName == "" {
			columnName = defaultColumn
		}
		if i >= len(s) || s[i] == ' ' {
			return nil, fmt.Errorf("missing value after %q", columnName)
		}

		if s[i] == '"' {
			tokStart := i + 1
			tokEnd := tokStart
			for tokEnd < len(s) && s[tokEnd] != '"' {
				tokEnd++
			}
			if tokEnd == len(s) {
				return nil, fmt.Errorf("unclosed quote")
			}
			token = s[tokStart:tokEnd]
			i = tokEnd + 1
			if kind != MatchExact {
				kind = MatchPhrase
			}
		} else {
			tokStart := i
			tokEnd := tokStart
			for tokEnd < len(s) && s[tokEnd] != ' ' {
				tokEnd++
			}
			token = s[tokStart:tokEnd]
			i = tokEnd
			if kind != MatchExact && strings.HasSuffix(token, "*") {
				token = token[:len(token)-1]
				kind = MatchPrefix
			}
		}
		words := Tokenize(nil, token)
		if token == "" || (len(words) == 0 && kind != MatchExact) {
			return nil, fmt.Errorf("nothing to search for in %q", token)
		}
		tokens := []string{token}
		if kind == MatchWord {
			tokens = words
		}
		for _, tok := range tokens {
			filters = append(filters, Filter{Column: columnName, Token: tok, Kind: kind, Not: not})
		}
		if len(filters) > 999 {
			return nil, errors.New("too many terms")
		}
	}
	return filters, err
}

func splitPipe(s string) int {
	inQuote := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQuote = !inQuote
		case '|':
			if !inQuote {
				return i
			}
		}
	}
	return -1
}

type tokenKind uint8

const (
	tokEOF tokenKind = iota
	tokWord
	tokString
	tokLParen
	tokRParen
	tokComma
	tokPipe
)

type token struct {
	kind tokenKind
	text string
	pos  int
}

func lex(s string, base int) ([]token, error) {
	var tokens []token
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t':
		case '(':
			tokens = append(tokens, token{kind: tokLParen, text: "(", pos: base + i})
		case ')':
			tokens = append(tokens, token{kind: tokRParen, text: ")", pos: base + i})
		case ',':
			tokens = append(tokens, token{kind: tokComma, text: ",", pos: base + i})
		case '|':
			tokens = append(tokens, token{kind: tokPipe, text: "|", pos: base + i})
		case '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				j++
			}
			if j >= len(s) {
				return nil, &QueryError{Msg: "unclosed quote", Pos: base + i}
			}
			tokens = append(tokens, token{kind: tokString, text: s[i+1 : j], pos: base + i})
			i = j
		default:
			j := i
			for j < len(s) && strings.IndexByte(" \t(),|\"", s[j]) < 0 {
				j++
			}
			tokens = append(tokens, token{kind: tokWord, text: s[i:j], pos: base + i})
			i = j - 1
		}
	}
	return append(tokens, token{kind: tokEOF, text: "", pos: base + len(s)}), nil
}

type parser struct {
	toks []token
	i    int
}

func (p *parser) peek() token { return p.toks[p.i] }

func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tokEOF {
		p.i++
	}
	return t
}

func (p *parser) expect(k tokenKind, what string) (token, error) {
	t := p.next()
	if t.kind != k {
		return t, &QueryError{Pos: t.pos, Msg: "expected " + what}
	}
	return t, nil
}

func (p *parser) isWord(w string) bool {
	t := p.peek()
	return t.kind == tokWord && strings.EqualFold(t.text, w)
}

func ParseStats(s string, base int) (*StatsQuery, error) {
	var tokens []token
	var err error
	tokens, err = lex(s, base)
	if err != nil {
		return nil, err
	}

	p := &parser{toks: tokens}
	sq := &StatsQuery{}
	names := map[string]bool{}
	for {
		start := p.peek().pos
		a, err := p.parseAgg()
		if err != nil {
			return nil, err
		}
		if ok := names[a.Name]; ok {
			return nil, &QueryError{Pos: start, Msg: "two columns named " + a.Name}
		}
		names[a.Name] = true
		sq.Aggs = append(sq.Aggs, a)
		if p.peek().kind != tokComma {
			break
		}
		p.next()
	}

	seen := map[string]bool{}
	var sortPos, topPos int
	for p.peek().kind != tokEOF {
		kw, err := p.expect(tokWord, "by, every, top or sort")
		if err != nil {
			return nil, err
		}
		if seen[strings.ToLower(kw.text)] {
			return nil, &QueryError{Pos: kw.pos, Msg: strings.ToLower(kw.text) + " given twice"}
		}
		seen[strings.ToLower(kw.text)] = true
		switch strings.ToLower(kw.text) {
		case "by":
			for {
				f, err := p.expect(tokWord, "a field name after by")
				if err != nil {
					return nil, err
				}
				if ok := names[f.text]; ok {
					return nil, &QueryError{Pos: f.pos, Msg: "two columns named " + f.text}
				}
				names[f.text] = true
				sq.By = append(sq.By, f.text)
				if p.peek().kind != tokComma {
					break
				}
				p.next()
			}
		case "every":
			sq.Every = true
			if p.isWord("auto") {
				p.next()
				break
			}
			d, err := p.expect(tokWord, "a duration value or auto")
			if err != nil {
				return nil, err
			}
			if sq.Step, err = time.ParseDuration(d.text); err != nil || sq.Step <= 0 {
				return nil, &QueryError{Pos: d.pos, Msg: "bad duration " + d.text}
			}
		case "top":
			top, err := p.expect(tokWord, "a numeric value after top")
			topPos = kw.pos
			if err != nil {
				return nil, err
			}
			if sq.Top, err = strconv.Atoi(top.text); err != nil || sq.Top <= 0 {
				return nil, &QueryError{Pos: top.pos, Msg: "top needs a positive number"}
			}
		case "sort":
			f, err := p.expect(tokWord, "a column name after sort")
			sortPos = f.pos
			if err != nil {
				return nil, err
			}
			sq.Sort = f.text
			if p.isWord("desc") {
				sq.Desc = true
				p.next()
			} else if p.isWord("asc") {
				p.next()
			}
		default:
			return nil, &QueryError{Pos: kw.pos, Msg: "unknown clause " + kw.text}
		}
	}
	if sq.Sort != "" && !names[sq.Sort] {
		return nil, &QueryError{Pos: sortPos, Msg: "sort: no column named " + sq.Sort}
	}
	if sq.Top > 0 && sq.Every {
		return nil, &QueryError{Pos: topPos, Msg: "top can't be combined with every yet"}
	}
	return sq, nil
}

func (p *parser) parseAgg() (Agg, error) {
	fn, err := p.expect(tokWord, "a agg function name")
	if err != nil {
		return Agg{}, err
	}
	if _, err = p.expect(tokLParen, "("); err != nil {
		return Agg{}, err
	}
	var a Agg
	switch strings.ToLower(fn.text) {
	case "count":
		a.Func, a.Name = AggCount, "count"
	case "avg":
		f, err := p.expect(tokWord, "a field name")
		if err != nil {
			return Agg{}, err
		}
		a.Func, a.Field, a.Name = AggAvg, f.text, "avg_"+f.text
	case "sum":
		f, err := p.expect(tokWord, "a field name")
		if err != nil {
			return Agg{}, err
		}
		a.Func, a.Field, a.Name = AggSum, f.text, "sum_"+f.text
	case "min":
		f, err := p.expect(tokWord, "a field name")
		if err != nil {
			return Agg{}, err
		}
		a.Func, a.Field, a.Name = AggMin, f.text, "min_"+f.text
	case "max":
		f, err := p.expect(tokWord, "a field name")
		if err != nil {
			return Agg{}, err
		}
		a.Func, a.Field, a.Name = AggMax, f.text, "max_"+f.text
	default:
		return Agg{}, &QueryError{Pos: fn.pos, Msg: "unknown function " + fn.text}
	}
	if _, err = p.expect(tokRParen, ")"); err != nil {
		return Agg{}, err
	}
	if p.isWord("as") {
		p.next()
		n, err := p.expect(tokWord, "a name after as")
		if err != nil {
			return Agg{}, err
		}
		a.Name = n.text
	}
	return a, nil
}
