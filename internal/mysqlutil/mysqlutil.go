package mysqlutil

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
)

// ConnInfo describes how to connect to a MySQL instance.
type ConnInfo struct {
	Host     string
	Port     int
	User     string
	Password string
}

// ParseConnInfo accepts either host:port or mysql://user:pass@host:port.
func ParseConnInfo(target string) (ConnInfo, error) {
	if strings.HasPrefix(target, "mysql://") {
		u, err := url.Parse(target)
		if err != nil {
			return ConnInfo{}, err
		}
		host, portString, err := net.SplitHostPort(u.Host)
		if err != nil {
			return ConnInfo{}, err
		}
		port, err := strconv.Atoi(portString)
		if err != nil {
			return ConnInfo{}, err
		}
		password, _ := u.User.Password()
		return ConnInfo{
			Host:     host,
			Port:     port,
			User:     firstNonEmpty(u.User.Username(), "root"),
			Password: password,
		}, nil
	}

	host, portString, err := net.SplitHostPort(target)
	if err != nil {
		return ConnInfo{}, err
	}
	port, err := strconv.Atoi(portString)
	if err != nil {
		return ConnInfo{}, err
	}
	return ConnInfo{Host: host, Port: port, User: "root"}, nil
}

// Runner abstracts mysql CLI access for querying and executing SQL.
type Runner interface {
	Query(ctx context.Context, target string, sql string) (string, error)
	Exec(ctx context.Context, target string, sql string) error
}

// CLIRunner executes mysql CLI commands.
type CLIRunner struct{}

func (r *CLIRunner) Query(ctx context.Context, target string, sql string) (string, error) {
	conn, err := ParseConnInfo(target)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "mysql", mysqlArgs(conn, sql, true)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("mysql query failed: %w\nOutput: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *CLIRunner) Exec(ctx context.Context, target string, sql string) error {
	conn, err := ParseConnInfo(target)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "mysql", mysqlArgs(conn, sql, false)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("mysql exec failed: %w\nOutput: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func mysqlArgs(conn ConnInfo, sql string, batch bool) []string {
	args := []string{
		"-h", conn.Host,
		"-P", strconv.Itoa(conn.Port),
		"-u", firstNonEmpty(conn.User, "root"),
	}
	if conn.Password != "" {
		args = append(args, "-p"+conn.Password)
	}
	if batch {
		args = append(args, "--batch", "--skip-column-names", "--raw")
	}
	args = append(args, "-e", sql)
	return args
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
