package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCampaignSendReadsOnlyTheTenantsOwnImages(t *testing.T) {
	const name = "0b0c7c3e-8d6b-4c55-9d1f-6f9f6d3a1a01"
	previous := campaignFilesBase
	campaignFilesBase = t.TempDir()
	t.Cleanup(func() { campaignFilesBase = previous })
	for rel, want := range map[string]bool{
		"tenant/campaigns/" + name + ".jpg":              true,
		"tenant/campaigns/" + name + ".webp":             true,
		"other/campaigns/" + name + ".jpg":               false,
		"tenant/conversation/" + name + ".jpg":           false,
		"tenant/campaigns/" + name + ".pdf":              false,
		"tenant/campaigns/photo.jpg":                     false,
		"tenant/campaigns/../conversation/photo.jpg":     false,
		"/tenant/campaigns/" + name + ".jpg":             false,
		"other/../tenant/campaigns/" + name + ".jpg":     false,
		"tenant/campaigns/" + name + ".jpg/../photo.jpg": false,
		"flash-sale.jpg":                                 false,
	} {
		if got := ValidCampaignImage("tenant", rel); got != want {
			t.Errorf("ValidCampaignImage(%q) = %t", rel, got)
		}
		if want {
			continue
		}
		full := filepath.Join(campaignFilesBase, filepath.Clean("/"+rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("private"), 0o644); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
		// The file exists, but nothing reaches Zalo: the nil adapter would panic.
		if ids := uploadCampaignImages(t.Context(), nil, "tenant", []string{rel}); len(ids) != 0 {
			t.Errorf("%q was uploaded", rel)
		}
	}
}
