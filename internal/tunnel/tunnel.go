package tunnel

import (
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"time"
)

// Tunnel represents an SSH local port forwarding tunnel.
type Tunnel struct {
	LocalHost    string
	LocalPort    int
	RemoteHost   string
	RemotePort   int
	SSHUser      string
	SSHHost      string
	IdentityFile string
	cmd          *exec.Cmd
}

// NewTunnel creates a Tunnel with a free local port automatically selected.
func NewTunnel(localHost, remoteHost string, remotePort int, sshUser, sshHost string) (*Tunnel, error) {
	port, err := FindFreePort(localHost)
	if err != nil {
		return nil, fmt.Errorf("find free port: %w", err)
	}
	return &Tunnel{
		LocalHost:  localHost,
		LocalPort:  port,
		RemoteHost: remoteHost,
		RemotePort: remotePort,
		SSHUser:    sshUser,
		SSHHost:    sshHost,
	}, nil
}

// SSHArgs returns the ssh command arguments for the tunnel.
func (t *Tunnel) SSHArgs() []string {
	forward := net.JoinHostPort(t.LocalHost, strconv.Itoa(t.LocalPort)) + ":" +
		net.JoinHostPort(t.RemoteHost, strconv.Itoa(t.RemotePort))
	args := make([]string, 0, 7)
	if t.IdentityFile != "" {
		args = append(args, "-i", t.IdentityFile)
	}
	return append(args,
		"-N",
		"-L", forward,
		fmt.Sprintf("%s@%s", t.SSHUser, t.SSHHost),
	)
}

// Start starts the SSH tunnel in the background and waits for the local
// port to become reachable.
func (t *Tunnel) Start() error {
	sshBin, err := exec.LookPath("ssh")
	if err != nil {
		return fmt.Errorf("ssh binary not found in PATH: %w", err)
	}

	t.cmd = exec.Command(sshBin, t.SSHArgs()...)
	if err := t.cmd.Start(); err != nil {
		return fmt.Errorf("start ssh tunnel: %w", err)
	}

	// Wait for the local port to become reachable (up to 10 seconds).
	addr := net.JoinHostPort(t.LocalHost, strconv.Itoa(t.LocalPort))
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if err == nil {
			conn.Close()
			return nil
		}

		// Check if the SSH process died.
		if t.cmd.ProcessState != nil {
			return fmt.Errorf("ssh tunnel exited prematurely")
		}
		time.Sleep(200 * time.Millisecond)
	}

	// Timed out; kill the process.
	t.Stop()
	return fmt.Errorf("tunnel to %s did not become reachable within 10s", addr)
}

// Stop stops the SSH tunnel.
func (t *Tunnel) Stop() error {
	if t.cmd == nil || t.cmd.Process == nil {
		return nil
	}
	if err := t.cmd.Process.Kill(); err != nil {
		return fmt.Errorf("kill ssh tunnel: %w", err)
	}
	// Wait to avoid zombie processes; ignore the error since Kill causes
	// a non-zero exit.
	t.cmd.Wait()
	return nil
}

func (t *Tunnel) LocalEndpoint() (string, int) {
	return t.LocalHost, t.LocalPort
}

// FindFreePort finds an available TCP port on the given host by binding
// to port 0 and reading the assigned port.
func FindFreePort(host string) (int, error) {
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return 0, fmt.Errorf("listen for free port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	return port, nil
}
