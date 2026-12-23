// Package usererr marks the errors of a domain service whose text is written for the user (#626).
// The web handlers show that text and replace every other error's with a plain message.
package usererr

import "fmt"

// Error is an error whose Msg a user may see. Err, when set, is the internal cause: only logged.
type Error struct {
	Msg string
	Err error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Msg + ": " + e.Err.Error()
	}
	return e.Msg
}

func (e *Error) Unwrap() error { return e.Err }

// Errorf is an Error showing the formatted text, without a cause.
func Errorf(format string, args ...any) error { return &Error{Msg: fmt.Sprintf(format, args...)} }
