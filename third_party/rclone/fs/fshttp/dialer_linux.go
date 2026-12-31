//go:build linux

package fshttp

import (
	"context"
	"fmt"
	"net"
	"strings"
	"syscall"
)

func isLoopbackDialTarget(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func applyBindInterface(d *net.Dialer, iface string) {
	iface = strings.TrimSpace(iface)
	if d == nil || iface == "" {
		return
	}
	prevControl := d.Control
	d.Control = func(network, address string, c syscall.RawConn) error {
		if prevControl != nil {
			if err := prevControl(network, address, c); err != nil {
				return err
			}
		}
		if isLoopbackDialTarget(address) {
			return nil
		}
		var bindErr error
		if err := c.Control(func(fd uintptr) {
			bindErr = syscall.SetsockoptString(int(fd), syscall.SOL_SOCKET, syscall.SO_BINDTODEVICE, iface)
		}); err != nil {
			return err
		}
		if bindErr != nil {
			return fmt.Errorf("bind socket to interface %q: %w", iface, bindErr)
		}
		return nil
	}
	dnsDialer := &net.Dialer{
		Timeout:   d.Timeout,
		KeepAlive: d.KeepAlive,
		Control:   d.Control,
	}
	d.Resolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return dnsDialer.DialContext(ctx, network, address)
		},
	}
}
