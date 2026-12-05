// Package checkpoint carries the current checkpoint ID (the session line of the
// user message that started the turn) through a context.Context.
package checkpoint

import "context"

type key struct{}

// WithID returns a context that carries checkpoint id.
func WithID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, key{}, id)
}

// ID returns the checkpoint ID in ctx, or "" if there is none.
func ID(ctx context.Context) string {
	id, _ := ctx.Value(key{}).(string)
	return id
}
