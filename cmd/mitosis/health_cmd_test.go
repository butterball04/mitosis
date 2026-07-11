package main

import (
	"os"
	"strings"
	"testing"
)

func TestAdminHealthFailsWhenRequiredPrerequisitesFail(t *testing.T) {
	t.Setenv("PATH", t.TempDir()+string(os.PathListSeparator)+os.Getenv("PATH"))
	stdout, _, err := executeCommand(t, "admin", "health")
	if err == nil {
		t.Fatalf("health returned success despite failed checks:\n%s", stdout)
	}
	if !strings.Contains(stdout, "[FAIL]") {
		t.Fatalf("health output does not show failed checks:\n%s", stdout)
	}
	if !strings.Contains(stdout, "mitosis admin health") {
		t.Fatalf("health output uses the wrong command label:\n%s", stdout)
	}
}
