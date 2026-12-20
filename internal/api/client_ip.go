package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// DefaultTrustedProxyCIDRs are the default loopback and private network CIDRs trusted when
// TrustProxy is enabled without an explicit TrustedProxies allowlist.
var DefaultTrustedProxyCIDRs = []string{
	"127.0.0.1/32",
	"::1/128",
	"10.0.0.0/8",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"fc00::/7",
}

type clientIPContextKey struct{}

type clientIPInfo struct {
	ip           string
	trustedProxy bool
}

// ClientIPResolver resolves the verified real client IP address from an HTTP request
// while resisting proxy-header spoofing from untrusted TCP peers.
type ClientIPResolver struct {
	trustProxy     bool
	trustedProxies []netip.Prefix
}

// NewClientIPResolver builds a ClientIPResolver from proxy trust settings.
// When trustProxy is false, trustedProxies must be empty.
// When trustProxy is true and trustedProxies is empty, DefaultTrustedProxyCIDRs is used.
func NewClientIPResolver(trustProxy bool, trustedProxies []string) (*ClientIPResolver, error) {
	if !trustProxy {
		if len(trustedProxies) > 0 {
			return nil, errors.New("trusted-proxies requires trust-proxy=true")
		}
		return &ClientIPResolver{trustProxy: false}, nil
	}

	rawEntries := trustedProxies
	if len(rawEntries) == 0 {
		rawEntries = DefaultTrustedProxyCIDRs
	}

	prefixes := make([]netip.Prefix, 0, len(rawEntries))
	for _, entry := range rawEntries {
		prefix, err := ParseTrustedProxyPrefix(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy %q: %w", entry, err)
		}
		prefixes = append(prefixes, prefix)
	}

	return &ClientIPResolver{
		trustProxy:     true,
		trustedProxies: prefixes,
	}, nil
}

// ParseTrustedProxyPrefix parses a single IP address or CIDR into a canonical unmapped netip.Prefix.
func ParseTrustedProxyPrefix(raw string) (netip.Prefix, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.Prefix{}, errors.New("entry must not be empty")
	}
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, err
		}
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96).Masked(), nil
		}
		return p.Masked(), nil
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	if addr.Zone() != "" {
		return netip.Prefix{}, errors.New("zone identifiers are not allowed")
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

// Resolve extracts and normalizes the real client IP for r and reports whether
// the direct TCP peer belongs to the configured trusted proxies.
func (res *ClientIPResolver) Resolve(r *http.Request) (ip string, fromTrustedProxy bool) {
	if r == nil {
		return "", false
	}

	peerAddr, ok := parseRemoteAddr(r.RemoteAddr)
	if !ok {
		return strings.TrimSpace(r.RemoteAddr), false
	}
	peerIP := peerAddr.String()

	if res == nil || !res.trustProxy || !res.isTrusted(peerAddr) {
		return peerIP, false
	}

	xffValues := r.Header.Values("X-Forwarded-For")
	if hasNonEmptyHeaderValue(xffValues) {
		if xffAddr, found := res.extractFromXFF(xffValues); found {
			return xffAddr.String(), true
		}
		return peerIP, true
	}

	if cfAddr, ok := parseLastHeaderIP(r.Header.Values("CF-Connecting-IP")); ok {
		return cfAddr.String(), true
	}

	if realAddr, ok := parseLastHeaderIP(r.Header.Values("X-Real-IP")); ok {
		return realAddr.String(), true
	}

	return peerIP, true
}

func hasNonEmptyHeaderValue(values []string) bool {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func (res *ClientIPResolver) isTrusted(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range res.trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// extractFromXFF walks X-Forwarded-For tokens right-to-left, skipping hops that belong
// to trustedProxies and returning the first valid IP outside trustedProxies.
// If every valid hop is trusted, it returns the leftmost IP of the contiguous trusted chain.
// Walking stops immediately on any malformed token so attacker-injected values to the left
// of corrupted entries can never be accepted.
func (res *ClientIPResolver) extractFromXFF(headerValues []string) (netip.Addr, bool) {
	if len(headerValues) == 0 {
		return netip.Addr{}, false
	}

	var tokens []string
	for _, hv := range headerValues {
		for _, part := range strings.Split(hv, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				tokens = append(tokens, trimmed)
			}
		}
	}
	if len(tokens) == 0 {
		return netip.Addr{}, false
	}

	var (
		lastTrusted    netip.Addr
		hasLastTrusted bool
	)
	for i := len(tokens) - 1; i >= 0; i-- {
		addr, ok := parseHeaderIP(tokens[i])
		if !ok {
			if hasLastTrusted {
				return lastTrusted, true
			}
			return netip.Addr{}, false
		}
		if !res.isTrusted(addr) {
			return addr, true
		}
		lastTrusted = addr
		hasLastTrusted = true
	}

	if hasLastTrusted {
		return lastTrusted, true
	}
	return netip.Addr{}, false
}

// ClientIPMiddleware resolves and normalizes the real client IP once per request,
// stores it in the request context, and updates r.RemoteAddr on the request copy
// so downstream middlewares and handlers observe a single consistent IP.
func ClientIPMiddleware(resolver *ClientIPResolver) func(http.Handler) http.Handler {
	if resolver == nil {
		resolver = &ClientIPResolver{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip, trusted := resolver.Resolve(r)
			ctx := context.WithValue(r.Context(), clientIPContextKey{}, clientIPInfo{
				ip:           ip,
				trustedProxy: trusted,
			})
			r2 := r.WithContext(ctx)
			if ip != "" {
				r2.RemoteAddr = ip
			}
			next.ServeHTTP(w, r2)
		})
	}
}

// ClientIP returns the resolved, normalized client IP for r.
// When ClientIPMiddleware is active, it returns the verified IP stored in context.
// Otherwise it safely parses and unmaps r.RemoteAddr without trusting proxy headers.
func ClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	if info, ok := r.Context().Value(clientIPContextKey{}).(clientIPInfo); ok {
		return info.ip
	}
	if addr, ok := parseRemoteAddr(r.RemoteAddr); ok {
		return addr.String()
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func clientIP(r *http.Request) string {
	return ClientIP(r)
}

func isFromTrustedProxy(r *http.Request) bool {
	if r == nil {
		return false
	}
	if info, ok := r.Context().Value(clientIPContextKey{}).(clientIPInfo); ok {
		return info.trustedProxy
	}
	return false
}

func isForwardedHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}
	vals := r.Header.Values("X-Forwarded-Proto")
	if len(vals) == 0 {
		return false
	}
	lastProto := ""
	for _, hv := range vals {
		for _, part := range strings.Split(hv, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				lastProto = trimmed
			}
		}
	}
	return strings.EqualFold(lastProto, "https")
}

// rateLimitIPKey converts an IP into a rate-limiting bucket key:
//   - IPv4 (including unmapped IPv4-in-IPv6): exact IPv4 address (/32)
//   - IPv6: canonical /64 prefix to prevent evasion via address rotation within a /64 allocation
func rateLimitIPKey(ip string) string {
	addr, ok := parseRemoteAddr(ip)
	if !ok {
		return strings.TrimSpace(ip)
	}
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr, 64).Masked().String()
}

func parseRemoteAddr(raw string) (netip.Addr, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.Addr{}, false
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	if len(s) >= 2 && s[0] == '[' && s[len(s)-1] == ']' {
		s = s[1 : len(s)-1]
	}
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.WithZone("").Unmap(), true
}

func parseHeaderIP(raw string) (netip.Addr, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(s)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

func parseLastHeaderIP(values []string) (netip.Addr, bool) {
	for i := len(values) - 1; i >= 0; i-- {
		if trimmed := strings.TrimSpace(values[i]); trimmed != "" {
			return parseHeaderIP(trimmed)
		}
	}
	return netip.Addr{}, false
}
