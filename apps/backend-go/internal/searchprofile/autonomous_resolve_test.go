package searchprofile

import (
	"context"
	"strings"
	"testing"
)

func TestResolveAutonomousDoesNotMergeSaaSKeywords(t *testing.T) {
	explicit := &SearchProfile{
		DiscoveryMode:    "autonomous",
		Objective:        ObjectiveCustomers,
		ConciseQuery:     "higher education universities India",
		TargetIndustries: []string{"Higher Education"},
		ICPCriteria: ICPCriteria{
			Keywords:   []string{"universities", "colleges"},
			EntityMode: EntityEducationalInstitution,
		},
	}
	got := Resolve(context.Background(), "higher education universities India", explicit, nil)
	if got == nil {
		t.Fatal("nil profile")
	}
	if !strings.EqualFold(got.DiscoveryMode, "autonomous") {
		t.Fatalf("DiscoveryMode=%q", got.DiscoveryMode)
	}
	joined := strings.ToLower(strings.Join(got.ICPCriteria.Keywords, " "))
	for _, bad := range []string{"solutions", "platform", "software", "enterprise", "services", "careers", "team", "company"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("autonomous Resolve must not import SaaS preset keyword %q; keywords=%v", bad, got.ICPCriteria.Keywords)
		}
	}
	if got.ProfileID == PresetIDB2BSaaS {
		t.Fatal("autonomous profile must not retain SaaS preset id")
	}
}

func TestResolveSmartAutonomousSkipsSectorKeywordInjection(t *testing.T) {
	explicit := &SearchProfile{
		DiscoveryMode:    "autonomous",
		Objective:        ObjectiveCustomers,
		ConciseQuery:     "private universities India",
		TargetIndustries: []string{"Higher Education"},
		ICPCriteria:      ICPCriteria{Keywords: []string{"universities"}},
	}
	got := ResolveSmart(context.Background(), "private universities India software platform solutions", explicit, nil)
	joined := strings.ToLower(strings.Join(got.ICPCriteria.Keywords, " "))
	for _, bad := range []string{"solutions", "platform", "software"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("autonomous ResolveSmart must not inject weak keyword %q; got %v", bad, got.ICPCriteria.Keywords)
		}
	}
}

func TestFilterWeakICPKeywords(t *testing.T) {
	in := []string{"universities", "solutions", "platform", "software", "enterprise", "services", "careers", "team", "company", "engineering colleges"}
	out := FilterWeakICPKeywords(in)
	joined := strings.ToLower(strings.Join(out, "|"))
	if !strings.Contains(joined, "universities") || !strings.Contains(joined, "engineering colleges") {
		t.Fatalf("must keep substantive keywords: %v", out)
	}
	for _, bad := range []string{"solutions", "platform", "software", "enterprise", "services", "careers", "team", "company"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("must drop %q from %v", bad, out)
		}
	}
}
