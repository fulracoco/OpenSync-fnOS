package provider

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strings"
)

type networkInterfaceCtxKey struct{}

// WithNetworkInterface returns a derived context carrying a task-level egress
// network interface name (e.g. "eth0", "enp2s0"). An empty string clears it.
func WithNetworkInterface(ctx context.Context, iface string) context.Context {
	return context.WithValue(ctx, networkInterfaceCtxKey{}, strings.TrimSpace(iface))
}

// NetworkInterfaceFromContext returns the egress network interface name stored
// on ctx, or "" when unset.
func NetworkInterfaceFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(networkInterfaceCtxKey{}).(string)
	return strings.TrimSpace(v)
}

// NetworkInterfaceInfo describes a host network interface that can be selected
// as a task's egress NIC.
type NetworkInterfaceInfo struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac,omitempty"`
	Addrs     []string `json:"addrs"`
	Up        bool     `json:"up"`
	Running   bool     `json:"running"`
	IsVirtual bool     `json:"is_virtual"`
}

// ValidateNetworkInterfaceName checks that name is either empty (system default)
// or a syntactically valid Linux interface name (1..15 ASCII printable bytes
// without whitespace or path separators).
func ValidateNetworkInterfaceName(name string) error {
	if strings.ContainsAny(name, "\r\n\t\x00") {
		return fmt.Errorf("网卡名称 %q 包含非法字符", name)
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil
	}
	// Linux IFNAMSIZ is 16 including the trailing NUL byte.
	if len(trimmed) > 15 {
		return fmt.Errorf("网卡名称 %q 长度不能超过 15 个字符", trimmed)
	}
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c <= 0x20 || c >= 0x7f || c == '/' || c == '\\' {
			return fmt.Errorf("网卡名称 %q 包含非法字符", trimmed)
		}
	}
	return nil
}

// ResolveNetworkInterface verifies that a non-empty interface name is valid and,
// on Linux, exists on the host and is currently UP. Empty name is a no-op.
func ResolveNetworkInterface(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil
	}
	if err := ValidateNetworkInterfaceName(trimmed); err != nil {
		return err
	}
	return checkHostNetworkInterface(trimmed)
}

// ListNetworkInterfaces returns non-loopback host network interfaces sorted
// with active physical/bond/VLAN interfaces first.
func ListNetworkInterfaces() ([]NetworkInterfaceInfo, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("enumerate network interfaces: %w", err)
	}
	out := make([]NetworkInterfaceInfo, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		info := NetworkInterfaceInfo{
			Name:      iface.Name,
			MAC:       iface.HardwareAddr.String(),
			Addrs:     []string{},
			Up:        iface.Flags&net.FlagUp != 0,
			Running:   iface.Flags&net.FlagRunning != 0,
			IsVirtual: isVirtualInterfaceName(iface.Name),
		}
		if addrs, aerr := iface.Addrs(); aerr == nil {
			for _, addr := range addrs {
				var ip net.IP
				switch v := addr.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
					continue
				}
				info.Addrs = append(info.Addrs, ip.String())
			}
		}
		out = append(out, info)
	}
	slices.SortFunc(out, func(a, b NetworkInterfaceInfo) int {
		if a.IsVirtual != b.IsVirtual {
			if !a.IsVirtual {
				return -1
			}
			return 1
		}
		if a.Up != b.Up {
			if a.Up {
				return -1
			}
			return 1
		}
		aHasIP := len(a.Addrs) > 0
		bHasIP := len(b.Addrs) > 0
		if aHasIP != bHasIP {
			if aHasIP {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, nil
}

func isVirtualInterfaceName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range []string{
		"docker", "br-", "veth", "virbr", "cni", "flannel",
		"podman", "kube", "tun", "tap", "wg", "tailscale",
		"zt", "dummy", "lo",
	} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func isLoopbackDialAddr(addr string) bool {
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
