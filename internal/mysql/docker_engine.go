package mysql

import (
	"context"
	"fmt"
	"time"

	"github.com/docker/docker/api/types/container"
	dockerclient "github.com/docker/docker/client"
	"github.com/docker/docker/errdefs"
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
	containerName := ContainerName(branchName)

	// Remove existing container if any
	if err := e.client.ContainerRemove(ctx, containerName, container.RemoveOptions{Force: true}); err != nil && !errdefs.IsNotFound(err) {
		return nil, fmt.Errorf("remove existing container: %w", err)
	}

	// Remove auto.cnf to force new server UUID
	// This is handled by the caller (branch manager) before calling StartBranch

	builder := NewEngine(e.image, e.network)
	var containerCfg *container.Config
	var hostCfg *container.HostConfig
	if branchName == "base" {
		containerCfg, hostCfg, containerName = builder.BaseContainerConfig(dataDir, port)
	} else {
		containerCfg, hostCfg, containerName = builder.ContainerConfig(branchName, dataDir, port, password)
	}
	hostCfg.NetworkMode = container.NetworkMode(e.network)

	resp, err := e.client.ContainerCreate(ctx, containerCfg, hostCfg, nil, nil, containerName)
	if err != nil {
		return nil, fmt.Errorf("container create: %w", err)
	}

	if err := e.client.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		return nil, fmt.Errorf("container start: %w", err)
	}

	// Wait for MySQL to be ready
	if err := e.waitForReady(branchName, password, 30*time.Second); err != nil {
		return nil, fmt.Errorf("mysql not ready: %w", err)
	}

	// Ensure root@% exists with the correct password so branches accept
	// connections from outside the Docker container.
	if err := e.ensureRemoteRoot(branchName, password); err != nil {
		_ = e.client.ContainerRemove(ctx, containerName, container.RemoveOptions{Force: true})
		return nil, fmt.Errorf("provision branch credential: %w", err)
	}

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
	if err := e.client.ContainerStop(ctx, containerName, container.StopOptions{Timeout: &timeout}); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("container stop: %w", err)
	}
	if err := e.client.ContainerRemove(ctx, containerName, container.RemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return fmt.Errorf("container remove: %w", err)
	}
	return nil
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

func (e *dockerEngine) waitForReady(branchName, password string, timeout time.Duration) error {
	ctx := context.Background()
	containerName := containerPrefix + branchName
	deadline := time.Now().Add(timeout)

	for time.Now().Before(deadline) {
		passwords := []string{password}
		if password != "" {
			passwords = append(passwords, "")
		}
		for _, candidate := range passwords {
			execCfg := container.ExecOptions{Cmd: []string{"mysqladmin", "ping", "-h", "127.0.0.1", "--silent"}}
			if candidate != "" {
				execCfg.Env = []string{"MYSQL_PWD=" + candidate}
			}
			if err := e.runContainerExec(ctx, containerName, execCfg, 2*time.Second); err == nil {
				return nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("mysql not ready after %s", timeout)
}

// ensureRemoteRoot creates root@% with the given password so branches accept
// connections from outside the Docker container.
func (e *dockerEngine) ensureRemoteRoot(branchName string, password string) error {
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

	passwords := []string{password}
	if password != "" {
		passwords = append(passwords, "")
	}
	var lastErr error
	for _, currentPassword := range passwords {
		execCfg := container.ExecOptions{Cmd: []string{"mysql", "-u", "root", "-e", sql}}
		if currentPassword != "" {
			execCfg.Env = []string{"MYSQL_PWD=" + currentPassword}
		}
		if err := e.runContainerExec(ctx, containerName, execCfg, 10*time.Second); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	return lastErr
}

func (e *dockerEngine) runContainerExec(ctx context.Context, containerName string, cfg container.ExecOptions, timeout time.Duration) error {
	created, err := e.client.ContainerExecCreate(ctx, containerName, cfg)
	if err != nil {
		return err
	}
	if err := e.client.ContainerExecStart(ctx, created.ID, container.ExecStartOptions{}); err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		inspect, err := e.client.ContainerExecInspect(ctx, created.ID)
		if err != nil {
			return err
		}
		if !inspect.Running {
			if inspect.ExitCode != 0 {
				return fmt.Errorf("container exec exited with status %d", inspect.ExitCode)
			}
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("container exec timed out after %s", timeout)
}
