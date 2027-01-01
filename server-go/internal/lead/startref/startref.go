// Package startref lets the owner of a native launch reserve its conversation
// before the first turn. The callback travels only within this process.
package startref

import "context"

type key struct{}

// WithReservation sets the check for the new conversation in this launch.
func WithReservation(ctx context.Context, reserve func(string) error) context.Context {
	return context.WithValue(ctx, key{}, reserve)
}

// Reserve runs outside the host's locks. An ordinary launch has no check.
func Reserve(ctx context.Context, ref string) error {
	if reserve, _ := ctx.Value(key{}).(func(string) error); reserve != nil {
		return reserve(ref)
	}
	return nil
}
