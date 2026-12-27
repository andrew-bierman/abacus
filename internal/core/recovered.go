package core

import "errors"

// ErrProviderPanic is what a read that panicked (a bug in a provider) becomes: that provider's own error, so
// one bad provider costs its area a line and never the process. The panic value may hold task text, so it is
// not in the message.
var ErrProviderPanic = errors.New("it failed unexpectedly (a bug); the other areas are not affected")

// Recovered runs f and turns a panic in it into ErrProviderPanic. Every goroutine that calls a provider needs
// it: a recover in the goroutine that started it does not cover it.
func Recovered(f func()) (err error) {
	defer func() {
		if recover() != nil {
			err = ErrProviderPanic
		}
	}()
	f()
	return nil
}

// recoveredRead is Recovered for a provider read that answers a body and an error.
func recoveredRead[B any](read func() (B, error)) (body B, err error) {
	if perr := Recovered(func() { body, err = read() }); perr != nil {
		var empty B
		return empty, perr
	}
	return body, err
}
