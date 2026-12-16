package executor

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

var errResolverUnavailable = errors.New("trusted resolver unavailable")
var benchmarkRange = netip.MustParsePrefix("198.18.0.0/15")
var dnsLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

func dnsName(raw string) string {
	name := strings.TrimSuffix(strings.ToLower(raw), ".")
	if name == "" || len(name) > 253 || net.ParseIP(name) != nil {
		return ""
	}
	for _, label := range strings.Split(name, ".") {
		if !dnsLabel.MatchString(label) {
			return ""
		}
	}
	return name
}

// TrustedDNS only receives names whose system resolution includes a benchmark address.
type TrustedDNS struct {
	resolver hostResolver
	timeout  time.Duration
	domains  map[string]bool
}

func NewTrustedDNS(server string, timeout time.Duration, domains []string) (*TrustedDNS, error) {
	if server == "" {
		return nil, nil
	}
	address, encrypted := strings.CutPrefix(server, "tls://")
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil || endpoint.Port() == 0 || endpoint.Addr().Zone() != "" || restrictedAddress(endpoint.Addr().Unmap()) {
		return nil, errors.New("trusted_dns_server requires public IP:port or tls://IP:port")
	}
	if timeout <= 0 || timeout > 30*time.Second {
		return nil, errors.New("trusted DNS timeout must be positive and at most 30s")
	}
	allowed := make(map[string]bool)
	for _, domain := range domains {
		name := dnsName(strings.TrimSpace(domain))
		if name == "" {
			return nil, errors.New("trusted_dns_domains requires exact DNS names")
		}
		allowed[name] = true
	}
	resolver := &net.Resolver{PreferGo: true, StrictErrors: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		if encrypted {
			// Resolver uses DNS stream framing for connections without net.PacketConn.
			dialer := tls.Dialer{Config: &tls.Config{ServerName: endpoint.Addr().String(), MinVersion: tls.VersionTLS12}}
			return dialer.DialContext(ctx, "tcp", endpoint.String())
		}
		return (&net.Dialer{}).DialContext(ctx, network, endpoint.String())
	}}
	return &TrustedDNS{resolver, timeout, allowed}, nil
}

func (dns *TrustedDNS) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	name := dnsName(host)
	if name == "" {
		return nil, errors.New("fake_ip_invalid_host: restricted literal or invalid DNS name")
	}
	if len(dns.domains) > 0 && !dns.domains[name] {
		return nil, errors.New("fake_ip_domain_denied: domain outside trusted DNS policy")
	}
	answers, err := dns.query(ctx, name)
	if err != nil && ctx.Err() == nil {
		return nil, fmt.Errorf("%w: %w", errResolverUnavailable, err)
	}
	if err != nil {
		return nil, err
	}
	onlyFake := true
	for _, ip := range answers {
		if !benchmarkRange.Contains(ip.Unmap()) {
			onlyFake = false
		}
	}
	if onlyFake {
		return nil, fmt.Errorf("trusted_dns_blocked: repeated Fake-IP: %w", errResolverUnavailable)
	}
	for _, ip := range answers {
		if ip.Zone() != "" || restrictedAddress(ip.Unmap()) {
			return nil, errors.New("trusted_dns_blocked: unsafe address in trusted answer")
		}
	}
	return answers, nil
}
func (dns *TrustedDNS) query(ctx context.Context, name string) ([]netip.Addr, error) {
	query, cancel := context.WithTimeout(ctx, dns.timeout)
	defer cancel()
	// Absolute names prevent expansion through local DNS search domains.
	answers, err := dns.resolver.LookupNetIP(query, "ip", name+".")
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if query.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("trusted_dns_timeout: %w", context.DeadlineExceeded)
	}
	if err != nil {
		var networkErr net.Error
		if errors.As(err, &networkErr) && networkErr.Timeout() {
			return nil, fmt.Errorf("trusted_dns_timeout: %w", err)
		}
		return nil, fmt.Errorf("trusted_dns_failed: %w", err)
	}
	if len(answers) == 0 {
		return nil, errors.New("trusted_dns_empty: no addresses")
	}
	return answers, nil
}
