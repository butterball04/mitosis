package tunnel

import (
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"time"
)

// SSMTunnel is an AWS Systems Manager port-forwarding session to a private
// Mitosis host. It requires the AWS CLI and Session Manager plugin locally.
type SSMTunnel struct {
	LocalHost  string
	LocalPort  int
	RemoteHost string
	RemotePort int
	InstanceID string
	Region     string
	Profile    string
	cmd        *exec.Cmd
}

func NewSSMTunnel(localHost, remoteHost string, remotePort int, instanceID, region, profile string) (*SSMTunnel, error) {
	port, err := FindFreePort(localHost)
	if err != nil {
		return nil, fmt.Errorf("find free port: %w", err)
	}
	return &SSMTunnel{
		LocalHost:  localHost,
		LocalPort:  port,
		RemoteHost: remoteHost,
		RemotePort: remotePort,
		InstanceID: instanceID,
		Region:     region,
		Profile:    profile,
	}, nil
}

func (t *SSMTunnel) AWSArgs() []string {
	parameters := fmt.Sprintf(
		"host=%s,portNumber=%d,localPortNumber=%d",
		t.RemoteHost,
		t.RemotePort,
		t.LocalPort,
	)
	args := []string{
		"ssm", "start-session",
		"--target", t.InstanceID,
		"--document-name", "AWS-StartPortForwardingSessionToRemoteHost",
		"--parameters", parameters,
	}
	if t.Region != "" {
		args = append(args, "--region", t.Region)
	}
	if t.Profile != "" {
		args = append(args, "--profile", t.Profile)
	}
	return args
}

func (t *SSMTunnel) Start() error {
	awsBin, err := exec.LookPath("aws")
	if err != nil {
		return fmt.Errorf("aws CLI not found in PATH: %w", err)
	}
	t.cmd = exec.Command(awsBin, t.AWSArgs()...)
	if err := t.cmd.Start(); err != nil {
		return fmt.Errorf("start SSM tunnel: %w", err)
	}

	addr := net.JoinHostPort(t.LocalHost, strconv.Itoa(t.LocalPort))
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		conn, dialErr := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if dialErr == nil {
			conn.Close()
			return nil
		}
		if t.cmd.ProcessState != nil {
			return fmt.Errorf("SSM tunnel exited before opening %s", addr)
		}
		time.Sleep(200 * time.Millisecond)
	}
	_ = t.Stop()
	return fmt.Errorf("SSM tunnel did not open %s within 20s", addr)
}

func (t *SSMTunnel) Stop() error {
	if t.cmd == nil || t.cmd.Process == nil {
		return nil
	}
	if err := t.cmd.Process.Kill(); err != nil {
		return fmt.Errorf("stop SSM tunnel: %w", err)
	}
	_ = t.cmd.Wait()
	return nil
}

func (t *SSMTunnel) LocalEndpoint() (string, int) {
	return t.LocalHost, t.LocalPort
}
