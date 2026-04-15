package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestAllRequiredCommandsExist builds the root command tree and verifies
// that every CLI command required by the v1 design (section 15.3) is registered.
func TestAllRequiredCommandsExist(t *testing.T) {
	root := buildRootCmd()

	// Top-level commands that must exist.
	topLevel := []string{"init", "daemon", "sync", "branch", "status", "doctor", "setup", "version"}
	for _, name := range topLevel {
		cmd, _, err := root.Find([]string{name})
		if err != nil || cmd.Name() != name {
			t.Errorf("missing top-level command: mitosis %s", name)
		}
	}

	// init --server must be a recognised flag.
	initCmd, _, _ := root.Find([]string{"init"})
	if initCmd == nil {
		t.Fatal("init command not found")
	}
	if initCmd.Flags().Lookup("server") == nil {
		t.Error("init command missing --server flag")
	}

	// sync subcommands that must exist.
	syncSubs := []string{"init", "status", "snapshot", "repair"}
	for _, name := range syncSubs {
		cmd, _, err := root.Find([]string{"sync", name})
		if err != nil || cmd.Name() != name {
			t.Errorf("missing command: mitosis sync %s", name)
		}
	}

	// branch subcommands that must exist.
	branchSubs := []string{"create", "list", "connect", "delete", "suspend", "resume"}
	for _, name := range branchSubs {
		cmd, _, err := root.Find([]string{"branch", name})
		if err != nil || cmd.Name() != name {
			t.Errorf("missing command: mitosis branch %s", name)
		}
	}

	branchCreate, _, _ := root.Find([]string{"branch", "create"})
	if branchCreate == nil {
		t.Fatal("branch create command not found")
	}
	if branchCreate.Flags().Lookup("ttl") == nil {
		t.Error("branch create command missing --ttl flag")
	}
}

// TestVersionCommandOutput verifies that `mitosis version` prints the expected
// format using the default (uninjected) variable values.
func TestVersionCommandOutput(t *testing.T) {
	root := buildRootCmd()

	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetArgs([]string{"version"})

	if err := root.Execute(); err != nil {
		t.Fatalf("version command failed: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, "mitosis version dev") {
		t.Errorf("expected output to contain 'mitosis version dev', got: %s", out)
	}
	if !strings.Contains(out, "commit: unknown") {
		t.Errorf("expected output to contain 'commit: unknown', got: %s", out)
	}
	if !strings.Contains(out, "built: unknown") {
		t.Errorf("expected output to contain 'built: unknown', got: %s", out)
	}
}

func TestFormatTTLRemaining(t *testing.T) {
	if got := formatTTLRemaining(2 * 3600); got != "2h0m0s" {
		t.Errorf("formatTTLRemaining(2h) = %q, want %q", got, "2h0m0s")
	}
	if got := formatTTLRemaining(30 * 60); got != "! 30m0s" {
		t.Errorf("formatTTLRemaining(30m) = %q, want %q", got, "! 30m0s")
	}
	if got := formatTTLRemaining(0); got != "expired" {
		t.Errorf("formatTTLRemaining(0) = %q, want %q", got, "expired")
	}
}

func TestCommandsIncludeExamples(t *testing.T) {
	root := buildRootCmd()

	commands := [][]string{
		{},
		{"init"},
		{"setup"},
		{"doctor"},
		{"daemon"},
		{"status"},
		{"version"},
		{"branch"},
		{"branch", "create"},
		{"branch", "list"},
		{"branch", "connect"},
		{"branch", "delete"},
		{"branch", "suspend"},
		{"branch", "resume"},
		{"sync"},
		{"sync", "init"},
		{"sync", "status"},
		{"sync", "snapshot"},
		{"sync", "repair"},
		{"sync", "snapshots"},
	}

	for _, path := range commands {
		cmd := root
		var err error
		if len(path) > 0 {
			cmd, _, err = root.Find(path)
			if err != nil {
				t.Fatalf("find %v: %v", path, err)
			}
		}
		if strings.TrimSpace(cmd.Example) == "" {
			t.Errorf("command %q missing Example text", cmd.CommandPath())
		}
	}
}
