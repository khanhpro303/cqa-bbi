package agentsession

import (
	"context"
	"slices"
	"testing"
)

func TestSetupBelongsToItsAgent(t *testing.T) {
	var signed []string
	ctx := WithSetup(context.Background(), "a1", "kho", func(tools []string) string { signed = tools; return "bản 1" })
	if got := SetupFrom(ctx, "kho", []string{"a"}); got != "bản 1" || !slices.Equal(signed, []string{"a"}) {
		t.Errorf("setup = %q, signed %v", got, signed)
	}
	for name, got := range map[string]string{
		"another agent started under it": SetupFrom(ctx, "ke-toan", nil),
		"a run that names no agent":      SetupFrom(WithSetup(ctx, "a1", "", func([]string) string { return "x" }), "", nil),
		"a path that says no setup":      SetupFrom(context.Background(), "kho", nil),
	} {
		if got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}
