package branch

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	allowedChars      = regexp.MustCompile(`^[a-z0-9_-]+$`)
	consecutiveHyphen = regexp.MustCompile(`--`)
	reservedNames     = map[string]bool{
		"base":    true,
		"main":    true,
		"default": true,
	}
)

const maxBranchNameLen = 63

// ValidateName validates a branch name according to domain rules.
// Returns nil if valid, or an error describing the specific violation.
func ValidateName(name string) error {
	if name == "" {
		return fmt.Errorf("branch name must not be empty")
	}

	if len(name) > maxBranchNameLen {
		return fmt.Errorf("branch name must be at most %d characters, got %d", maxBranchNameLen, len(name))
	}

	if name != strings.ToLower(name) {
		return fmt.Errorf("branch name must be lowercase, got %q", name)
	}

	if name[0] < 'a' || name[0] > 'z' {
		return fmt.Errorf("branch name must start with a lowercase letter, got %q", string(name[0]))
	}

	if !allowedChars.MatchString(name) {
		return fmt.Errorf("branch name must contain only lowercase alphanumeric characters, hyphens, and underscores, got %q", name)
	}

	if consecutiveHyphen.MatchString(name) {
		return fmt.Errorf("branch name must not contain consecutive hyphens, got %q", name)
	}

	if reservedNames[name] {
		return fmt.Errorf("branch name %q is reserved", name)
	}

	return nil
}
