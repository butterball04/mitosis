package mysql

// ProcesslistChecker retrieves the current MySQL processlist.
// It is injectable for testing.
type ProcesslistChecker func() ([]ProcessInfo, error)

// ProcessInfo represents a single row from SHOW PROCESSLIST.
type ProcessInfo struct {
	ID      int
	User    string
	Time    int
	Command string
	Info    string
}

// HasLongRunningQueries checks SHOW PROCESSLIST for queries running longer
// than maxSeconds. Returns true if any are found (meaning dump should be
// deferred), along with the offending processes. Returns false if all queries
// are at or under the threshold, or if the checker returns an error.
func HasLongRunningQueries(checker ProcesslistChecker, maxSeconds int) (bool, []ProcessInfo) {
	procs, err := checker()
	if err != nil {
		return false, nil
	}

	var long []ProcessInfo
	for _, p := range procs {
		if p.Time > maxSeconds {
			long = append(long, p)
		}
	}

	return len(long) > 0, long
}
