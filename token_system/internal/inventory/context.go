package inventory

import "context"

type clusterKey struct{}

func WithCluster(ctx context.Context, ref string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, clusterKey{}, ref)
}

func ClusterFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	ref, _ := ctx.Value(clusterKey{}).(string)
	return ref
}
