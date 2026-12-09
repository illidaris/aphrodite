package contextex

import "context"

type serverCtxKey struct{}

func WithServerCtxKey(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, serverCtxKey{}, name)
}

func ServerFrmCtx(ctx context.Context) string {
	v := ctx.Value(serverCtxKey{})
	if v == nil {
		return ""
	}
	return v.(string)
}
