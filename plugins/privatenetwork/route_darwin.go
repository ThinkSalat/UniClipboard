package privatenetwork

import (
	"net"
	"strings"

	"golang.org/x/sys/unix"
)

func supported(i net.Interface) bool {
	return strings.HasPrefix(i.Name, "utun") && i.Flags&net.FlagPointToPoint != 0
}

func bindInterface(fd uintptr, index int, v6 bool) error {
	if v6 {
		return unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, index)
	}
	return unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, index)
}
