package handlers

import (
	"net/http"
	"testing"

	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db/models"
)

func TestSaveDeliveryGeographyRejectsIncompleteConfig(t *testing.T) {
	w, _ := agentsTestRequest(t, SaveDeliveryGeography, http.MethodPut, "", "tenant", "owner", cloudifyorders.DeliveryGeography{})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid geography returned %d, body %s", w.Code, w.Body.String())
	}
}

func TestDeliveryGeographySettingsMySQL(t *testing.T) {
	database := facebookOAuthTestDatabase(t)
	if err := database.AutoMigrate(&models.AppSetting{}, &models.ActivityLog{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "geography-company"
	w, initial := agentsTestRequest(t, GetDeliveryGeography, http.MethodGet, "", tenant, "owner", nil)
	if w.Code != http.StatusOK || len(initial["provinces"].([]any)) != 34 {
		t.Fatalf("default geography: %d %s", w.Code, w.Body.String())
	}
	geography := cloudifyorders.DefaultDeliveryGeography()
	geography.Zones[0].ExtraDays = 9
	w, _ = agentsTestRequest(t, SaveDeliveryGeography, http.MethodPut, "", tenant, "owner", geography)
	if w.Code != http.StatusOK {
		t.Fatalf("save geography: %d %s", w.Code, w.Body.String())
	}
	for _, tc := range []struct {
		tenant string
		want   int
	}{{tenant, 9}, {"another-tenant", 7}} {
		settings, err := cloudifyorders.LoadSettings(database, tc.tenant)
		if err != nil || len(settings.DeliveryGeography.Zones) != 4 || settings.DeliveryGeography.Zones[0].ExtraDays != tc.want {
			t.Fatalf("geography for %s = %+v, err = %v", tc.tenant, settings.DeliveryGeography, err)
		}
	}
}
