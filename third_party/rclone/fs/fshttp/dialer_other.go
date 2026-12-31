//go:build !linux

package fshttp

import "net"

func applyBindInterface(_ *net.Dialer, _ string) {}
