package main

import (
	"database/sql"
	"errors"
	"strings"
)

// loadErr turns a load error into its user-facing message: sql.ErrNoRows is
// "<What> not found", anything else "Error loading <what>: <err>"; nil stays nil.
func loadErr(what string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New(strings.ToUpper(what[:1]) + what[1:] + " not found")
	}
	return pageErr("Error loading "+what, err)
}
