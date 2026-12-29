package geminiweb

import "context"

type ctxSessionKey struct{}

func withSessionKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, ctxSessionKey{}, key)
}

func sessionKeyFromCtx(ctx context.Context) string {
	s, _ := ctx.Value(ctxSessionKey{}).(string)
	return s
}
