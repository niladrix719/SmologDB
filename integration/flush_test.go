package integration

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/niladrix719/smologdb/internalapi"
	"github.com/niladrix719/smologdb/netinsert"
	"github.com/niladrix719/smologdb/storage"
)

// TestForceFlushWaitsForInFlightBatch holds an insert on the wire and checks that a
// force flush does not return until the node has the rows.
func TestForceFlushWaitsForInFlightBatch(t *testing.T) {
	cases := []struct {
		name          string
		flushInterval time.Duration
		send          func(*netinsert.Storage) // starts the send that is then held
	}{
		{"sent by the ticker", 10 * time.Millisecond, func(*netinsert.Storage) {}},
		{"sent by another force flush", time.Hour, func(s *netinsert.Storage) { go s.MustForceFlush() }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := newStorage(t, nil)
			h := internalapi.NewStorageNodeHandler(st)
			arrived := make(chan struct{}, 1)
			release := make(chan struct{})
			flushed := make(chan struct{}, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == internalapi.InsertPath {
					arrived <- struct{}{}
					<-release
				}
				if r.URL.Path == internalapi.ForceFlushPath {
					select {
					case flushed <- struct{}{}:
					default: // MustClose flushes again
					}
				}
				h.ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)

			ins := netinsert.NewStorage(&netinsert.Config{Addrs: []string{srv.Listener.Addr().String()}, FlushInterval: tc.flushInterval})
			t.Cleanup(ins.MustClose)
			unblock := sync.OnceFunc(func() { close(release) })
			t.Cleanup(unblock) // runs first, so a failed test does not hang in MustClose

			ins.MustAddRows([]storage.Row{testRow(1, 1e9, "_msg", "in flight")})
			tc.send(ins)
			select {
			case <-arrived:
			case <-time.After(5 * time.Second):
				t.Fatal("test setup: the batch never reached the node")
			}

			done := make(chan struct{})
			go func() {
				ins.MustForceFlush()
				close(done)
			}()
			select {
			case <-done:
				t.Fatal("MustForceFlush returned while the batch was still on its way to the node")
			case <-flushed:
				t.Fatal("force_flush reached the node before the batch")
			case <-time.After(200 * time.Millisecond):
			}

			unblock()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("MustForceFlush did not return after the node took the batch")
			}
			if len(flushed) == 0 {
				t.Fatal("MustForceFlush returned without sending force_flush")
			}
			if got := searchCount(st); got != 1 {
				t.Fatalf("node has %d rows after MustForceFlush, want 1", got)
			}
		})
	}
}

func searchCount(s *storage.Storage) int {
	rows, _ := s.Search(&storage.Query{MaxTimestamp: 1<<63 - 1})
	return len(rows)
}
