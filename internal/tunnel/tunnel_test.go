package tunnel

import (
	"fmt"
	"net"
	"testing"
)

func TestSSHArgs(t *testing.T) {
	tun := &Tunnel{
		LocalHost:    "127.0.0.1",
		LocalPort:    13306,
		RemoteHost:   "10.0.1.50",
		RemotePort:   4001,
		SSHUser:      "ubuntu",
		SSHHost:      "bastion.example.internal",
		IdentityFile: "/home/dev/.ssh/mitosis.pem",
	}

	args := tun.SSHArgs()
	if len(args) < 2 || args[0] != "-i" || args[1] != "/home/dev/.ssh/mitosis.pem" {
		t.Fatalf("SSHArgs() = %v, want identity file first", args)
	}

	// Should contain -N (no remote command)
	found := false
	for _, a := range args {
		if a == "-N" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("SSHArgs() missing -N flag, got %v", args)
	}

	// Should contain the -L forwarding spec
	expectedForward := "127.0.0.1:13306:10.0.1.50:4001"
	foundL := false
	for i, a := range args {
		if a == "-L" && i+1 < len(args) && args[i+1] == expectedForward {
			foundL = true
			break
		}
	}
	if !foundL {
		t.Errorf("SSHArgs() missing -L %s, got %v", expectedForward, args)
	}

	// Should end with user@host
	last := args[len(args)-1]
	expected := "ubuntu@bastion.example.internal"
	if last != expected {
		t.Errorf("SSHArgs() last arg = %q, want %q", last, expected)
	}
}

func TestSSHArgs_DifferentParams(t *testing.T) {
	tun := &Tunnel{
		LocalHost:  "0.0.0.0",
		LocalPort:  23306,
		RemoteHost: "192.168.1.10",
		RemotePort: 3306,
		SSHUser:    "deploy",
		SSHHost:    "jump.corp.net",
	}

	args := tun.SSHArgs()

	expectedForward := "0.0.0.0:23306:192.168.1.10:3306"
	foundL := false
	for i, a := range args {
		if a == "-L" && i+1 < len(args) && args[i+1] == expectedForward {
			foundL = true
			break
		}
	}
	if !foundL {
		t.Errorf("SSHArgs() missing -L %s, got %v", expectedForward, args)
	}

	last := args[len(args)-1]
	if last != "deploy@jump.corp.net" {
		t.Errorf("SSHArgs() last arg = %q, want %q", last, "deploy@jump.corp.net")
	}
}

func TestSSHArgsFormatsIPv6Forward(t *testing.T) {
	tun := &Tunnel{
		LocalHost:  "::1",
		LocalPort:  13306,
		RemoteHost: "fd00::10",
		RemotePort: 3306,
		SSHUser:    "ubuntu",
		SSHHost:    "bastion.example.internal",
	}

	args := tun.SSHArgs()
	want := "[::1]:13306:[fd00::10]:3306"
	for i, arg := range args {
		if arg == "-L" && i+1 < len(args) {
			if args[i+1] != want {
				t.Fatalf("forward = %q, want %q", args[i+1], want)
			}
			return
		}
	}
	t.Fatal("SSHArgs() missing -L")
}

func TestFindFreePort(t *testing.T) {
	port, err := FindFreePort("127.0.0.1")
	if err != nil {
		t.Fatalf("FindFreePort() error: %v", err)
	}

	if port < 1024 || port > 65535 {
		t.Errorf("FindFreePort() returned port %d, want between 1024 and 65535", port)
	}

	// Verify the port is actually free by trying to listen on it
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Errorf("FindFreePort() returned port %d that is not free: %v", port, err)
	} else {
		ln.Close()
	}
}

func TestFindFreePort_MultipleCalls(t *testing.T) {
	// Multiple calls should return different ports (or at least valid ones)
	ports := make(map[int]bool)
	for i := 0; i < 5; i++ {
		port, err := FindFreePort("127.0.0.1")
		if err != nil {
			t.Fatalf("FindFreePort() call %d error: %v", i, err)
		}
		ports[port] = true
	}

	// All returned ports should be valid
	for port := range ports {
		if port < 1024 || port > 65535 {
			t.Errorf("FindFreePort() returned invalid port %d", port)
		}
	}
}

func TestNewTunnel(t *testing.T) {
	tun, err := NewTunnel("127.0.0.1", "10.0.1.50", 4001, "ubuntu", "bastion.example.internal")
	if err != nil {
		t.Fatalf("NewTunnel() error: %v", err)
	}

	if tun.LocalHost != "127.0.0.1" {
		t.Errorf("LocalHost = %q, want %q", tun.LocalHost, "127.0.0.1")
	}
	if tun.LocalPort < 1024 || tun.LocalPort > 65535 {
		t.Errorf("LocalPort = %d, want between 1024 and 65535", tun.LocalPort)
	}
	if tun.RemoteHost != "10.0.1.50" {
		t.Errorf("RemoteHost = %q, want %q", tun.RemoteHost, "10.0.1.50")
	}
	if tun.RemotePort != 4001 {
		t.Errorf("RemotePort = %d, want 4001", tun.RemotePort)
	}
	if tun.SSHUser != "ubuntu" {
		t.Errorf("SSHUser = %q, want %q", tun.SSHUser, "ubuntu")
	}
	if tun.SSHHost != "bastion.example.internal" {
		t.Errorf("SSHHost = %q, want %q", tun.SSHHost, "bastion.example.internal")
	}
}
