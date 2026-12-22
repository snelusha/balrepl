package balrepl

import (
	"github.com/ballerina-nutcracker/ballerina/values"

	"github.com/snelusha/balrepl/internal/engine"
)

// Result is the outcome of a successful evaluation.
type Result struct {
	// Value is nil if there is no value.
	Value values.BalValue
	// Notices are messages for the user.
	Notices []string
}

// String returns the value in Ballerina syntax, or "" if there is none.
func (r Result) String() string {
	if r.Value == nil {
		return ""
	}
	return values.BalString(r.Value, make(map[uintptr]bool))
}

type (
	// Diagnostic is a compiler message. Line is zero if it has no position.
	Diagnostic = engine.Diagnostic
	// CompileError reports input that is not valid.
	CompileError = engine.CompileError
	// RuntimeError reports a panic, or an error returned by a check expression.
	RuntimeError = engine.RuntimeError
)

// ErrInterrupted is returned when the context ends during an evaluation.
var ErrInterrupted = engine.ErrInterrupted
