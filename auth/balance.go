package auth

import (
	"net"
	"net/url"
	"sync/atomic"
	"time"
)

type backend struct {
	url        *url.URL
	broken     atomic.Bool
	concurrent atomic.Int32
}

func (r *Route) pick() *backend {
	var b *backend
	if r.LoadBalancingPolicy == "first_available" {
		b = r.firstAvailable()
	} else {
		b = r.leastLoaded()
	}
	b.concurrent.Add(1)
	return b
}

func (r *Route) firstAvailable() *backend {
	for _, b := range r.backends {
		if b.broken.Load() == false {
			return b
		}
	}
	return r.backends[0]
}

func (r *Route) leastLoaded() *backend {
	var l *backend
	start := int(r.next.Load())
	for i := range r.backends {
		idx := (start + i) % len(r.backends)
		b := r.backends[idx]
		if b.broken.Load() {
			continue
		}
		if l == nil || b.concurrent.Load() < l.concurrent.Load() {
			l = b
			r.next.Store(uint32(idx + 1))
		}
	}
	if l == nil {
		return r.backends[0]
	}
	return l
}

func (b *backend) done() { b.concurrent.Add(-1) }

func (b *backend) setBroken(failTimeout time.Duration) {
	if !b.broken.CompareAndSwap(false, true) {
		return
	}
	port := b.url.Port()
	if port == "" {
		port = b.url.Scheme
	}
	addr := net.JoinHostPort(b.url.Hostname(), port)

	go func() {
		for {
			time.Sleep(failTimeout)
			conn, err := net.DialTimeout("tcp", addr, time.Second)
			if err != nil {
				continue
			}
			conn.Close()
			b.broken.Store(false)
			return
		}
	}()
}
