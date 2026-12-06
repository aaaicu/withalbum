package httpapi

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// Tailscale's own addresses: a connection from them came through the
// tailnet (tailscale serve, private), any other address through Funnel
// (the public internet) — M106, 2026-12-07.
var tailnetNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"} {
		_, n, _ := net.ParseCIDR(c)
		out = append(out, n)
	}
	return out
}()

// outsideSeen remembers when requests last arrived on the public listener
// from the tailnet and from the internet (memory only, since start).
type outsideSeen struct {
	mu       sync.Mutex
	tailnet  time.Time
	internet time.Time
}

func (o *outsideSeen) note(r *http.Request, now time.Time) {
	if RouteFrom(r.Context()) != RouteFunnel {
		return
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	if err != nil || ip == nil || ip.IsLoopback() {
		return // no PROXY header: unknown source
	}
	tail := false
	for _, n := range tailnetNets {
		tail = tail || n.Contains(ip)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if tail {
		o.tailnet = now
	} else {
		o.internet = now
	}
}

func (o *outsideSeen) json() map[string]any {
	o.mu.Lock()
	defer o.mu.Unlock()
	opt := func(t time.Time) any {
		if t.IsZero() {
			return nil
		}
		return t.UTC().Format(time.RFC3339)
	}
	return map[string]any{"last_tailnet_at": opt(o.tailnet), "last_internet_at": opt(o.internet)}
}

// noteOutside wraps the API so requests on the public route are counted.
func (s *Server) noteOutside(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.outside.note(r, time.Now())
		next.ServeHTTP(w, r)
	})
}
