// Typed protocol errors of the live King session (docs/protocol-v0.md §5).
//
// Every rejection the session answers carries one of the frozen codes
// "illegal" or "not_your_turn" plus a locale-neutral "why" code the client can
// resolve.  The Error type itself is declared in live.go (one place, one name);
// this file is the vocabulary of codes and the accessors.
package live

import "errors"

// The §5 codes this package can emit, aliased so they are spelled in one place.
const (
	protocolCodeIllegal     = "illegal"
	protocolCodeNotYourTurn = "not_your_turn"
)

// Error is a typed protocol error: a §5 code plus a locale-neutral why code.
// Everything the live layer rejects comes back as one of these, so a transport
// can map it straight onto protocol.Error.
type Error struct {
	Code string
	Why  string
}

// Error renders the rejection in wire terms.
func (e *Error) Error() string { return "live: " + e.Code + ": " + e.Why }

// NewError builds a protocol Error from a §5 code and a why code.
func NewError(code, why string) *Error { return &Error{Code: code, Why: why} }

// newError builds a protocol Error (prefer the named constructors below).
func newError(code, why string) *Error { return &Error{Code: code, Why: why} }

// errIllegal is error{code:"illegal"}: the move is rejected by the plugin.
func errIllegal(why string) *Error { return newError(protocolCodeIllegal, why) }

// errNotYourTurn is error{code:"not_your_turn"}: the seat owes no move now.
func errNotYourTurn(why string) *Error { return newError(protocolCodeNotYourTurn, why) }

// AsError extracts the *Error of a rejection, if the error is one.
func AsError(err error) (*Error, bool) {
	var typed *Error
	if errors.As(err, &typed) {
		return typed, true
	}
	return nil, false
}

// CodeOf is the §5 code carried by err (illegal when it carries none).
func CodeOf(err error) string {
	if typed, ok := AsError(err); ok {
		return typed.Code
	}
	return protocolCodeIllegal
}

// WhyOf is the "why" code carried by err (its message when there is none).
func WhyOf(err error) string {
	if typed, ok := AsError(err); ok {
		return typed.Why
	}
	if err == nil {
		return ""
	}
	return err.Error()
}
