package collect

import "testing"

func TestClassifyInvestorTeamRole(t *testing.T) {
	cases := map[string]string{
		"General Partner":  "gp",
		"Managing Partner": "gp",
		"Partner":          "partner",
		"Principal":        "principal",
		"CEO":              "",
		"":                 "",
	}
	for in, want := range cases {
		if got := classifyInvestorTeamRole(in); got != want {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestPrioritizeInvestorTeamTitles(t *testing.T) {
	got := prioritizeInvestorTeamTitles([]string{"CEO", "Partner", "Analyst", "Principal"})
	if len(got) < 3 || classifyInvestorTeamRole(got[0]) == "" {
		t.Fatalf("investor roles should lead the list: %v", got)
	}
	// Partner/Principal/GP appear before CEO/Analyst.
	sawOther := false
	for _, tle := range got {
		role := classifyInvestorTeamRole(tle)
		if role == "" {
			sawOther = true
			continue
		}
		if sawOther {
			t.Fatalf("investor role %q appeared after non-investor titles: %v", tle, got)
		}
	}
}
