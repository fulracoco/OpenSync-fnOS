//go:build linux

package provider

import (
	"context"
	"fmt"
	"net"
	"syscall"
	"time"
)

func checkHostNetworkInterface(name string) error {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return fmt.Errorf("指定出口网卡 %q 不存在：%w", name, err)
	}
	if iface.Flags&net.FlagLoopback != 0 {
		return fmt.Errorf("不能将回环接口 %q 指定为出口网卡", name)
	}
	if iface.Flags&net.FlagUp == 0 {
		return fmt.Errorf("指定出口网卡 %q 未启用（DOWN）", name)
	}
	return nil
}

// newBoundDialer returns a net.Dialer whose outbound non-loopback sockets are
// bound to iface via SO_BINDTODEVICE on Linux.
func newBoundDialer(iface string, timeout, keepAlive time.Duration) *net.Dialer {
	base := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: keepAlive,
	}
	if iface == "" {
		return base
	}
	base.Control = func(network, address string, c syscall.RawConn) error {
		if isLoopbackDialAddr(address) {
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
	// Bind Go's pure-Go DNS resolver to the same interface for non-loopback DNS servers
	// (while leaving local stub resolvers such as 127.0.0.53 unbound).
	dnsDialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: keepAlive,
		Control:   base.Control,
	}
	base.Resolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			return dnsDialer.DialContext(ctx, network, address)
		},
	}
	return base
}
