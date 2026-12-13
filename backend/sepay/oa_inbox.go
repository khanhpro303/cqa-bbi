package sepay

import "context"

type oaInboxKey struct{}

type oaInboxSender struct {
	tenantID, channelID, senderID string
}

// WithVerifiedOAInbox is for a native turn assembled by the trusted OA
// collection worker. It grants no additional access to the ERP MCP server.
func WithVerifiedOAInbox(ctx context.Context, tenantID, channelID, senderID string) context.Context {
	return context.WithValue(ctx, oaInboxKey{}, oaInboxSender{tenantID, channelID, senderID})
}

func VerifiedOAInbox(ctx context.Context, tenantID, channelID, senderID string) bool {
	sender, ok := ctx.Value(oaInboxKey{}).(oaInboxSender)
	return ok && sender == (oaInboxSender{tenantID, channelID, senderID})
}
