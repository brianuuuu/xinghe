package store

import (
	"fmt"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/brianuuuu/xinghe/internal/domain"
)

// SQLiteProbeReport records measured engine identity and connection settings.
// BackupAPIAvailable becomes true only after ProbeBackupAPI succeeds.
type SQLiteProbeReport struct {
	GoVersion           string
	DriverModule        string
	DriverVersion       string
	SQLiteVersion       string
	SQLiteSourceID      string
	WALResetFixVerified bool
	BackupAPIAvailable  bool
	PRAGMAJournalMode   string
	PRAGMASynchronous   int
	PRAGMAForeignKeys   int
	PRAGMABusyTimeout   int
}

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
var sourcePattern = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}) ([0-9a-f]{64})$`)

// VerifySQLiteIdentity fails closed unless both the version and full source ID
// match an audited release containing the WAL-reset fix.
func VerifySQLiteIdentity(version, sourceID string) error {
	if !versionPattern.MatchString(version) {
		return unavailable("invalid SQLite version", nil)
	}
	var v [3]uint64
	for i, p := range strings.Split(version, ".") {
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return unavailable("invalid SQLite version", err)
		}
		v[i] = n
	}
	m := sourcePattern.FindStringSubmatch(sourceID)
	if m == nil {
		return unavailable("invalid SQLite source ID", nil)
	}
	if _, err := time.Parse("2006-01-02 15:04:05", m[1]); err != nil {
		return unavailable("invalid SQLite source date", err)
	}
	fixed := v[0] > 3 || (v[0] == 3 && (v[1] > 51 || (v[1] == 51 && v[2] >= 3))) || version == "3.44.6" || version == "3.50.7"
	if !fixed {
		return unavailable("SQLite WAL-reset fix is required", nil)
	}
	var expected string
	switch version {
	case "3.54.1":
		expected = "2026-10-16 14:45:20 555e07ef33f69a0957d24d8e555b702464a131d6f1607f4c3c1e4551e8e6ca76"
	case "3.51.3":
		expected = "2026-03-13 10:38:09 737ae4a34738ffa0c3ff7f9bb18df914dd1cad163f28fd6b6e114a344fe6d618"
	}
	if expected == "" || sourceID != expected {
		return unavailable("SQLite source identity has not been audited", nil)
	}
	return nil
}

func buildProbe() SQLiteProbeReport {
	p := SQLiteProbeReport{GoVersion: runtime.Version(), DriverModule: "modernc.org/sqlite"}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == p.DriverModule {
				p.DriverVersion = dep.Version
				if dep.Replace != nil {
					p.DriverVersion = fmt.Sprintf("%s (replaced by %s %s)", dep.Version, dep.Replace.Path, dep.Replace.Version)
				}
			}
		}
	}
	return p
}

func unavailable(message string, cause error) error {
	return &domain.AppError{Code: domain.ErrStorageUnavailable, Message: message, Cause: cause}
}
