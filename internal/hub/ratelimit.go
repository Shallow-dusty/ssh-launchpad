package hub

import (
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

type bucket struct {
	tokens float64
	last   time.Time
}

type limiter struct {
	mu     sync.Mutex
	byIP   map[netip.Addr]bucket
	burst  float64
	perSec float64
}

const maxClientBuckets = 8192
const bucketIdle = 10 * time.Minute

func (l *limiter) allow(ip netip.Addr, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	item, exists := l.byIP[ip]
	if !exists {
		if len(l.byIP) >= maxClientBuckets {
			return false
		}
		item = bucket{tokens: l.burst, last: now}
	}
	if now.After(item.last) {
		item.tokens = min(l.burst, item.tokens+now.Sub(item.last).Seconds()*l.perSec)
		item.last = now
	}
	allowed := item.tokens >= 1
	if allowed {
		item.tokens--
	}
	l.byIP[ip] = item
	return allowed
}

func (l *limiter) expire(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for ip, item := range l.byIP {
		if now.Sub(item.last) >= bucketIdle {
			delete(l.byIP, ip)
		}
	}
}

// Only the configured loopback reverse proxy may supply a client IP. Its
// header is a single IP and must be overwritten, not appended or passed
// through, by that proxy. Tailscale's private listener never uses this header.
func publicSource(r *http.Request, trustProxy bool) netip.Addr {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	direct, _ := netip.ParseAddr(host)
	if trustProxy && direct.IsLoopback() {
		if values := r.Header.Values("X-SSHL-Client-IP"); len(values) == 1 {
			if forwarded, err := netip.ParseAddr(values[0]); err == nil && forwarded.Zone() == "" {
				return forwarded.Unmap()
			}
		}
	}
	return direct.Unmap().WithZone("")
}
