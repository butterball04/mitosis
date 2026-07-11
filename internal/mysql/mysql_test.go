package mysql_test

import (
	"testing"

	"github.com/butterball04/mitosis/internal/mysql"
)

func TestContainerConfigSetsCorrectImage(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	cfg, _, _ := e.ContainerConfig("feat-1", "/mitosis/branches/feat-1", 4001, "")

	if cfg.Image != "mitosis/mysql:8.0" {
		t.Errorf("Image = %q, want %q", cfg.Image, "mitosis/mysql:8.0")
	}
}

func TestContainerConfigSetsEmptyPassword(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	cfg, _, _ := e.ContainerConfig("feat-1", "/mitosis/branches/feat-1", 4001, "")

	found := false
	for _, env := range cfg.Env {
		if env == "MYSQL_ALLOW_EMPTY_PASSWORD=1" {
			found = true
		}
	}
	if !found {
		t.Error("MYSQL_ALLOW_EMPTY_PASSWORD=1 not in Env")
	}
}

func TestContainerConfigSetsMySQLFlags(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	cfg, _, _ := e.ContainerConfig("feat-1", "/mitosis/branches/feat-1", 4001, "")

	wantFlags := []string{
		"--innodb-file-per-table=1",
		"--server-id=4001",
		"--skip-log-bin",
		"--skip-replica-start",
	}

	for _, want := range wantFlags {
		found := false
		for _, got := range cfg.Cmd {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing flag %q in Cmd %v", want, cfg.Cmd)
		}
	}
}

func TestContainerConfigBindsDataDir(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	_, hostCfg, _ := e.ContainerConfig("feat-1", "/mitosis/branches/feat-1", 4001, "")

	wantBind := "/mitosis/branches/feat-1:/var/lib/mysql"
	found := false
	for _, bind := range hostCfg.Binds {
		if bind == wantBind {
			found = true
		}
	}
	if !found {
		t.Errorf("Binds = %v, want %q", hostCfg.Binds, wantBind)
	}
}

func TestContainerConfigMapsPort(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	_, hostCfg, _ := e.ContainerConfig("feat-1", "/mitosis/branches/feat-1", 4001, "")

	bindings := hostCfg.PortBindings["3306/tcp"]
	if len(bindings) != 1 {
		t.Fatalf("PortBindings[3306/tcp] has %d bindings, want 1", len(bindings))
	}
	if bindings[0].HostPort != "4001" {
		t.Errorf("HostPort = %q, want %q", bindings[0].HostPort, "4001")
	}
}

func TestContainerPortsBindOnlyToLoopback(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	_, branchHost, _ := e.ContainerConfig("feat-1", "/mitosis/branches/feat-1", 4001, "secret")
	_, baseHost, _ := e.BaseContainerConfig("/mitosis/base", 3307)

	for name, hostCfg := range map[string]struct {
		bindings map[string][]string
	}{
		"branch": {bindings: map[string][]string{"3306/tcp": {branchHost.PortBindings["3306/tcp"][0].HostIP}}},
		"base":   {bindings: map[string][]string{"3306/tcp": {baseHost.PortBindings["3306/tcp"][0].HostIP}}},
	} {
		if got := hostCfg.bindings["3306/tcp"][0]; got != "127.0.0.1" {
			t.Errorf("%s HostIP = %q, want 127.0.0.1", name, got)
		}
	}
}

func TestContainerName(t *testing.T) {
	name := mysql.ContainerName("feat-1")
	if name != "mitosis-feat-1" {
		t.Errorf("ContainerName = %q, want %q", name, "mitosis-feat-1")
	}
}

func TestBaseContainerConfigUsesServerID999(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	cfg, _, containerName := e.BaseContainerConfig("/mitosis/base", 3307)

	if containerName != "mitosis-base" {
		t.Errorf("containerName = %q, want %q", containerName, "mitosis-base")
	}

	found := false
	for _, cmd := range cfg.Cmd {
		if cmd == "--server-id=999" {
			found = true
		}
	}
	if !found {
		t.Error("missing --server-id=999 in base container Cmd")
	}
}

func TestBaseContainerConfigEnablesGTIDReplication(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	cfg, _, _ := e.BaseContainerConfig("/mitosis/base", 3307)

	for _, want := range []string{
		"--log-bin=mitosis-bin",
		"--gtid-mode=ON",
		"--enforce-gtid-consistency=ON",
		"--log-replica-updates=ON",
		"--replicate-wild-ignore-table=mysql.%",
		"--replicate-wild-ignore-table=sys.%",
		"--replicate-wild-ignore-table=performance_schema.%",
		"--replicate-wild-ignore-table=information_schema.%",
	} {
		found := false
		for _, got := range cfg.Cmd {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("base command missing %q: %v", want, cfg.Cmd)
		}
	}
}

func TestBaseContainerConfigUsesUnlessStoppedRestart(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	_, hostCfg, _ := e.BaseContainerConfig("/mitosis/base", 3307)

	if hostCfg.RestartPolicy.Name != "unless-stopped" {
		t.Errorf("RestartPolicy = %q, want %q", hostCfg.RestartPolicy.Name, "unless-stopped")
	}
}

func TestBranchContainerDoesNotAutoRestart(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	_, hostCfg, _ := e.ContainerConfig("feat-1", "/mitosis/branches/feat-1", 4001, "")

	if hostCfg.RestartPolicy.Name != "no" {
		t.Errorf("RestartPolicy = %q, want %q", hostCfg.RestartPolicy.Name, "no")
	}
}

func TestContainerConfigSetsRootPassword(t *testing.T) {
	e := mysql.NewEngine("mitosis/mysql:8.0", "mitosis-net")
	cfg, _, _ := e.ContainerConfig("feat-1", "/mitosis/branches/feat-1", 4001, "s3cret-pw")

	found := false
	for _, env := range cfg.Env {
		if env == "MYSQL_ROOT_PASSWORD=s3cret-pw" {
			found = true
		}
	}
	if !found {
		t.Errorf("MYSQL_ROOT_PASSWORD=s3cret-pw not in Env, got %v", cfg.Env)
	}

	// Should NOT have MYSQL_ALLOW_EMPTY_PASSWORD when password is set
	for _, env := range cfg.Env {
		if env == "MYSQL_ALLOW_EMPTY_PASSWORD=1" {
			t.Error("MYSQL_ALLOW_EMPTY_PASSWORD=1 should not be set when password is provided")
		}
	}
}
