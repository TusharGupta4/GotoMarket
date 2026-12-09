package identity

import "context"

// ContextWithWorkspace returns ctx carrying wc as the resolved workspace, exactly as the Workspace middleware
// does. It lets handlers be exercised directly (without the identity plane) in tests and embedders.
func ContextWithWorkspace(ctx context.Context, wc WorkspaceCtx) context.Context {
	return context.WithValue(ctx, wsKey{}, wc)
}
