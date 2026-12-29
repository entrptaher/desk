package main

import (
	"net"
	"net/http"
	"strings"
)

// Some providers replace Host when proxying to the published loopback port.
// Restore only the explicitly configured public host, never a caller-supplied origin.
func publishedHandler(origin, local string, next http.Handler) http.Handler {
	public := strings.TrimPrefix(origin, "https://")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != public {
			peer, _, err := net.SplitHostPort(r.RemoteAddr)
			hosts, protos := r.Header.Values("X-Forwarded-Host"), r.Header.Values("X-Forwarded-Proto")
			if err != nil || peer != "127.0.0.1" || r.Host != local ||
				len(hosts) != 1 || hosts[0] != public || len(protos) != 1 || protos[0] != "https" {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
			r.Host = public
		}
		next.ServeHTTP(w, r)
	})
}
