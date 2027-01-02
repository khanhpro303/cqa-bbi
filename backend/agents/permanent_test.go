package agents

import (
	"errors"
	"fmt"
	"testing"
)

func TestStaysFailed(t *testing.T) {
	const busy, refused, empty = "openai/gpt-5.4: openai api error 503: overloaded", "9router/a: openai api error 401: x",
		`gemini/b: gemini api error: Error 429 {"error":{"code":"insufficient_quota"}}`
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"none":                       {nil, false},
		"no key":                     {fmt.Errorf("%w: API key not configured", ErrPermanent), true},
		"bad request":                {fmt.Errorf("%w: openai api error 400: x", ErrPermanent), true},
		"account without credit":     {errors.New(empty), true},
		"busy":                       {errors.New(busy), false},
		"busy, backup refused":       {fmt.Errorf("%w: %s\n%s", ErrPermanent, busy, refused), false},
		"all models need somebody":   {fmt.Errorf("%w: %s\n%s", ErrPermanent, refused, empty), true},
		"one model named, no backup": {fmt.Errorf("%w: openai/a: openai api error 422: x", ErrPermanent), true},
	} {
		if got := StaysFailed(tc.err); got != tc.want {
			t.Errorf("%s: StaysFailed = %v", name, got)
		}
	}
}
