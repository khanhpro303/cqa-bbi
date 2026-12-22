package agentsession

import (
	"context"
	"testing"
	"time"
)

// A setup that cannot be described never takes the server down with it, and
// one that was cut short is not kept (the writer has no database here).
func TestSetupTroubleStaysInTheBackground(t *testing.T) {
	stopped, cancel := context.WithCancel(context.Background())
	for name, source := range map[string]SetupSource{
		"panics":  func(context.Context, SetupRef) (string, error) { panic("bad template") },
		"cut off": func(context.Context, SetupRef) (string, error) { cancel(); return "một nửa", nil },
	} {
		called := false
		w := &writer{setupSource: func(ctx context.Context, ref SetupRef) (string, error) { called = true; return source(ctx, ref) }}
		w.keepSetup(stopped, setupJob{at: time.Now()})
		if !called {
			t.Errorf("%s: the source was not asked", name)
		}
	}
}
