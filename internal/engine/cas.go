package engine

import (
	"errors"
	"fmt"
	"time"
)

// ErrConflict is returned when a Compare-And-Swap (CAS) timestamp check fails
// because the resource in config.json was modified after the client loaded it.
var ErrConflict = errors.New("conflict: resource was modified by another user or process, please reload and try again")

func checkCASTimestamp(current time.Time, expected ...*time.Time) error {
	if len(expected) == 0 || expected[0] == nil {
		return nil
	}
	exp := *expected[0]
	if current.IsZero() && exp.IsZero() {
		return nil
	}
	if !current.Equal(exp) {
		return fmt.Errorf("%w (expected %s, current %s)", ErrConflict, formatCASTime(exp), formatCASTime(current))
	}
	return nil
}

func formatCASTime(t time.Time) string {
	if t.IsZero() {
		return "none"
	}
	return t.UTC().Format(time.RFC3339Nano)
}
