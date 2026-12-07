// Package sqlite holds the SQLite-specific pieces of the store: migrations
// and driver-error translation. Swapping databases (spec §3, phase 3)
// changes this package and nothing above it.
package sqlite

import (
	"errors"

	drv "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// IsUniqueViolation reports whether err is a UNIQUE constraint violation
// (e.g. a duplicate username on INSERT), so callers can answer 409
// instead of 500.
func IsUniqueViolation(err error) bool {
	var sqlErr *drv.Error
	return errors.As(err, &sqlErr) && sqlErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}
