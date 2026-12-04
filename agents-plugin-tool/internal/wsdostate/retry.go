package wsdostate

import (
	"context"
	"errors"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	sqliteRetryAttempts  = 8
	sqliteRetryBaseDelay = 10 * time.Millisecond
	sqliteRetryMaxDelay  = 120 * time.Millisecond
)

func withSQLiteRetry(ctx context.Context, fn func() error) error {
	var err error
	delay := sqliteRetryBaseDelay
	for attempt := 0; attempt < sqliteRetryAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err = fn()
		if !isSQLiteBusyOrLocked(err) {
			return err
		}
		if attempt == sqliteRetryAttempts-1 {
			break
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if delay *= 2; delay > sqliteRetryMaxDelay {
			delay = sqliteRetryMaxDelay
		}
	}
	return err
}

func isSQLiteBusyOrLocked(err error) bool {
	if err == nil {
		return false
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		primary := sqliteErr.Code() & 0xff
		return primary == sqlite3.SQLITE_BUSY || primary == sqlite3.SQLITE_LOCKED
	}
	message := strings.ToUpper(err.Error())
	return strings.Contains(message, "SQLITE_BUSY") || strings.Contains(message, "SQLITE_LOCKED") || strings.Contains(message, "DATABASE IS LOCKED")
}
