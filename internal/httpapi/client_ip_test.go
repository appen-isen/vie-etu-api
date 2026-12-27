package httpapi

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestClientIP(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.89.40.0/24")}
	for _, tc := range []struct {
		name, peer string
		forwarded  []string
		trusted    []netip.Prefix
		want       string
		fails      bool
	}{
		{"pair direct", "203.0.113.7:4000", nil, nil, "203.0.113.7", false},
		{"en-tête forgé sans proxy déclaré", "203.0.113.7:4000", []string{"198.51.100.1"}, nil, "203.0.113.7", false},
		{"en-tête forgé par un client hors proxy", "203.0.113.7:4000", []string{"198.51.100.1"}, proxies, "203.0.113.7", false},
		{"client derrière Caddy", "10.89.40.5:4000", []string{"198.51.100.1"}, proxies, "198.51.100.1", false},
		{"chaîne forgée à gauche ignorée", "10.89.40.5:4000", []string{"192.0.2.66, 198.51.100.1"}, proxies, "198.51.100.1", false},
		{"plusieurs en-têtes", "10.89.40.5:4000", []string{"192.0.2.66", "198.51.100.1"}, proxies, "198.51.100.1", false},
		{"proxy interne traversé", "10.89.40.5:4000", []string{"198.51.100.1, 10.89.40.9"}, proxies, "198.51.100.1", false},
		{"IPv4 mappée", "[::ffff:10.89.40.5]:4000", []string{"198.51.100.1"}, proxies, "198.51.100.1", false},
		{"proxy sans en-tête", "10.89.40.5:4000", nil, proxies, "10.89.40.5", false},
		{"en-tête invalide", "10.89.40.5:4000", []string{"pas-une-ip"}, proxies, "", true},
		{"pair invalide", "inconnu", nil, proxies, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), "POST", "/", nil)
			r.RemoteAddr = tc.peer
			for _, v := range tc.forwarded {
				r.Header.Add("X-Forwarded-For", v)
			}
			got, err := clientIP(r, tc.trusted)
			if (err != nil) != tc.fails || (!tc.fails && got.String() != tc.want) {
				t.Fatalf("clientIP = %v, %v ; attendu %s", got, err, tc.want)
			}
		})
	}
}
