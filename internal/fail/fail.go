// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Package fail is the only place where errors are made.
//
// Every error the module creates carries a Code, so a caller, a log line and
// a test can tell failures apart without reading message text. Code outside
// this package does not call errors.New, fmt.Errorf or panic.
package fail

import (
	"errors"
	"fmt"
)

// Code names one kind of failure. A code is lower-case words joined by dots,
// with the owning package first, for example "config.read".
type Code string

// Unknown is the code reported for an error that was not made by this package.
const Unknown Code = "unknown"

// Error is a coded error. The zero value is not useful; build one with New,
// Newf or Wrap.
type Error struct {
	code  Code
	msg   string
	cause error
}

// New returns an error with the given code and message.
func New(code Code, msg string) *Error {
	return &Error{code: code, msg: msg}
}

// Newf returns an error with the given code and a formatted message.
// The format verbs are those of fmt.Sprintf; %w is not supported, use Wrap.
func Newf(code Code, format string, args ...any) *Error {
	return &Error{code: code, msg: fmt.Sprintf(format, args...)}
}

// Wrap returns an error with the given code and message that keeps cause in
// its chain. A nil cause yields the same result as New.
func Wrap(cause error, code Code, msg string) *Error {
	return &Error{code: code, msg: msg, cause: cause}
}

// Error returns "code: message", followed by ": cause" when there is one.
func (e *Error) Error() string {
	if e.cause == nil {
		return string(e.code) + ": " + e.msg
	}
	return string(e.code) + ": " + e.msg + ": " + e.cause.Error()
}

// Unwrap returns the wrapped cause, or nil.
func (e *Error) Unwrap() error { return e.cause }

// Code returns the error's own code.
func (e *Error) Code() Code { return e.code }

// CodeOf returns the code of the outermost coded error in err's chain.
// It returns the empty code for a nil error and Unknown when the chain holds
// no coded error.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	if e, ok := errors.AsType[*Error](err); ok {
		return e.code
	}
	return Unknown
}

// Has reports whether any coded error in err's chain carries code.
func Has(err error, code Code) bool {
	for err != nil {
		e, ok := errors.AsType[*Error](err)
		if !ok {
			return false
		}
		if e.code == code {
			return true
		}
		err = e.cause
	}
	return false
}
