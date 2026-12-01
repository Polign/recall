package engine

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument means an agent call was given a value it does not
	// take, such as an unknown role. Nothing was written.
	ErrInvalidArgument = errors.New("recall: invalid argument")
	// ErrNotFound means the agent has no such action or output.
	ErrNotFound = errors.New("recall: not found")
	// ErrActionEnded means the action already ended with another outcome.
	// The first outcome stands.
	ErrActionEnded = errors.New("recall: action already ended")
	// ErrIDConflict means a message id or call id is already recorded for a
	// different message or call. Nothing was written. Ids must be unique for
	// the agent: a repeated one is answered with what was recorded under it.
	ErrIDConflict = errors.New("recall: id already used for something else")
)

// agentError is a message a caller can classify with errors.Is.
type agentError struct {
	kind error
	msg  string
}

func (e *agentError) Error() string { return e.msg }
func (e *agentError) Unwrap() error { return e.kind }

func invalidf(format string, args ...any) error {
	return &agentError{ErrInvalidArgument, fmt.Sprintf(format, args...)}
}
