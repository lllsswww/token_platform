package routing

import "context"

type tenantCtxKey struct{}

func WithTenantID(ctx context.Context, tenantID int64) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, tenantCtxKey{}, tenantID)
}

func TenantID(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	id, _ := ctx.Value(tenantCtxKey{}).(int64)
	return id
}
