package mysql

import (
	"fmt"
	"strconv"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/go-connections/nat"
)

const containerPrefix = "mitosis-"

type engine struct {
	image   string
	network string
}

// NewEngine creates a MySQL engine. The actual Docker client interaction
// is handled by a separate DockerClient interface for testability.
func NewEngine(image, network string) *engine {
	return &engine{image: image, network: network}
}

// ContainerConfig generates the Docker container and host config for a branch.
// Exported for testing — the actual StartBranch uses these configs with the Docker SDK.
func (e *engine) ContainerConfig(branchName string, dataDir string, port int, password string) (*container.Config, *container.HostConfig, string) {
	containerName := containerPrefix + branchName
	serverID := port // use port as unique server-id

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
				{HostIP: "127.0.0.1", HostPort: strconv.Itoa(port)},
			},
		},
		RestartPolicy: container.RestartPolicy{Name: "no"},
	}

	return containerCfg, hostCfg, containerName
}

// ContainerName returns the Docker container name for a branch.
func ContainerName(branchName string) string {
	return containerPrefix + branchName
}

// BaseContainerConfig generates config for the persistent base replica container.
func (e *engine) BaseContainerConfig(dataDir string, port int) (*container.Config, *container.HostConfig, string) {
	containerCfg := &container.Config{
		Image: e.image,
		Env:   []string{"MYSQL_ALLOW_EMPTY_PASSWORD=1"},
		Cmd: []string{
			"--server-id=999",
			"--innodb-file-per-table=1",
			"--read-only=1",
			"--super-read-only=0",
			"--relay-log=mitosis-relay",
			"--log-bin=mitosis-bin",
			"--gtid-mode=ON",
			"--enforce-gtid-consistency=ON",
			"--log-replica-updates=ON",
			"--replicate-wild-ignore-table=mysql.%",
			"--replicate-wild-ignore-table=sys.%",
			"--replicate-wild-ignore-table=performance_schema.%",
			"--replicate-wild-ignore-table=information_schema.%",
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
				{HostIP: "127.0.0.1", HostPort: strconv.Itoa(port)},
			},
		},
		RestartPolicy: container.RestartPolicy{
			Name: "unless-stopped",
		},
	}

	return containerCfg, hostCfg, "mitosis-base"
}
