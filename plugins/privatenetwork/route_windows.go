package privatenetwork

import (
	"math/bits"
	"net"
	"strings"

	"golang.org/x/sys/windows"
)

func supported(i net.Interface) bool { return strings.EqualFold(i.Name, "Tailscale") }

func bindInterface(fd uintptr, index int, v6 bool) error {
	// Winsock's IP_UNICAST_IF takes a network-order DWORD. The IPv6
	// equivalent takes a host-order interface index.
	const unicastIF = 31
	level := windows.IPPROTO_IPV6
	if !v6 {
		level = windows.IPPROTO_IP
		index = int(bits.ReverseBytes32(uint32(index)))
	}
	return windows.SetsockoptInt(windows.Handle(fd), level, unicastIF, index)
}
