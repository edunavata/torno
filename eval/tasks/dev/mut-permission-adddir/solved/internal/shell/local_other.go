//go:build !unix

package shell

import (
	"context"
	"errors"
)

// Run is not supported off Unix; a sandboxed or native implementation goes here.
func (Local) Run(context.Context, Cmd) (Result, error) {
	return Result{}, errors.New("shell not supported on this OS")
}
