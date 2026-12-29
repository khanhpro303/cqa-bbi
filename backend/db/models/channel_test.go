package models

import "testing"

func TestStaffZalo(t *testing.T) {
	for metadata, want := range map[string]bool{
		"": false, "{}": false, `{"staff_account":true}`: true, `{"sync_scope":"group","staff_account":true}`: true,
		`{"staff_account":false}`: false, `{"staff_account":"true"}`: false, `{"note":"staff_account"}`: false, `{"staff_account":true`: false,
		// Go would read these into a struct field of that name.
		`{"Staff_Account":true,"note":"staff_account"}`: false, `{"staff_account":true,"\u017ftaff_account":false}`: true,
	} {
		if got := (Channel{Metadata: metadata}).StaffZalo(); got != want {
			t.Errorf("%s = %v, want %v", metadata, got, want)
		}
	}
}
