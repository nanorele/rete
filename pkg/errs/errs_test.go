package errs

import (
	"errors"
	"io"
	"testing"
)

func TestWrapKeepsCauseAndPrefixesText(t *testing.T) {
	err := Wrap("read config", io.EOF)
	if err.Error() != "read config: EOF" || !errors.Is(err, io.EOF) {
		t.Fatalf("Wrap = %q, Is(EOF) = %v", err, errors.Is(err, io.EOF))
	}
}

func TestWrapOfNilCauseIsJustThePrefix(t *testing.T) {
	err := Wrap("nothing", nil)
	if err.Error() != "nothing" || errors.Unwrap(err) != nil {
		t.Fatalf("Wrap(nil) = %q", err)
	}
}

func TestNewUsesTheWholeTextAndKeepsCause(t *testing.T) {
	err := New("EOF: while reading", io.EOF)
	if err.Error() != "EOF: while reading" || !errors.Is(err, io.EOF) {
		t.Fatalf("New = %q", err)
	}
}

type codeErr struct{ code int }

func (e *codeErr) Error() string { return "code" }

func TestWrapSupportsErrorsAs(t *testing.T) {
	var target *codeErr
	if !errors.As(Wrap("outer", &codeErr{code: 7}), &target) || target.code != 7 {
		t.Fatal("errors.As must reach the wrapped error")
	}
}
