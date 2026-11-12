package executor

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
)

func TestRestrictedDialerRejectsPrivateDestinationBeforeDial(t *testing.T) {
	t.Parallel()
	resolver := staticResolver{addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	dial := restrictedDialer(&net.Dialer{}, resolver, false)
	_, err := dial(context.Background(), "tcp", "internal.test:80")
	if err == nil || !strings.Contains(err.Error(), "outside the allowed public network range") {
		t.Fatalf("dial error = %v", err)
	}
}

func TestRestrictedAddressRanges(t *testing.T) {
	t.Parallel()
	tests := map[string]bool{
		"127.0.0.1": true, "10.0.0.1": true, "100.64.0.1": true, "169.254.169.254": true,
		"::1": true, "fc00::1": true, "8.8.8.8": false, "2606:4700:4700::1111": false,
	}
	for raw, expected := range tests {
		if actual := restrictedAddress(netip.MustParseAddr(raw)); actual != expected {
			t.Errorf("restrictedAddress(%s) = %v, want %v", raw, actual, expected)
		}
	}
}

type staticResolver struct {
	addresses []netip.Addr
}

func (resolver staticResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return resolver.addresses, nil
}
