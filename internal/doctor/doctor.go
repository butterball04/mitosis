package doctor

import (
	"fmt"

	"github.com/butterball04/mitosis/internal/config"
)

const (
	StatusPass = "pass"
	StatusFail = "fail"
)

// Check represents the result of a single diagnostic check.
type Check struct {
	Name    string
	Status  string // "pass" or "fail"
	Message string
}

// Result holds all diagnostic check results.
type Result struct {
	Checks []Check
}

// HasFailures reports whether the host is not ready for server operation.
func (r Result) HasFailures() bool {
	for _, check := range r.Checks {
		if check.Status == StatusFail {
			return true
		}
	}
	return false
}

// CommandRunner is a function that executes a command and returns its
// combined output and any error. Individual check functions accept this
// so they can be tested without real executables.
type CommandRunner func(name string, args ...string) (string, error)

// CheckDocker verifies that Docker is available by running `docker info`.
func CheckDocker(run CommandRunner) Check {
	_, err := run("docker", "info")
	if err != nil {
		return Check{
			Name:    "Docker",
			Status:  StatusFail,
			Message: fmt.Sprintf("Docker is not available: %v. Install Docker: https://docs.docker.com/get-docker/", err),
		}
	}
	return Check{
		Name:    "Docker",
		Status:  StatusPass,
		Message: "Docker is available",
	}
}

// CheckZFS verifies that ZFS is available by running `zfs version`.
func CheckZFS(run CommandRunner) Check {
	_, err := run("zfs", "version")
	if err != nil {
		return Check{
			Name:    "ZFS",
			Status:  StatusFail,
			Message: fmt.Sprintf("ZFS is not available: %v. Install ZFS: https://openzfs.github.io/openzfs-docs/Getting%%20Started/index.html", err),
		}
	}
	return Check{
		Name:    "ZFS",
		Status:  StatusPass,
		Message: "ZFS is available",
	}
}

// CheckMydumper verifies that mydumper is available via `which mydumper`.
func CheckMydumper(run CommandRunner) Check {
	_, err := run("which", "mydumper")
	if err != nil {
		return Check{
			Name:    "mydumper",
			Status:  StatusFail,
			Message: fmt.Sprintf("mydumper is not available: %v. Install mydumper: https://github.com/mydumper/mydumper", err),
		}
	}
	return Check{
		Name:    "mydumper",
		Status:  StatusPass,
		Message: "mydumper is available",
	}
}

// CheckMyloader verifies that myloader is available via `which myloader`.
func CheckMyloader(run CommandRunner) Check {
	_, err := run("which", "myloader")
	if err != nil {
		return Check{
			Name:    "myloader",
			Status:  StatusFail,
			Message: fmt.Sprintf("myloader is not available: %v. Install mydumper (includes myloader): https://github.com/mydumper/mydumper", err),
		}
	}
	return Check{
		Name:    "myloader",
		Status:  StatusPass,
		Message: "myloader is available",
	}
}

// CheckServerConfig verifies that the server config file exists and is valid.
// If configPath is empty, the check passes with a note that no config was specified.
func CheckServerConfig(configPath string) Check {
	if configPath == "" {
		return Check{
			Name:    "Server Config",
			Status:  StatusPass,
			Message: "No server config path specified (use --config to check a specific file)",
		}
	}

	_, err := config.LoadServerConfig(configPath)
	if err != nil {
		return Check{
			Name:    "Server Config",
			Status:  StatusFail,
			Message: fmt.Sprintf("Server config is invalid: %v", err),
		}
	}
	return Check{
		Name:    "Server Config",
		Status:  StatusPass,
		Message: fmt.Sprintf("Server config %s is valid", configPath),
	}
}

// RunChecks runs all diagnostic checks and returns the results.
func RunChecks(run CommandRunner, configPath string) Result {
	return Result{
		Checks: []Check{
			CheckDocker(run),
			CheckZFS(run),
			CheckMydumper(run),
			CheckMyloader(run),
			CheckServerConfig(configPath),
		},
	}
}
