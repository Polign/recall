package engine

import (
	"context"
	"errors"
	"io"
	"net"
)

// AvailabilityBackend optionally says which of a backend's errors mean its
// database could not answer (it is down, failing over or out of time), and not
// that it refused the request. Unavailable covers network errors and timeouts
// for every backend; this adds what only the backend's driver knows.
type AvailabilityBackend interface {
	Unavailable(err error) bool
}

// Unavailable reports whether err means that something Recall depends on, the
// database or the embedding service, could not answer, so the same call may
// succeed later. A write that failed this way may still have been made: repeat
// it with the same message id or call id, which returns what was recorded.
//
// An error, or one it wraps, with an Unavailable() bool method decides for
// itself.
func Unavailable(b Backend, err error) bool {
	if err == nil {
		return false
	}
	if ab, ok := b.(AvailabilityBackend); ok && ab.Unavailable(err) {
		return true
	}
	var decides interface{ Unavailable() bool }
	if errors.As(err, &decides) {
		return decides.Unavailable()
	}
	var network net.Error
	if errors.As(err, &network) {
		return true
	}
	for _, target := range []error{context.DeadlineExceeded, context.Canceled, io.ErrUnexpectedEOF, net.ErrClosed} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}
