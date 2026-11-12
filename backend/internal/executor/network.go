package executor

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// NewHTTPClient builds the production client used by workflow-controlled HTTP nodes.
func NewHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = restrictedDialer(dialer, net.DefaultResolver, allowPrivate)
	return &http.Client{Transport: transport, Timeout: timeout}
}

type hostResolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

func restrictedDialer(dialer *net.Dialer, resolver hostResolver, allowPrivate bool) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("executor: split HTTP destination: %w", err)
		}
		addresses, err := resolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, fmt.Errorf("executor: resolve HTTP destination %q: %w", host, err)
		}
		var lastError error
		for _, resolved := range addresses {
			resolved = resolved.Unmap()
			if !allowPrivate && restrictedAddress(resolved) {
				lastError = fmt.Errorf("executor: HTTP destination %s is outside the allowed public network range", resolved)
				continue
			}
			connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(resolved.String(), port))
			if err == nil {
				return connection, nil
			}
			lastError = err
		}
		if lastError == nil {
			lastError = fmt.Errorf("executor: HTTP destination %q resolved to no addresses", host)
		}
		return nil, lastError
	}
}

func restrictedAddress(address netip.Addr) bool {
	if !address.IsValid() || !address.IsGlobalUnicast() || address.IsUnspecified() || address.IsLoopback() || address.IsPrivate() ||
		address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() || address.IsMulticast() {
		return true
	}
	for _, prefix := range additionalRestrictedPrefixes {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

var additionalRestrictedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	netip.MustParsePrefix("198.18.0.0/15"), // network benchmark range
	netip.MustParsePrefix("fec0::/10"),     // deprecated IPv6 site-local range
}
