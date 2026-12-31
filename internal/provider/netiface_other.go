//go:build !linux

package provider

import (
	"net"
	"time"
)

func checkHostNetworkInterface(_ string) error {
	return nil
}

// newBoundDialer falls back to a standard net.Dialer on non-Linux hosts where
// SO_BINDTODEVICE is unavailable.
func newBoundDialer(_ string, timeout, keepAlive time.Duration) *net.Dialer {
	return &net.Dialer{
		Timeout:   timeout,
		KeepAlive: keepAlive,
	}
}
