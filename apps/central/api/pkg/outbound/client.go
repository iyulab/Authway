package outbound

import (
	"net"
	"net/http"
	"syscall"
	"time"
)

// Client returns an HTTP client for calls to addresses someone else gave the
// deployment. It checks every address it connects to, after name resolution,
// against the policy, so neither a host name that resolves to a refused
// address nor a later DNS answer gets through. It ignores proxy settings and
// does not follow redirects: the address given answers for itself.
func (p Policy) Client() *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	dialer.Control = func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return ErrRefused
		}
		ip := net.ParseIP(host)
		if ip == nil || p.RefusesIP(ip) {
			return ErrRefused
		}
		return nil
	}
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          50,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
