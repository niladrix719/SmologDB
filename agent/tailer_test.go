package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/niladrix719/smologdb/storage"
)

func strs(lines [][]byte) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = string(l)
	}
	return out
}

func TestReadNewLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(offset int64) ([]string, int64) {
		lines, off, err := readNewLines(path, offset)
		if err != nil {
			t.Fatalf("readNewLines(%d): %v", offset, err)
		}
		return strs(lines), off
	}

	write("a\nbb\nccc")
	lines, off := read(0)
	if !slices.Equal(lines, []string{"a", "bb"}) || off != 5 {
		t.Fatalf("got %v, offset %d; want [a bb], 5. The partial line 'ccc' has no newline yet", lines, off)
	}

	write("a\nbb\ncccc\nd\n")
	lines, off = read(5)
	if !slices.Equal(lines, []string{"cccc", "d"}) || off != 12 {
		t.Fatalf("got %v, offset %d; want [cccc d], 12", lines, off)
	}

	lines, off = read(12)
	if len(lines) != 0 || off != 12 {
		t.Fatalf("idle read returned %v, offset %d", lines, off)
	}

	write("x\n")
	lines, off = read(12)
	if !slices.Equal(lines, []string{"x"}) || off != 2 {
		t.Fatalf("after truncation got %v, offset %d; want [x], 2.", lines, off)
	}

	write("a\r\n\n\nb\n")
	lines, off = read(0)
	if !slices.Equal(lines, []string{"a", "b"}) || off != 7 {
		t.Fatalf("got %v, offset %d; want [a b], 7 (CR stripped, blanks skipped but consumed)", lines, off)
	}

	missing, moff, err := readNewLines(filepath.Join(dir, "later.log"), 7)
	if err != nil || len(missing) != 0 || moff != 7 {
		t.Fatalf("missing file: %v, %d, %v; want no lines, offset unchanged, no error", strs(missing), moff, err)
	}
}

func TestReadNewLinesBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.log")
	line := "0123456789abcdef\n"
	n := (maxReadPerPoll/len(line))*2 + 10
	buf := make([]byte, 0, n*len(line))
	for i := 0; i < n; i++ {
		buf = append(buf, line...)
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	var off int64
	var total, calls int
	for off < int64(len(buf)) {
		lines, next, err := readNewLines(path, off)
		if err != nil || next <= off {
			t.Fatalf("no progress at offset %d: next=%d err=%v", off, next, err)
		}
		if next-off > maxReadPerPoll {
			t.Fatalf("one call consumed %d bytes, over maxReadPerPoll=%d", next-off, maxReadPerPoll)
		}
		total += len(lines)
		off = next
		calls++
	}
	if total != n || calls < 2 {
		t.Fatalf("read %d lines in %d calls, want %d lines in at least 2", total, calls, n)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.json")
	mustWriteFileAtomic(path, []byte("one"))
	mustWriteFileAtomic(path, []byte("two"))
	if got, _ := os.ReadFile(path); string(got) != "two" {
		t.Fatalf("contents %q, want %q", got, "two")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("%d files in the directory after two writes; the temp file must be renamed away", len(ents))
	}
}

func TestCheckpoints(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cp.json")

	cps := loadCheckpoints(path)
	if cps == nil || len(cps) != 0 {
		t.Fatalf("missing file: got %v, want an empty non-nil map", cps)
	}
	cps["/var/log/a.log"] = 1234

	mustSaveCheckpoints(path, map[string]int64{"/var/log/a.log": 1234, "/var/log/b.log": 7})
	got := loadCheckpoints(path)
	if got["/var/log/a.log"] != 1234 || got["/var/log/b.log"] != 7 || len(got) != 2 {
		t.Fatalf("round trip gave %v", got)
	}

	mustSaveCheckpoints(path, map[string]int64{"/var/log/a.log": 99})
	if got := loadCheckpoints(path); len(got) != 1 || got["/var/log/a.log"] != 99 {
		t.Fatalf("second save gave %v", got)
	}

	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := loadCheckpoints(path); got == nil || len(got) != 0 {
		t.Fatalf("corrupt file: got %v, want an empty non-nil map", got)
	}
}

func TestLineToRowJSON(t *testing.T) {
	const path, now = "/var/log/app.log", int64(42)
	dec4 := time.Date(2026, 12, 4, 17, 24, 52, 0, time.UTC).UnixNano()
	stream := storage.StreamIDForLabels([]storage.Field{{Name: "file", Value: path}})
	f := func(kv ...string) []storage.Field {
		var out []storage.Field
		for i := 0; i < len(kv); i += 2 {
			out = append(out, storage.Field{Name: kv[i], Value: kv[i+1]})
		}
		return out
	}
	cases := []struct {
		name, line string
		want       []storage.Field // sorted by name
		ts         int64
	}{
		{"plain text", "2026-12-04T17:24:52Z WARN x", f("_msg", "2026-12-04T17:24:52Z WARN x", "file", path), now},
		{"json fields", `{"_msg":"hi","level":"warn","user":37}`, f("_msg", "hi", "file", path, "level", "warn", "user", "37"), now},
		{"msg and time are consumed", `{"msg":"hi","time":"2026-12-04T17:24:52Z"}`, f("_msg", "hi", "file", path), dec4},
		{"unix seconds", `{"message":"hi","ts":1796405092}`, f("_msg", "hi", "file", path), dec4},
		{"no message field: the raw line is the message", `{"level":"info"}`, f("_msg", `{"level":"info"}`, "file", path, "level", "info"), now},
		{"unreadable time stays a field", `{"_msg":"hi","time":"yesterday"}`, f("_msg", "hi", "file", path, "time", "yesterday"), now},
		{"unreadable _time moves to orig_time", `{"_msg":"hi","_time":"yesterday"}`, f("_msg", "hi", "file", path, "orig_time", "yesterday"), now},
		{"leading spaces", `   {"_msg":"hi"}`, f("_msg", "hi", "file", path), now},
		{"not json", `{not json`, f("_msg", `{not json`, "file", path), now},
		{"trailing data", `{"_msg":"x"} extra`, f("_msg", `{"_msg":"x"} extra`, "file", path), now},
		{"array", `[1,2]`, f("_msg", `[1,2]`, "file", path), now},
		{"own file key kept as orig_file", `{"_msg":"x","file":"/other"}`, f("_msg", "x", "file", path, "orig_file", "/other"), now},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			row := lineToRow(path, []byte(c.line), now)
			if !slices.Equal(row.Fields, c.want) {
				t.Errorf("fields %v, want %v", row.Fields, c.want)
			}
			if row.Timestamp != c.ts {
				t.Errorf("timestamp %d, want %d", row.Timestamp, c.ts)
			}
			if row.StreamID != stream {
				t.Errorf("StreamID %d, want %d: JSON and plain lines of one file are one stream", row.StreamID, stream)
			}
		})
	}
}
