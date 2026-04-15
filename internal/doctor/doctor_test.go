package doctor

import (
	"fmt"
	"testing"
)

// mockRunner returns a CommandRunner that returns the given output/error.
func mockRunner(output string, err error) CommandRunner {
	return func(name string, args ...string) (string, error) {
		return output, err
	}
}

func TestCheckDocker_Pass(t *testing.T) {
	check := CheckDocker(mockRunner("Server Version: 20.10.7", nil))
	if check.Status != StatusPass {
		t.Errorf("expected pass, got %s: %s", check.Status, check.Message)
	}
	if check.Name != "Docker" {
		t.Errorf("expected name Docker, got %s", check.Name)
	}
}

func TestCheckDocker_Fail(t *testing.T) {
	check := CheckDocker(mockRunner("", fmt.Errorf("exec: docker: not found")))
	if check.Status != StatusFail {
		t.Errorf("expected fail, got %s: %s", check.Status, check.Message)
	}
}

func TestCheckZFS_Pass(t *testing.T) {
	check := CheckZFS(mockRunner("zfs-2.1.5", nil))
	if check.Status != StatusPass {
		t.Errorf("expected pass, got %s: %s", check.Status, check.Message)
	}
	if check.Name != "ZFS" {
		t.Errorf("expected name ZFS, got %s", check.Name)
	}
}

func TestCheckZFS_Fail(t *testing.T) {
	check := CheckZFS(mockRunner("", fmt.Errorf("exec: zfs: not found")))
	if check.Status != StatusFail {
		t.Errorf("expected fail, got %s: %s", check.Status, check.Message)
	}
}

func TestCheckMydumper_Pass(t *testing.T) {
	check := CheckMydumper(mockRunner("/usr/bin/mydumper", nil))
	if check.Status != StatusPass {
		t.Errorf("expected pass, got %s: %s", check.Status, check.Message)
	}
	if check.Name != "mydumper" {
		t.Errorf("expected name mydumper, got %s", check.Name)
	}
}

func TestCheckMydumper_Fail(t *testing.T) {
	check := CheckMydumper(mockRunner("", fmt.Errorf("not found")))
	if check.Status != StatusFail {
		t.Errorf("expected fail, got %s: %s", check.Status, check.Message)
	}
}

func TestCheckMyloader_Pass(t *testing.T) {
	check := CheckMyloader(mockRunner("/usr/bin/myloader", nil))
	if check.Status != StatusPass {
		t.Errorf("expected pass, got %s: %s", check.Status, check.Message)
	}
	if check.Name != "myloader" {
		t.Errorf("expected name myloader, got %s", check.Name)
	}
}

func TestCheckMyloader_Fail(t *testing.T) {
	check := CheckMyloader(mockRunner("", fmt.Errorf("not found")))
	if check.Status != StatusFail {
		t.Errorf("expected fail, got %s: %s", check.Status, check.Message)
	}
}

func TestCheckServerConfig_Pass(t *testing.T) {
	check := CheckServerConfig("")
	// With no path provided, should pass with a note
	if check.Status != StatusPass {
		t.Errorf("expected pass, got %s: %s", check.Status, check.Message)
	}
}

func TestCheckServerConfig_FileNotFound(t *testing.T) {
	check := CheckServerConfig("/nonexistent/path/config.yaml")
	if check.Status != StatusFail {
		t.Errorf("expected fail, got %s: %s", check.Status, check.Message)
	}
}

func TestRunChecks(t *testing.T) {
	runner := mockRunner("ok", nil)
	result := RunChecks(runner, "")
	if len(result.Checks) != 5 {
		t.Errorf("expected 5 checks, got %d", len(result.Checks))
	}

	// All should pass with our mock that always succeeds
	for _, c := range result.Checks {
		if c.Status != StatusPass {
			t.Errorf("check %s: expected pass, got %s: %s", c.Name, c.Status, c.Message)
		}
	}
}

func TestRunChecks_AllFail(t *testing.T) {
	runner := mockRunner("", fmt.Errorf("not found"))
	result := RunChecks(runner, "/nonexistent/config.yaml")

	// Docker, ZFS, mydumper, myloader should fail; config should also fail
	failCount := 0
	for _, c := range result.Checks {
		if c.Status == StatusFail {
			failCount++
		}
	}
	if failCount != 5 {
		t.Errorf("expected 5 failures, got %d", failCount)
	}
}

func TestCheckMessages_AreActionable(t *testing.T) {
	// Verify that failure messages provide guidance
	check := CheckDocker(mockRunner("", fmt.Errorf("not found")))
	if check.Message == "" {
		t.Error("expected a non-empty message for failed Docker check")
	}

	check = CheckZFS(mockRunner("", fmt.Errorf("not found")))
	if check.Message == "" {
		t.Error("expected a non-empty message for failed ZFS check")
	}

	check = CheckMydumper(mockRunner("", fmt.Errorf("not found")))
	if check.Message == "" {
		t.Error("expected a non-empty message for failed mydumper check")
	}

	check = CheckMyloader(mockRunner("", fmt.Errorf("not found")))
	if check.Message == "" {
		t.Error("expected a non-empty message for failed myloader check")
	}
}
