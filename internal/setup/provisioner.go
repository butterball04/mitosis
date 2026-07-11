package setup

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Provisioner manages the creation of MySQL users on the source database
// using the `mysql` CLI rather than a Go SQL driver.
type Provisioner struct {
	Host     string
	Port     int
	User     string
	Password string
	Output   io.Writer
}

// ProvisionResult holds the credentials for the created MySQL users.
type ProvisionResult struct {
	DumpUser     string
	DumpPassword string
	ReplUser     string
	ReplPassword string
}

// GeneratePassword generates a cryptographically random password.
//
// Returns a 22-character base64url string (16 bytes of entropy, 128 bits).
// Length is kept below 32 characters because MySQL's `CHANGE REPLICATION
// SOURCE TO ... SOURCE_PASSWORD = '...'` statement rejects passwords longer
// than 32 chars (`ERROR 3056: The password provided for the replication user
// exceeds the maximum length of 32 characters`), and we reuse this helper
// for both the dump and replication user.
func GeneratePassword() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// DumpUserSQL returns the SQL statements needed to create the mitosis_dump
// user with the required privileges.
func DumpUserSQL(username, password string) []string {
	return []string{
		fmt.Sprintf("CREATE USER '%s'@'%%' IDENTIFIED WITH caching_sha2_password BY '%s'", username, escapeSQLString(password)),
		fmt.Sprintf("GRANT SELECT, SHOW DATABASES, SHOW VIEW, PROCESS, RELOAD, LOCK TABLES, REPLICATION CLIENT ON *.* TO '%s'@'%%'", username),
		"FLUSH PRIVILEGES",
	}
}

// ReplUserSQL returns the SQL statements needed to create the mitosis_repl
// user with the required privileges.
func ReplUserSQL(username, password string) []string {
	return []string{
		fmt.Sprintf("CREATE USER '%s'@'%%' IDENTIFIED WITH caching_sha2_password BY '%s'", username, escapeSQLString(password)),
		fmt.Sprintf("GRANT REPLICATION SLAVE, REPLICATION CLIENT ON *.* TO '%s'@'%%'", username),
		"FLUSH PRIVILEGES",
	}
}

// DropUserSQL returns the SQL to drop a user if it exists.
func DropUserSQL(username string) string {
	return fmt.Sprintf("DROP USER IF EXISTS '%s'@'%%'", username)
}

// CheckUserExistsSQL returns SQL that checks whether a MySQL user exists.
func CheckUserExistsSQL(username string) string {
	return fmt.Sprintf("SELECT User FROM mysql.user WHERE User='%s'", escapeSQLString(username))
}

// RunSQL executes a single SQL statement against the source database via the
// mysql CLI. It returns the stdout output and any error.
func (p *Provisioner) RunSQL(sql string) (string, error) {
	args := []string{
		"-h", p.Host,
		"-P", fmt.Sprintf("%d", p.Port),
		"-u", p.User,
		"--batch",
		"--skip-column-names",
		"-e", sql,
	}
	cmd := exec.Command("mysql", args...)
	const passwordPrefix = "MYSQL_PWD="
	env := make([]string, 0, len(os.Environ())+1)
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, passwordPrefix) {
			env = append(env, item)
		}
	}
	cmd.Env = append(env, passwordPrefix+p.Password)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("mysql command failed: %w\nOutput: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// CheckUserExists checks if a MySQL user exists on the source database.
func (p *Provisioner) CheckUserExists(username string) (bool, error) {
	out, err := p.RunSQL(CheckUserExistsSQL(username))
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// ProvisionUsers creates the mitosis_dump and mitosis_repl users on the source
// database. It returns the generated credentials or an error.
// If skipExisting is true, existing users are not recreated; their passwords
// cannot be recovered and the caller should use previously stored credentials.
func (p *Provisioner) ProvisionUsers(recreate bool) (*ProvisionResult, error) {
	out := p.Output
	if out == nil {
		out = os.Stdout
	}

	dumpPass, err := GeneratePassword()
	if err != nil {
		return nil, fmt.Errorf("generate dump password: %w", err)
	}
	replPass, err := GeneratePassword()
	if err != nil {
		return nil, fmt.Errorf("generate repl password: %w", err)
	}

	result := &ProvisionResult{
		DumpUser:     "mitosis_dump",
		DumpPassword: dumpPass,
		ReplUser:     "mitosis_repl",
		ReplPassword: replPass,
	}

	// Create or recreate dump user
	if recreate {
		if _, err := p.RunSQL(DropUserSQL(result.DumpUser)); err != nil {
			return nil, fmt.Errorf("drop dump user: %w", err)
		}
	}
	for _, sql := range DumpUserSQL(result.DumpUser, result.DumpPassword) {
		if _, err := p.RunSQL(sql); err != nil {
			fmt.Fprintf(out, "\nPartial provisioning failure. To clean up, run:\n")
			fmt.Fprintf(out, "  mysql -h %s -P %d -u %s -p -e \"DROP USER IF EXISTS '%s'@'%%';\"\n",
				p.Host, p.Port, p.User, result.DumpUser)
			return nil, fmt.Errorf("create dump user: %w", err)
		}
	}

	// Create or recreate repl user
	if recreate {
		if _, err := p.RunSQL(DropUserSQL(result.ReplUser)); err != nil {
			return nil, fmt.Errorf("drop repl user: %w", err)
		}
	}
	for _, sql := range ReplUserSQL(result.ReplUser, result.ReplPassword) {
		if _, err := p.RunSQL(sql); err != nil {
			fmt.Fprintf(out, "\nPartial provisioning failure. To clean up, run:\n")
			fmt.Fprintf(out, "  mysql -h %s -P %d -u %s -p -e \"DROP USER IF EXISTS '%s'@'%%'; DROP USER IF EXISTS '%s'@'%%';\"\n",
				p.Host, p.Port, p.User, result.DumpUser, result.ReplUser)
			return nil, fmt.Errorf("create repl user: %w", err)
		}
	}

	return result, nil
}

// escapeSQLString performs minimal escaping for use inside single-quoted SQL strings.
func escapeSQLString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `\'`)
	return s
}
