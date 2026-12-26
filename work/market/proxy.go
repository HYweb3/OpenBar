package market

import (
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
)

var appProxy atomic.Pointer[url.URL]

// SetProxy has every connection from now on go through u, http, https or
// socks5, its user in it, instead of the system's proxy; nil goes back to that.
func SetProxy(u *url.URL) { appProxy.Store(u) }

// Proxy is an http.Transport Proxy: the one SetProxy was given, else the
// system's. This machine's own servers, a webhook's say, are reached directly.
func Proxy(req *http.Request) (*url.URL, error) {
	u := appProxy.Load()
	if u == nil {
		return SystemProxy(req)
	}
	host := req.URL.Hostname()
	if ip := net.ParseIP(host); host == "localhost" || ip != nil && ip.IsLoopback() {
		return nil, nil
	}
	return u, nil
}
