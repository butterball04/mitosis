package mysql

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/docker/docker/api/types/container"
	dockerclient "github.com/docker/docker/client"
	"github.com/docker/go-connections/nat"
)

type dockerEngine struct {
	image   string
	network string
	client  *dockerclient.Client
}

func NewDockerEngine(image, network string) (Engine, error) {
	cli, err := dockerclient.NewClientWithOpts(dockerclient.FromEnv, dockerclient.WithAPIVersionNegotiation())
	if err != nil {
		return nil, fmt.Errorf("docker client: %w", err)
	}
	return &dockerEngine{image: image, network: network, client: cli}, nil
}

func (e *dockerEngine) StartBranch(branchName string, dataDir string, port int, password string) (*BranchInstance, error) {
	ctx := context.Background()
	containerName := containerPrefix + branchName
	serverID := port

	// Remove existing container if any
	e.client.ContainerRemove(ctx, containerName, container.RemoveOptions{Force: true})

	// Remove auto.cnf to force new server UUID
	// This is handled by the caller (branch manager) before calling StartBranch

	var envVars []string
	if password != "" {
		envVars = []string{fmt.Sprintf("MYSQL_ROOT_PASSWORD=%s", password)}
	} else {
		envVars = []string{"MYSQL_ALLOW_EMPTY_PASSWORD=1"}
	}

	containerCfg := &container.Config{
		Image: e.image,
		Env:   envVars,
		Cmd: []string{
			"--innodb-file-per-table=1",
			fmt.Sprintf("--server-id=%d", serverID),
			"--skip-log-bin",
			"--skip-replica-start",
		},
		ExposedPorts: nat.PortSet{
			"3306/tcp": struct{}{},
		},
	}

	hostCfg := &container.HostConfig{
		Binds: []string{
			fmt.Sprintf("%s:/var/lib/mysql", dataDir),
		},
		PortBindings: nat.PortMap{
			"3306/tcp": []nat.PortBinding{
				{HostIP: "0.0.0.0", HostPort: strconv.Itoa(port)},
			},
		},
		NetworkMode: container.NetworkMode(e.network),
		RestartPolicy: container.RestartPolicy{Name: "no"},
	}

	resp, err := e.client.ContainerCreate(ctx, containerCfg, hostCfg, nil, nil, containerName)
	if err != nil {
		return nil, fmt.Errorf("container create: %w", err)
	}

	if err := e.client.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		return nil, fmt.Errorf("container start: %w", err)
	}

	// Wait for MySQL to be ready
	if err := e.waitForReady(branchName, 30*time.Second); err != nil {
		return nil, fmt.Errorf("mysql not ready: %w", err)
	}

	// Ensure root@% exists with the correct password so branches accept
	// connections from outside the Docker container.
	e.ensureRemoteRoot(branchName, password)

	return &BranchInstance{
		Name:        branchName,
		ContainerID: resp.ID,
		Port:        port,
		DataDir:     dataDir,
		Status:      "running",
		CreatedAt:   time.Now(),
	}, nil
}

func (e *dockerEngine) StopBranch(branchName string) error {
	ctx := context.Background()
	containerName := containerPrefix + branchName
	timeout := 10
	e.client.ContainerStop(ctx, containerName, container.StopOptions{Timeout: &timeout})
	return e.client.ContainerRemove(ctx, containerName, container.RemoveOptions{})
}

func (e *dockerEngine) IsReady(branchName string) bool {
	ctx := context.Background()
	containerName := containerPrefix + branchName
	info, err := e.client.ContainerInspect(ctx, containerName)
	if err != nil {
		return false
	}
	return info.State.Running
}

func (e *dockerEngine) GetActiveConnections(branchName string, port int) (int, error) {
	// For now, return 0. Full implementation would exec into container
	// and run: SELECT COUNT(*) FROM information_schema.processlist WHERE command != 'Sleep'
	return 0, nil
}

func (e *dockerEngine) ListContainers(prefix string) ([]ContainerInfo, error) {
	ctx := context.Background()
	containers, err := e.client.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return nil, err
	}

	var result []ContainerInfo
	for _, c := range containers {
		for _, name := range c.Names {
			// Docker names are prefixed with /
			cleanName := name
			if len(name) > 0 && name[0] == '/' {
				cleanName = name[1:]
			}
			if len(cleanName) > len(prefix) && cleanName[:len(prefix)] == prefix {
				result = append(result, ContainerInfo{
					Name:        cleanName,
					ContainerID: c.ID,
					Running:     c.State == "running",
				})
			}
		}
	}
	return result, nil
}

func (e *dockerEngine) waitForReady(branchName string, timeout time.Duration) error {
	ctx := context.Background()
	containerName := containerPrefix + branchName
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		execCfg := container.ExecOptions{
			Cmd:          []string{"mysqladmin", "ping", "-h", "127.0.0.1", "--silent"},
			AttachStdout: true,
			AttachStderr: true,
		}
		exec, err := e.client.ContainerExecCreate(ctx, containerName, execCfg)
		if err == nil {
			inspectResp, err := e.client.ContainerExecInspect(ctx, exec.ID)
			// If we can create the exec, try to start and inspect it
			if err == nil {
				_ = inspectResp
				// Try to actually run it
				if attachErr := e.client.ContainerExecStart(ctx, exec.ID, container.ExecStartOptions{}); attachErr == nil {
					// Check if it succeeded
					for i := 0; i < 5; i++ {
						time.Sleep(200 * time.Millisecond)
						inspect, err := e.client.ContainerExecInspect(ctx, exec.ID)
						if err == nil && !inspect.Running && inspect.ExitCode == 0 {
							return nil
						}
					}
				}
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("mysql not ready after %s", timeout)
}

// ensureRemoteRoot creates root@% with the given password so branches accept
// connections from outside the Docker container.
func (e *dockerEngine) ensureRemoteRoot(branchName string, password string) {
	ctx := context.Background()
	containerName := containerPrefix + branchName

	// Use the generated password for root@% and root@localhost.
	// We connect locally (inside container) as root with no password first,
	// since the data dir was cloned from a snapshot where root@localhost has empty password.
	sql := fmt.Sprintf(
		`CREATE USER IF NOT EXISTS 'root'@'%%' IDENTIFIED WITH caching_sha2_password BY '%s';`+
			`ALTER USER 'root'@'%%' IDENTIFIED WITH caching_sha2_password BY '%s';`+
			`ALTER USER 'root'@'localhost' IDENTIFIED WITH caching_sha2_password BY '%s';`+
			`GRANT ALL PRIVILEGES ON *.* TO 'root'@'%%' WITH GRANT OPTION;`+
			`FLUSH PRIVILEGES;`,
		password, password, password,
	)

	execCfg := container.ExecOptions{
		Cmd:          []string{"mysql", "-u", "root", "-e", sql},
		AttachStdout: true,
		AttachStderr: true,
	}
	exec, err := e.client.ContainerExecCreate(ctx, containerName, execCfg)
	if err != nil {
		return
	}
	e.client.ContainerExecStart(ctx, exec.ID, container.ExecStartOptions{})
	// Wait briefly for completion
	for i := 0; i < 10; i++ {
		time.Sleep(200 * time.Millisecond)
		inspect, err := e.client.ContainerExecInspect(ctx, exec.ID)
		if err == nil && !inspect.Running {
			return
		}
	}
}
