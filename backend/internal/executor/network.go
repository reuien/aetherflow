package executor

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// NewHTTPClient builds the production client used by workflow-controlled HTTP nodes.
func NewHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	return NewHTTPClientWithDNS(timeout, allowPrivate, nil)
}

func NewHTTPClientWithDNS(timeout time.Duration, allowPrivate bool, dns *TrustedDNS) *http.Client {
	// A proxy would make DialContext validate the proxy instead of the target.
	// Use a dedicated direct transport, including for every redirect hop.
	transport := &http.Transport{
		ForceAttemptHTTP2: true, MaxIdleConns: 100, IdleConnTimeout: 90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second, ExpectContinueTimeout: time.Second,
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = dnsDialer(dialer.DialContext, net.DefaultResolver, allowPrivate, dns)
	return &http.Client{Transport: transport, Timeout: timeout}
}

type hostResolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

func restrictedDialer(dialer *net.Dialer, resolver hostResolver, allowPrivate bool) func(context.Context, string, string) (net.Conn, error) {
	return dnsDialer(dialer.DialContext, resolver, allowPrivate, nil)
}

type dialFunc func(context.Context, string, string) (net.Conn, error)

func dnsDialer(dial dialFunc, resolver hostResolver, allowPrivate bool, dns *TrustedDNS) dialFunc {
	return networkDialer(dial, resolver, allowPrivate, dns, false)
}

func networkDialer(dial dialFunc, resolver hostResolver, allowPrivate bool, dns *TrustedDNS, localTLS bool) dialFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("executor: split HTTP destination: %w", err)
		}
		addresses, err := resolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, fmt.Errorf("executor: resolve HTTP destination %q: %w", host, err)
		}
		name := dnsName(host)
		tun := localTLS && port == "443" && (name == "api.github.com" || name == "github.com" || name == "raw.githubusercontent.com")
		hasFake := false
		for _, ip := range addresses {
			if benchmarkRange.Contains(ip.Unmap()) {
				hasFake = true
			} else if tun && restrictedAddress(ip.Unmap()) {
				return nil, fmt.Errorf("executor: HTTP destination %s is outside the allowed public network range", ip)
			}
		}
		if dns != nil && hasFake {
			answers, lookupErr := dns.lookup(ctx, host)
			if lookupErr == nil {
				addresses = answers
			} else if !tun || ctx.Err() != nil || !errors.Is(lookupErr, errResolverUnavailable) {
				return nil, fmt.Errorf("executor: resolve %q: %w", host, lookupErr)
			}
		}
		var lastError error
		for _, resolved := range addresses {
			resolved = resolved.Unmap()
			if benchmarkRange.Contains(resolved) && !tun {
				lastError = fmt.Errorf("executor: fake_ip_disabled: HTTP destination %s is outside the allowed public network range", resolved)
				continue
			}
			// The local opt-in permits private LAN addresses only. Never grant
			// loopback, metadata, link-local, multicast or benchmark ranges.
			lan := allowPrivate && resolved.IsPrivate() && resolved != ec2Metadata
			if !lan && restrictedAddress(resolved) && !(tun && benchmarkRange.Contains(resolved)) {
				lastError = fmt.Errorf("executor: HTTP destination %s is outside the allowed public network range", resolved)
				continue
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			connection, err := dial(ctx, network, net.JoinHostPort(resolved.String(), port))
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

var ec2Metadata = netip.MustParseAddr("fd00:ec2::254")

var additionalRestrictedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT
	benchmarkRange,                         // network benchmark range
	netip.MustParsePrefix("fec0::/10"),     // deprecated IPv6 site-local range
}

// Separate connection pools prevent plaintext requests from using the TLS exception.
type localTransport struct{ plain, secure *http.Transport }

func (t localTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme == "https" {
		return t.secure.RoundTrip(r)
	}
	return t.plain.RoundTrip(r)
}
func (t localTransport) CloseIdleConnections() {
	t.plain.CloseIdleConnections()
	t.secure.CloseIdleConnections()
}
func NewLocalGitHubClient(timeout time.Duration, dns *TrustedDNS) *http.Client {
	client := NewHTTPClientWithDNS(timeout, false, dns)
	plain := client.Transport.(*http.Transport)
	secure := plain.Clone()
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	secure.DialContext = networkDialer(dialer.DialContext, net.DefaultResolver, false, dns, true)
	client.Transport = localTransport{plain, secure}
	return client
}
