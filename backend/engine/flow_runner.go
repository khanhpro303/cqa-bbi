package engine

import "context"

// FlowRunner answers one chat turn in the shape of a Langflow run:
// *LangflowClient, or an agent runtime that answers without Langflow (see
// RunsWithoutLangflow).
type FlowRunner interface {
	RunFlowWithCustomerUsage(ctx context.Context, sessionID, zaloUserID, message, apiURL, apiKey, flowID, customerCode, permissionToken, agentToken, systemPrompt string) (LangflowResult, error)
}

// flowlessRunner is a FlowRunner that needs no Langflow flow.
type flowlessRunner interface {
	RunsWithoutLangflow() bool
}

// RunsWithoutLangflow reports whether r answers without Langflow (a native
// agent): it ignores the Langflow address, key and flow passed to it, so a
// turn's checks on the tenant's Langflow configuration do not apply to it.
// The token, permission and prompt checks still do.
func RunsWithoutLangflow(r FlowRunner) bool {
	f, ok := r.(flowlessRunner)
	return ok && f.RunsWithoutLangflow()
}
