package bridges

import "testing"

func TestRegistrationRejectsRemoteDashboardAndBoundApplicationExpansion(t *testing.T) {
	valid := Registration{ID: "dsh-test", Name: "Test", Dashboard: &Dashboard{URL: "http://127.0.0.1:19311/apps/test", Capabilities: []string{"编辑", "编辑"}}}
	rows, err := Normalize([]Registration{valid}, "dsh-test")
	if err != nil || len(rows["dsh-test"].Dashboard.Capabilities) != 1 {
		t.Fatal("normalization", err)
	}
	if _, err := Normalize([]Registration{valid}, "another-app"); err == nil {
		t.Fatal("bound scope expanded")
	}
	if _, err := Normalize([]Registration{valid, valid}, ""); err == nil {
		t.Fatal("duplicate registration accepted")
	}
	for _, raw := range []string{"https://remote.invalid/app", "http://127.0.0.1:0/app", "http://user@127.0.0.1/app", "http://127.0.0.1/app\n"} {
		row := valid
		row.Dashboard = &Dashboard{URL: raw}
		if _, err := Normalize([]Registration{row}, ""); err == nil {
			t.Fatal("unsafe dashboard URL accepted", raw)
		}
	}
}
