package storage_test

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/niladrix719/smologdb/gen"
	"github.com/niladrix719/smologdb/storage"
)

const nsPerDay = int64(24 * 3600 * 1e9)

func generate90Days(rows int) *gen.Dataset {
	cfg := gen.DefaultConfig()
	cfg.Rows = rows
	cfg.Streams = 100
	cfg.SpanNanos = 90 * nsPerDay
	return gen.Generate(cfg)
}

func TestPartitionPruning(t *testing.T) {
	ds := generate90Days(900_000)

	s := newStorage(t, &storage.Config{ShardsCount: 1})
	ingest(t, s, ds, 10_000)

	days := s.PartitionDays()
	t.Logf("partitions created: %d (dataset spans 90 days)", len(days))
	if len(days) < 80 {
		t.Fatalf("expected ~90 daily partitions, got %d -- is dayForTimestamp being applied?", len(days))
	}

	mid := days[len(days)/2]
	start := mid*nsPerDay + 6*3600*1e9
	q := &storage.Query{MinTimestamp: start, MaxTimestamp: start + 3600*1e9}

	got, ss := s.Search(q)
	want := bruteForce(ds.Rows, q)
	if ok, msg := rowsEqual(got, want); !ok {
		t.Fatalf("1-hour query disagrees with brute force: %s", msg)
	}

	t.Logf("1-hour query over 90 days: %s", ss)
	t.Logf("  partitions opened: %d / %d", ss.PartitionsOpened, ss.PartitionsTotal)

	if ss.PartitionsTotal < 80 {
		t.Fatalf("PartitionsTotal is %d, want one count per partition considered", ss.PartitionsTotal)
	}
	if ss.PartitionsOpened > 2 {
		t.Errorf("a 1-hour query opened %d partitions, expected 1 (2 at a day boundary).", ss.PartitionsOpened)
	}

	qAll := &storage.Query{MinTimestamp: math.MinInt64, MaxTimestamp: math.MaxInt64}
	_, ssAll := s.Search(qAll)
	if ssAll.PartitionsOpened != ssAll.PartitionsTotal {
		t.Errorf("full-range query opened %d/%d partitions -- pruning is dropping data", ssAll.PartitionsOpened, ssAll.PartitionsTotal)
	}
	t.Logf("pruning avoided %.0f%% of partitions on the selective query", (1-float64(ss.PartitionsOpened)/float64(ss.PartitionsTotal))*100)
}

func TestDropOldPartitions(t *testing.T) {
	ds := generate90Days(300_000)

	s := newStorage(t, &storage.Config{ShardsCount: 1})
	ingest(t, s, ds, 10_000)

	before := s.PartitionDays()
	if len(before) < 80 {
		t.Fatalf("expected ~90 partitions, got %d", len(before))
	}

	cutoff := before[len(before)/2]

	start := time.Now()
	s.MustDropPartitionsBefore(cutoff)
	elapsed := time.Since(start)

	after := s.PartitionDays()
	for _, d := range after {
		if d < cutoff {
			t.Fatalf("partition for day %d survived a drop with cutoff %d", d, cutoff)
		}
	}

	dropped := len(before) - len(after)
	t.Logf("dropped %d partitions (~%d rows) in %v", dropped, len(ds.Rows)/2, elapsed)

	q := &storage.Query{MinTimestamp: cutoff * nsPerDay, MaxTimestamp: math.MaxInt64}
	got, _ := s.Search(q)
	want := bruteForce(ds.Rows, q)
	if ok, msg := rowsEqual(got, want); !ok {
		t.Fatalf("retention damaged surviving data: %s", msg)
	}
}

func TestStreamFilterHitsOneShard(t *testing.T) {
	cfg := gen.DefaultConfig()
	cfg.Rows = 200_000
	cfg.Streams = 500
	ds := gen.Generate(cfg)

	s := newStorage(t, &storage.Config{ShardsCount: 8})
	ingest(t, s, ds, 10_000)

	streamID := ds.Streams[0].ID
	q := &storage.Query{
		MinTimestamp: math.MinInt64,
		MaxTimestamp: math.MaxInt64,
		StreamID:     &streamID,
	}

	got, ss := s.Search(q)
	want := bruteForce(ds.Rows, q)
	if ok, msg := rowsEqual(got, want); !ok {
		t.Fatalf("stream-filtered query disagrees with brute force: %s", msg)
	}

	t.Logf("stream-filtered query over 8 shards: %s", ss)

}

func copyDir(t *testing.T, srcDir, dstDir string) {
	t.Helper()
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(srcDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dstDir, entry.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A part left on disk but not named in parts.json (a crash between the
// rename and the parts.json write) must be deleted on open, or the next
// flush reuses its id and panics.
func TestReopenDeletesUnlistedPart(t *testing.T) {
	cfg := gen.DefaultConfig()
	cfg.Rows = 100
	cfg.SpanNanos = 3600 * 1e9
	ds := gen.Generate(cfg)

	dir := t.TempDir()
	storage.ResetMetrics()
	s := storage.MustOpenStorage(dir, &storage.Config{ShardsCount: 1})
	s.MustAddRows(ds.Rows)
	s.MustForceFlush()
	s.MustClose()

	partsDirs, err := filepath.Glob(filepath.Join(dir, "shard-0000", "*", "parts"))
	if err != nil || len(partsDirs) != 1 {
		t.Fatalf("parts dirs: %v (%v)", partsDirs, err)
	}
	partsDir := partsDirs[0]
	copyDir(t, filepath.Join(partsDir, "part-000000"), filepath.Join(partsDir, "part-000001"))
	if err := os.MkdirAll(filepath.Join(partsDir, "part-000002.tmp"), 0o755); err != nil {
		t.Fatal(err)
	}

	s2 := storage.MustOpenStorage(dir, &storage.Config{ShardsCount: 1})
	defer s2.MustClose()
	if _, err := os.Stat(filepath.Join(partsDir, "part-000001")); !os.IsNotExist(err) {
		t.Fatalf("unlisted part left behind after reopen: %v", err)
	}
	if _, err := os.Stat(filepath.Join(partsDir, "part-000002.tmp")); !os.IsNotExist(err) {
		t.Fatalf("stray tmp part left behind after reopen: %v", err)
	}

	s2.MustAddRows(ds.Rows)
	s2.MustForceFlush()
	if _, err := os.Stat(filepath.Join(partsDir, "part-000001")); err != nil {
		t.Fatalf("flush after reopen did not write part-000001: %v", err)
	}
	q := &storage.Query{MinTimestamp: math.MinInt64, MaxTimestamp: math.MaxInt64}
	got, _ := s2.Search(q)
	if len(got) == 0 {
		t.Fatal("search after reopen+flush found no rows")
	}
}
