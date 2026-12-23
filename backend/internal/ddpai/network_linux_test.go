//go:build linux

package ddpai

import (
	"net/netip"
	"testing"
)

func TestDiscoveryReply(t *testing.T) {
	ap := AP{Local: netip.MustParsePrefix("192.168.8.20/24")}
	expected := netip.MustParseAddr("192.168.8.31")
	for _, tc := range []struct {
		packet, source string
		ok             bool
	}{
		{"hello|vyou:192.168.8.31", "192.168.8.31", true},
		{"hello|vyou:192.168.8.31", "192.168.8.90", false},
		{"hello|vyou:192.168.9.31", "192.168.9.31", false},
		{"prefix hello|vyou:192.168.8.31", "192.168.8.31", false},
		{"hello|vyou:malformed", "192.168.8.31", false},
	} {
		got := discoveryReply(ap, []byte(tc.packet), netip.MustParseAddr(tc.source))
		if got.IsValid() != tc.ok || tc.ok && got != expected {
			t.Errorf("%s %s: %s", tc.packet, tc.source, got)
		}
	}
}
