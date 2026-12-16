//go:build !windows && !darwin

package privatenetwork

import "net"

func supported(net.Interface) bool           { return false }
func bindInterface(uintptr, int, bool) error { return errRoute }
