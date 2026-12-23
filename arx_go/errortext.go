package main

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5/pgconn"

	"arx/internal/usererr"
)

// userErr is what a page or JSON response shows for a failed step: "<msg>: <reason>" (#626). See userText.
func (h *Handler) userErr(msg string, err error) string { return h.userText(serverErr(msg, err)) }

// userText is err as the user may see it. Text written for the user (statusErr.Msg, usererr) is shown
// as it is; a database, file or other internal cause becomes a plain sentence and the full error is
// logged. In debug mode the full error is shown.
func (h *Handler) userText(err error) string {
	msg, internal := splitErr(err)
	if !internal {
		return msg
	}
	log.Print(err)
	if h.cfg().DebugMode {
		return err.Error()
	}
	return msg
}

// splitErr returns the user's text for err and whether it leaves out an internal cause.
func splitErr(err error) (msg string, internal bool) {
	var se *statusErr
	var ue *usererr.Error
	switch {
	case errors.As(err, &se) && se.Err != nil:
		reason, internal := splitErr(se.Err)
		return se.Msg + ": " + reason, internal
	case errors.As(err, &se):
		return se.Msg, false
	case errors.As(err, &ue):
		return ue.Msg, ue.Err != nil
	}
	return plainReason(err), true
}

const (
	reasonUnknown = "something went wrong, please try again (details in the server log)"
	reasonDBDown  = "the database can't be reached; check the network connection and try again"
	reasonNumber  = "a number or date is not valid"
)

// plainReason says what an internal error means for the user.
func plainReason(err error) string {
	var (
		connErr *pgconn.ConnectError
		netErr  *net.OpError
		pgErr   *pgconn.PgError
		pathErr *fs.PathError
		linkErr *os.LinkError
		sizeErr *http.MaxBytesError
		numErr  *strconv.NumError
	)
	switch {
	// Outgoing HTTP (DigiKey) reports its own usererr, so a network error here is the database's.
	case errors.As(err, &connErr), errors.As(err, &netErr), errors.Is(err, driver.ErrBadConn), errors.Is(err, io.ErrUnexpectedEOF):
		return reasonDBDown
	case errors.As(err, &pgErr):
		return pgReason(pgErr)
	case errors.Is(err, sql.ErrNoRows):
		return "it was not found; it may have been deleted"
	case errors.As(err, &pathErr), errors.As(err, &linkErr):
		return fileReason(err)
	case errors.Is(err, http.ErrMissingFile):
		return "no file was chosen"
	case errors.As(err, &sizeErr):
		return "the upload is too large"
	case errors.As(err, &numErr):
		return reasonNumber
	}
	return reasonUnknown
}

// uniqueReasons names what a unique constraint (lowercase, as Postgres reports it) protects.
var uniqueReasons = map[string]string{
	"uq_part_number_part_number": "that part number is already in use",
	"uq_purchase_order_number":   "that PO number is already in use",
	"uq_company_name":            "a company with that name already exists",
	"uq_mfg_part_combo":          "that manufacturer part number is already on this part",
	"uq_unit_serial":             "that serial number is already in use for this part",
	"uq_price_active_combo":      "an active price already exists for this supplier and pack size",
}

func pgReason(e *pgconn.PgError) string {
	switch e.Code {
	case "23505": // unique_violation
		if s := uniqueReasons[strings.ToLower(e.ConstraintName)]; s != "" {
			return s
		}
		return "that value is already in use"
	case "23503": // foreign_key_violation
		if strings.HasPrefix(e.Message, "insert") {
			return "it refers to something that no longer exists"
		}
		return "it is still in use elsewhere"
	case "23502": // not_null_violation
		return "a required value is missing"
	case "23514": // check_violation
		return "a value is outside the allowed range or choices"
	case "22001": // string_data_right_truncation
		return "some text is too long; shorten it and try again"
	case "22003": // numeric_value_out_of_range
		return "a number is too large"
	case "22P02", "22007", "22008": // invalid text for a number or date, date out of range
		return reasonNumber
	case "40001", "40P01": // serialization_failure, deadlock_detected
		return "someone else was saving at the same time, please try again"
	case "57P01", "57P02", "57P03", "53300": // server shutting down or starting, too many connections
		return reasonDBDown
	}
	if strings.HasPrefix(e.Code, "08") { // connection_exception
		return reasonDBDown
	}
	return reasonUnknown
}

func fileReason(err error) string {
	const windowsSharingViolation = syscall.Errno(32)
	switch {
	case runtime.GOOS == "windows" && errors.Is(err, windowsSharingViolation):
		return "the file is open in another program; close it and try again"
	case errors.Is(err, fs.ErrPermission):
		return "Arx does not have permission to use that file or folder"
	case errors.Is(err, fs.ErrNotExist):
		return "the file or folder was not found"
	}
	return "the file or folder can't be read or written; check that it is available (details in the server log)"
}
