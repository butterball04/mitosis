package branch

import (
	"fmt"
	"time"
)

// SnapshotInfo is an API-friendly representation of a ZFS snapshot.
type SnapshotInfo struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UsedBytes uint64    `json:"used_bytes"`
}

// FormatSnapshotName returns a snapshot name in the format snap-YYYYMMDD-HHMMSS using UTC time.
func FormatSnapshotName(t time.Time) string {
	u := t.UTC()
	return fmt.Sprintf("snap-%04d%02d%02d-%02d%02d%02d",
		u.Year(), u.Month(), u.Day(),
		u.Hour(), u.Minute(), u.Second())
}
