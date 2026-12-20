package tools

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"syscall"
	"time"
)

var (
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8")
	sharedCGNAT = netip.MustParsePrefix("100.64.0.0/10")
)

// blockedFetchAddr reports whether web_fetch must not connect to ip: a
// prompt-injected fetch must not reach the machine itself, the LAN, or a
// cloud metadata endpoint (169.254.169.254, fd00:ec2::254).
func blockedFetchAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	return !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsMulticast() ||
		thisNetwork.Contains(ip) || sharedCGNAT.Contains(ip)
}

func blockedFetchAddrPort(ap netip.AddrPort) bool { return blockedFetchAddr(ap.Addr()) }

type blockedAddrError struct{ addr string }

func (e *blockedAddrError) Error() string {
	return fmt.Sprintf("refused %s: private or local address", e.addr)
}

type proxyFunc func(*url.URL) (*url.URL, error)

func envProxy(u *url.URL) (*url.URL, error) {
	return http.ProxyFromEnvironment(&http.Request{URL: u})
}

var defaultFetchTransport = sync.OnceValue(func() *http.Transport {
	return newFetchTransport(envProxy, blockedFetchAddrPort)
})

func newFetchClient(timeout time.Duration, proxy proxyFunc, blocked func(netip.AddrPort) bool) *http.Client {
	return &http.Client{Timeout: timeout, Transport: newFetchTransport(proxy, blocked)}
}

// newFetchTransport checks the address each connection dials, after DNS
// resolution and on every redirect, so a hostname that resolves (or
// rebinds) to a blocked address is refused. A configured proxy is exempt:
// it is the owner's choice and often sits on a private address. A proxied
// target is checked by name instead, since the proxy dials it.
func newFetchTransport(proxy proxyFunc, blocked func(netip.AddrPort) bool) *http.Transport {
	var proxies sync.Map // canonical host:port of proxies returned by proxy
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = func(req *http.Request) (*url.URL, error) {
		if proxy == nil {
			return nil, nil
		}
		p, err := proxy(req.URL)
		if err != nil || p == nil {
			return p, err
		}
		if err := checkProxiedTarget(req.Context(), req.URL.Hostname(), blocked); err != nil {
			return nil, err
		}
		proxies.Store(proxyAddr(p), true)
		return p, nil
	}
	guarded := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || blocked(ap) {
				return &blockedAddrError{addr: address}
			}
			return nil
		},
	}
	direct := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if _, ok := proxies.Load(addr); ok {
			return direct.DialContext(ctx, network, addr)
		}
		return guarded.DialContext(ctx, network, addr)
	}
	return t
}

// checkProxiedTarget refuses a proxied host that is, or resolves to, a
// blocked address. A name this machine cannot resolve is left to the
// proxy, which may know split-horizon names.
func checkProxiedTarget(ctx context.Context, host string, blocked func(netip.AddrPort) bool) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		if blocked(netip.AddrPortFrom(ip, 0)) {
			return &blockedAddrError{addr: host}
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil
	}
	for _, ip := range ips {
		if blocked(netip.AddrPortFrom(ip, 0)) {
			return &blockedAddrError{addr: host}
		}
	}
	return nil
}

func proxyAddr(p *url.URL) string {
	port := p.Port()
	if port == "" {
		switch p.Scheme {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(p.Hostname(), port)
}

func isBlockedAddr(err error) (*blockedAddrError, bool) {
	var b *blockedAddrError
	return b, errors.As(err, &b)
}
