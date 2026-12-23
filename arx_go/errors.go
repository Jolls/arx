package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// loadErr turns a load error into its user-facing message: sql.ErrNoRows is
// "<What> not found", anything else a pageErr "Error loading <what>"; nil stays nil. Show it with userText.
func loadErr(what string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return &statusErr{Code: http.StatusNotFound, Msg: strings.ToUpper(what[:1]) + what[1:] + " not found"}
	}
	return pageErr("Error loading "+what, err)
}

// statusErr is a handler phase's failure carrying the response to send (#524). With Err set it is
// serverError(w, Msg, Err): a 500, Err logged, only Msg sent. Without, it is http.Error(w, Msg, Code).
// On the error page and in JSON, userText shows "Msg: <plain reason>" for a set Err.
type statusErr struct {
	Code int
	Msg  string
	Err  error
}

func (e *statusErr) Error() string {
	if e.Err != nil {
		return e.Msg + ": " + e.Err.Error()
	}
	return e.Msg
}

func (e *statusErr) Unwrap() error { return e.Err }

// badRequest is a 400 phase failure showing msg.
func badRequest(msg string) error { return &statusErr{Code: http.StatusBadRequest, Msg: msg} }

// serverErr is a 500 phase failure: err is logged, only msg is sent.
func serverErr(msg string, err error) error {
	return &statusErr{Code: http.StatusInternalServerError, Msg: msg, Err: err}
}

// stepErr is a 500 phase failure from a service sequence that names its failed step:
// fmt.Errorf("adding PO line: %w", cause) is serverErr("Error adding PO line", cause). nil stays nil.
func stepErr(err error) error {
	cause := errors.Unwrap(err)
	if cause == nil {
		return err
	}
	return serverErr("Error "+strings.TrimSuffix(err.Error(), ": "+cause.Error()), cause)
}

// redirectErr ends a write phase with a 303 to URL (a locked record back to its view page).
type redirectErr struct{ URL string }

func (e *redirectErr) Error() string { return "redirect to " + e.URL }

// fail writes the response for an error a handler's phases (or h.inTx) returned: a *redirectErr or
// *statusErr as it says, anything else (BEGIN/COMMIT) serverError with fallback.
func fail(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	var re *redirectErr
	var se *statusErr
	switch {
	case errors.As(err, &re):
		http.Redirect(w, r, re.URL, http.StatusSeeOther)
	case errors.As(err, &se) && se.Err != nil:
		serverError(w, se.Msg, se.Err)
	case errors.As(err, &se):
		http.Error(w, se.Msg, se.Code)
	default:
		serverError(w, fallback, err)
	}
}

// failPage is fail for a handler that answers with the error page: a *statusErr shows its own text,
// anything else (BEGIN/COMMIT) shows as fallback. The page is a 200, so statusErr.Code isn't sent.
func (h *Handler) failPage(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	h.renderError(w, r, h.userText(orServerErr(err, fallback)))
}

// orServerErr is err when it carries its own text (*statusErr), else (e.g. BEGIN/COMMIT) serverErr(fallback, err).
func orServerErr(err error, fallback string) error {
	var se *statusErr
	if errors.As(err, &se) {
		return err
	}
	return serverErr(fallback, err)
}
