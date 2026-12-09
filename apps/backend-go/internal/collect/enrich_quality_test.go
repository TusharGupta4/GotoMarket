package collect

import "testing"

func TestIsReceptionOrPitchInbox(t *testing.T) {
	for _, e := range []string{"info@fund.vc", "pitch@fund.vc", "contact@acme.com", "hello@acme.com"} {
		if !isReceptionOrPitchInbox(e) {
			t.Fatalf("%s should be reception/pitch", e)
		}
	}
	if isReceptionOrPitchInbox("jane.partner@fund.vc") {
		t.Fatal("person email must not be reception")
	}
}

func TestPortfolioFounderMismatch(t *testing.T) {
	if !isPortfolioFounderMismatch("jane doe founder & ceo at widgetai", "Founder") {
		t.Fatal("portfolio founder without investment role must mismatch")
	}
	if isPortfolioFounderMismatch("jane doe partner at learn capital ventures", "Partner") {
		t.Fatal("fund partner must not mismatch")
	}
}

func TestClassifyInvestorTeamRoleRejectsEmpty(t *testing.T) {
	if classifyInvestorTeamRole("Founder & CEO") != "" {
		t.Fatal("founder/CEO is not an investment role")
	}
	if classifyInvestorTeamRole("Managing Partner") != "gp" {
		t.Fatal("managing partner should be gp")
	}
}
