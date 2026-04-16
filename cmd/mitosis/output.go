package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/butterball04/mitosis/internal/client"
	"github.com/mattn/go-isatty"
)

var (
	quietOut bool
	noColor  bool
)

type cliError struct {
	Message     string
	LikelyCause string
	Hint        string
	Code        string
	Err         error
}

type exitCodeError struct {
	Code   int
	Silent bool
	Err    error
}

func (e *cliError) Error() string {
	switch {
	case e == nil:
		return ""
	case e.Message != "":
		return e.Message
	case e.Err != nil:
		return e.Err.Error()
	default:
		return "command failed"
	}
}

func (e *cliError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *exitCodeError) Error() string {
	switch {
	case e == nil:
		return ""
	case e.Err != nil:
		return e.Err.Error()
	default:
		return fmt.Sprintf("command exited with status %d", e.Code)
	}
}

func (e *exitCodeError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

type renderedError struct {
	Message     string `json:"message"`
	LikelyCause string `json:"likely_cause,omitempty"`
	Hint        string `json:"hint,omitempty"`
	Code        string `json:"code,omitempty"`
}

func currentOutputMode() string {
	switch {
	case quietOut:
		return "quiet"
	case jsonOut:
		return "json"
	default:
		return "human"
	}
}

func emitJSON(w io.Writer, value any) error {
	if quietOut {
		return nil
	}

	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func shouldColorWriter(w io.Writer) bool {
	if noColor || os.Getenv("NO_COLOR") != "" || currentOutputMode() != "human" {
		return false
	}

	f, ok := w.(*os.File)
	if !ok {
		return false
	}

	return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
}

func shouldUseScreenControl(w io.Writer) bool {
	return shouldColorWriter(w)
}

func styleText(w io.Writer, kind, text string) string {
	if !shouldColorWriter(w) {
		return text
	}

	code := ""
	switch kind {
	case "green":
		code = "32"
	case "yellow":
		code = "33"
	case "red":
		code = "31"
	case "dim":
		code = "2"
	default:
		return text
	}

	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func renderCommandError(w io.Writer, err error) {
	detail := describeCommandError(err)

	if jsonOut {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"error": detail})
		return
	}

	if strings.Contains(detail.Message, "\n") {
		fmt.Fprintf(w, "%s\n%s\n", styleText(w, "red", "Error:"), detail.Message)
	} else {
		fmt.Fprintf(w, "%s %s\n", styleText(w, "red", "Error:"), detail.Message)
	}
	if detail.LikelyCause != "" {
		fmt.Fprintf(w, "%s %s\n", styleText(w, "yellow", "Likely cause:"), detail.LikelyCause)
	}
	if detail.Hint != "" {
		fmt.Fprintf(w, "%s %s\n", styleText(w, "green", "Hint:"), detail.Hint)
	}
}

func commandExitCode(err error) int {
	var exitErr *exitCodeError
	if errors.As(err, &exitErr) && exitErr.Code > 0 {
		return exitErr.Code
	}
	return 1
}

func shouldRenderCommandError(err error) bool {
	var exitErr *exitCodeError
	if errors.As(err, &exitErr) {
		if exitErr.Silent {
			return false
		}
		return exitErr.Err != nil
	}
	return true
}

func describeCommandError(err error) renderedError {
	var cliErr *cliError
	if errors.As(err, &cliErr) {
		return renderedError{
			Message:     cliErr.Error(),
			LikelyCause: cliErr.LikelyCause,
			Hint:        cliErr.Hint,
			Code:        cliErr.Code,
		}
	}

	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		hint := apiErr.Hint
		if hint == "" {
			hint = fallbackHint(apiErr.Code, apiErr.Message)
		}

		return renderedError{
			Message:     apiErr.Message,
			LikelyCause: fallbackLikelyCause(apiErr.Code, apiErr.Message),
			Hint:        hint,
			Code:        apiErr.Code,
		}
	}

	msg := strings.TrimSpace(err.Error())
	return renderedError{
		Message:     msg,
		LikelyCause: fallbackLikelyCause("", msg),
		Hint:        fallbackHint("", msg),
	}
}

func fallbackLikelyCause(code, message string) string {
	switch {
	case code == "unauthorized" || strings.Contains(message, "missing bearer token"):
		return "The CLI could not authenticate to the server."
	case code == "branch_not_found" || strings.Contains(message, "not found"):
		return "The referenced branch does not exist on the server."
	case code == "sync_conflict" || strings.Contains(message, "another sync operation is in progress"):
		return "A sync or snapshot task is already running."
	case strings.Contains(message, "required prefix"):
		return "The requested branch name does not satisfy the server's naming policy."
	case strings.Contains(message, "max branches"):
		return "The server has reached its configured branch limit."
	case strings.Contains(message, "invalid ttl"):
		return "The TTL value is not a valid Go duration."
	case strings.Contains(message, "load config") || strings.Contains(message, "resolve API token"):
		return "The local CLI configuration is missing or incomplete."
	case strings.Contains(message, "mysql client not found"):
		return "The local mysql CLI is not installed or not on PATH."
	default:
		return ""
	}
}

func fallbackHint(code, message string) string {
	switch {
	case code == "unauthorized" || strings.Contains(message, "missing bearer token"):
		return "set MITOSIS_API_TOKEN or update the configured token, then retry"
	case code == "branch_not_found":
		return "run `mitosis list` to find a valid branch name"
	case code == "sync_conflict" || strings.Contains(message, "another sync operation is in progress"):
		return "check progress with `mitosis admin sync status` and wait for the current operation to finish"
	case strings.Contains(message, "required prefix"):
		return "create the branch with the required prefix shown in `mitosis status`"
	case strings.Contains(message, "max branches"):
		return "delete an old branch with `mitosis delete <name>` or increase `branches.max_branches`"
	case strings.Contains(message, "invalid ttl"):
		return "use a duration like `30m`, `4h`, or `24h`"
	case strings.Contains(message, "load config"):
		return "run `mitosis admin connector add` on the server, then configure the client and retry"
	case strings.Contains(message, "resolve API token"):
		return "set the API token in your config or export `MITOSIS_API_TOKEN`"
	case strings.Contains(message, "mysql client not found"):
		return "install the mysql CLI, then retry `mitosis connect --shell`"
	default:
		return ""
	}
}

func statusText(w io.Writer, status string) string {
	switch status {
	case "running", "ready", "healthy":
		return styleText(w, "green", status)
	case "loading", "dumping", "replicating", "suspended", "warning", "syncing":
		return styleText(w, "yellow", status)
	case "error", "unhealthy", "expired":
		return styleText(w, "red", status)
	default:
		return status
	}
}

func formatAge(createdAt string, now time.Time) string {
	if createdAt == "" {
		return "-"
	}

	parsed, err := time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return "-"
	}

	return now.Sub(parsed).Round(time.Minute).String()
}

func numberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	default:
		return 0, false
	}
}

func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
