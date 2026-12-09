package mcp

import "context"

// ToolIdentity 是 MCP 工具调用方的身份（C13：此前工具 ctx 无用户信息，
// update_retrospective 的 UpdatedBy 与角色门禁无从谈起）。
type ToolIdentity struct {
	UserUUID string
	UserID   uint
	Role     string
}

type toolIdentityKey struct{}

// WithToolIdentity 把调用方身份注入 ctx（chat 与 HTTP 工具端点各注入一次）。
func WithToolIdentity(ctx context.Context, id ToolIdentity) context.Context {
	return context.WithValue(ctx, toolIdentityKey{}, id)
}

// ToolIdentityFrom 取出身份；未注入时 ok=false（工具必须拒绝写操作）。
func ToolIdentityFrom(ctx context.Context) (ToolIdentity, bool) {
	id, ok := ctx.Value(toolIdentityKey{}).(ToolIdentity)
	return id, ok && id.UserUUID != ""
}

// CanWriteReports 报告写权限：operator 及以上（viewer 只读）。
func (id ToolIdentity) CanWriteReports() bool {
	return id.Role == "admin" || id.Role == "operator"
}
