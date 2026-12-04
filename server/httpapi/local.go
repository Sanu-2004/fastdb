//go:build linux

package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Cleartext listeners accept loopback authority only.
func loopbackHost(authority string) bool {
	host, _, err := net.SplitHostPort(authority)
	if err != nil {
		host = authority
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			host = host[1 : len(host)-1]
		}
	}
	if !strings.EqualFold(host, "localhost") {
		ip, err := netip.ParseAddr(host)
		if err != nil || ip.Zone() != "" || !ip.Unmap().IsLoopback() {
			return false
		}
	}
	return true
}

func sameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return len(origins) == 0 || len(origins) == 1 && origins[0] == scheme+"://"+r.Host
}
