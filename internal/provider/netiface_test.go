package provider

import (
	"context"
	"testing"
	"time"
)

func TestValidateNetworkInterfaceName(t *testing.T) {
	valid := []string{"", "eth0", "enp2s0", "bond0", "eth0.100", "br-wan1", "123456789012345"}
	for _, name := range valid {
		if err := ValidateNetworkInterfaceName(name); err != nil {
			t.Errorf("ValidateNetworkInterfaceName(%q) unexpected error: %v", name, err)
		}
	}
	invalid := []string{
		"1234567890123456", // > 15 bytes
		"eth 0",
		"eth0/1",
		"eth0\\1",
		"eth0\x00",
		"eth0\n",
	}
	for _, name := range invalid {
		if err := ValidateNetworkInterfaceName(name); err == nil {
			t.Errorf("ValidateNetworkInterfaceName(%q) expected error, got nil", name)
		}
	}
}

func TestNetworkInterfaceContextPropagation(t *testing.T) {
	ctx := context.Background()
	if got := NetworkInterfaceFromContext(ctx); got != "" {
		t.Fatalf("expected empty interface, got %q", got)
	}
	ctx = WithNetworkInterface(ctx, "  eth1  ")
	if got := NetworkInterfaceFromContext(ctx); got != "eth1" {
		t.Fatalf("expected eth1, got %q", got)
	}
	rcloneCtx := buildRcloneContext(ctx, "direct", false)
	if got := effectiveNetworkInterfaceFromContext(rcloneCtx); got != "eth1" {
		t.Fatalf("expected eth1 from rclone ctx, got %q", got)
	}
	client, err := NewHTTPClientForContext(rcloneCtx, "direct", false, 5*time.Second)
	if err != nil {
		t.Fatalf("NewHTTPClientForContext: %v", err)
	}
	if client == nil || client.Transport == nil {
		t.Fatal("expected non-nil http client and transport")
	}
}

func TestIsLoopbackDialAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8080", "127.0.0.53:53", "[::1]:443", "localhost:7890"} {
		if !isLoopbackDialAddr(addr) {
			t.Errorf("expected loopback for %q", addr)
		}
	}
	for _, addr := range []string{"8.8.8.8:53", "192.168.1.1:443", "api.example.com:443", "[2400:3200::1]:53"} {
		if isLoopbackDialAddr(addr) {
			t.Errorf("expected non-loopback for %q", addr)
		}
	}
}

func TestListNetworkInterfaces(t *testing.T) {
	ifaces, err := ListNetworkInterfaces()
	if err != nil {
		t.Fatalf("ListNetworkInterfaces: %v", err)
	}
	for _, iface := range ifaces {
		if iface.Name == "" {
			t.Fatal("interface name must not be empty")
		}
	}
}
