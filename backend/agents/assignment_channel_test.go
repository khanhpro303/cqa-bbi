package agents

import "testing"

func TestNormalizeAssignmentChannelOnlyAppliesToSalesAgents(t *testing.T) {
	ordinary, err := Normalize(Agent{
		Key: "ordinary", Name: "Ordinary", Audience: AudienceCustomer,
		Options: Options{AssignmentChannelID: " personal-channel "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ordinary.Options.AssignmentChannelID != "" {
		t.Fatalf("ordinary agent kept assignment channel: %q", ordinary.Options.AssignmentChannelID)
	}

	sales, err := Normalize(Agent{
		Key: "sales", Name: "Sales", Kind: KindSales,
		Options: Options{AssignmentChannelID: " personal-channel "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sales.Options.AssignmentChannelID != "personal-channel" {
		t.Fatalf("sales assignment channel = %q", sales.Options.AssignmentChannelID)
	}
}
