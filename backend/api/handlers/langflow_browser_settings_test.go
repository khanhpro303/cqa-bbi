package handlers

import "testing"

func TestLangflowEndpointNeedsNewKey(t *testing.T) {
	masked := "••••••••"
	fresh := "tenant-key"
	for _, tc := range []struct {
		name                   string
		stored, fallback, next string
		key                    *string
		want                   bool
	}{
		{"same normalized endpoint", "https://langflow.example.com/", "", "https://langflow.example.com", &masked, false},
		{"clear tenant endpoint", "https://tenant.example.com", "https://shared.example.com", "", nil, false},
		{"changed endpoint with masked key", "https://old.example.com", "", "https://new.example.com", &masked, true},
		{"changed fallback endpoint without key", "", "https://shared.example.com/", "https://tenant.example.com", nil, true},
		{"changed endpoint with fresh key", "https://old.example.com", "", "https://new.example.com/", &fresh, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := langflowEndpointNeedsNewKey(tc.stored, tc.fallback, tc.next, tc.key); got != tc.want {
				t.Fatalf("needs key = %v, want %v", got, tc.want)
			}
		})
	}
}
