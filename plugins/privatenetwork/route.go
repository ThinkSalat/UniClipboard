package privatenetwork

import (
	"context"
	"net"
	"net/netip"
	"syscall"
)

var (
	tail4 = netip.MustParsePrefix("100.64.0.0/10")
	tail6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

func private(ip netip.Addr) bool {
	return ip.Zone() == "" && (tail4.Contains(ip) || tail6.Contains(ip))
}

func endpoint(raw string) (netip.AddrPort, error) {
	a, err := netip.ParseAddrPort(raw)
	if err != nil || !private(a.Addr()) || a.Port() < 1024 || raw != a.String() {
		return netip.AddrPort{}, errRoute
	}
	return a, nil
}

// A prefix alone cannot identify the installed VPN. Require the selected
// address on a single live tunnel, and constrain the socket before bind.
func tunnel(ip netip.Addr) int {
	interfaces, err := net.Interfaces()
	if err != nil {
		return 0
	}
	index := 0
	for _, i := range interfaces {
		if i.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			return 0
		}
		for _, addr := range addrs {
			n, ok := addr.(*net.IPNet)
			if !ok || !n.IP.Equal(net.IP(ip.AsSlice())) {
				continue
			}
			if index != 0 || !supported(i) {
				return 0
			}
			index = i.Index
		}
	}
	return index
}

type route struct {
	local netip.AddrPort
	index int
}

func (r route) control(_, _ string, c syscall.RawConn) error {
	var bindErr error
	if err := c.Control(func(fd uintptr) { bindErr = bindInterface(fd, r.index, r.local.Addr().Is6()) }); err != nil || bindErr != nil {
		return errRoute
	}
	return nil
}

func (r route) network() string {
	if r.local.Addr().Is6() {
		return "tcp6"
	}
	return "tcp4"
}

func (r route) listen(ctx context.Context) (net.Listener, error) {
	lc := net.ListenConfig{Control: r.control, KeepAlive: -1}
	return lc.Listen(ctx, r.network(), r.local.String())
}

func (r route) dial(ctx context.Context, remote netip.AddrPort) (net.Conn, error) {
	if remote.Addr().BitLen() != r.local.Addr().BitLen() || tunnel(r.local.Addr()) != r.index {
		return nil, errRoute
	}
	d := net.Dialer{Control: r.control, LocalAddr: net.TCPAddrFromAddrPort(netip.AddrPortFrom(r.local.Addr(), 0)), KeepAlive: -1}
	return d.DialContext(ctx, r.network(), remote.String())
}

func (r route) check(c net.Conn, target netip.AddrPort) bool {
	local := c.LocalAddr().(*net.TCPAddr).AddrPort()
	remote := c.RemoteAddr().(*net.TCPAddr).AddrPort()
	if local.Addr() != r.local.Addr() || !private(remote.Addr()) || tunnel(local.Addr()) != r.index {
		return false
	}
	if target.IsValid() {
		return remote == target
	}
	return local == r.local
}
