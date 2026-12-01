package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"testing"
)

type decidedError bool

func (decidedError) Error() string       { return "status" }
func (d decidedError) Unavailable() bool { return bool(d) }

type pickyBackend struct {
	Backend
	down error
}

func (b pickyBackend) Unavailable(err error) bool { return errors.Is(err, b.down) }

func TestUnavailable(t *testing.T) {
	refused := &url.Error{Op: "Post", URL: "http://db", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	stepping := errors.New("primary stepped down")
	for _, tc := range []struct {
		name string
		b    Backend
		err  error
		want bool
	}{
		{"no error", nil, nil, false},
		{"refused connection, wrapped", nil, fmt.Errorf("polign: request: %w", refused), true},
		{"deadline", nil, fmt.Errorf("x: %w", context.DeadlineExceeded), true},
		{"answer cut off", nil, fmt.Errorf("x: %w", io.ErrUnexpectedEOF), true},
		{"a status that is an outage", nil, fmt.Errorf("x: %w", decidedError(true)), true},
		{"a status that is an answer", nil, fmt.Errorf("x: %w", decidedError(false)), false},
		{"anything else", nil, errors.New("malformed record"), false},
		{"lease lost", nil, ErrLeaseLost, false},
		{"what the backend knows", pickyBackend{down: stepping}, fmt.Errorf("x: %w", stepping), true},
		{"what it does not", pickyBackend{down: stepping}, errors.New("other"), false},
		{"a network error under a backend that does not know it", pickyBackend{down: stepping}, refused, true},
	} {
		if got := Unavailable(tc.b, tc.err); got != tc.want {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}
