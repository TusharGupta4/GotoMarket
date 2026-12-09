package leadweb

import (
	"slices"
	"testing"
)

func TestIsPlausibleEmailRejectsPhase0FalsePositives(t *testing.T) {
	reject := []string{
		"examplePublicKey@o0.ingest.sentry.io", // Phase 0: Sentry DSN on Postmark/docs
		"a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4@o12345.ingest.us.sentry.io",
		"my-project-name@2.3.12", // Phase 0: npm/semver string with numeric TLD
		"pkg@1.0.0",
		"icon@2x.png",
		"logo@3x.svg",
		"user@example.com",
		"sales@domain.com",
		"contact@wixpress.com",
		"bad,email@acme.com",
		"",
		"not-an-email",
	}
	for _, e := range reject {
		if IsPlausibleEmail(e) {
			t.Errorf("IsPlausibleEmail(%q) = true, want false", e)
		}
	}

	accept := []string{
		"support@postmarkapp.com",
		"hello@linear.app",
		"sales@cloudflare.com",
		"first.last+tag@mail.sub.acme.co.uk",
		"ceo@acme.in",
	}
	for _, e := range accept {
		if !IsPlausibleEmail(e) {
			t.Errorf("IsPlausibleEmail(%q) = false, want true", e)
		}
	}
}

func TestIsPlausiblePhoneRejectsPhase0FalsePositives(t *testing.T) {
	reject := []string{
		"0000-000000",  // Phase 0: Postmark placeholder
		"0000000000",   // all zeros
		"111-111-1111", // low entropy repeating
		"1234567890",   // sequential
		"9876543210",   // reverse sequential
		"1495738492",   // Phase 0: Cloudflare tracking ID / Unix timestamp
		"1700000000",   // Unix timestamp
		"2026-12-01",   // ISO date
		"192.168.1.1",  // IP address
		"12345",        // too short
	}
	for _, p := range reject {
		if IsPlausiblePhone(p) {
			t.Errorf("IsPlausiblePhone(%q) = true, want false", p)
		}
	}

	accept := []string{
		"+1 (888) 993-5273",
		"+91 98111 22233",
		"1800-123-4567",
		"9876501234",
		"022-26541234",
	}
	for _, p := range accept {
		if !IsPlausiblePhone(p) {
			t.Errorf("IsPlausiblePhone(%q) = false, want true", p)
		}
	}
}

func TestScanSiteRejectsPhase0FalsePositivesAndPrefersCompanyLinkedIn(t *testing.T) {
	html := `<html><head><meta name="description" content="Postmark transactional email"></head><body>
		<p>Sentry DSN: examplePublicKey@o0.ingest.sentry.io</p>
		<p>Package: my-project-name@2.3.12</p>
		<p>Dummy phone: 0000-000000 and tracking id 1495738492</p>
		<a href="mailto:support@postmarkapp.com">Support</a>
		<a href="tel:0000-000000">Fake</a>
		<a href="tel:+1-888-993-5273">Real</a>
		<a href="https://www.linkedin.com/company/postmark">Company LI</a>
		<a href="https://www.linkedin.com/in/founder-profile">Personal LI</a>
		<a href="https://twitter.com/postmarkapp">Twitter</a>
	</body></html>`

	got := ScanSite("https://postmarkapp.com", func(u string) (string, bool) {
		return html, u == "https://postmarkapp.com"
	})
	if !slices.Equal(got.Emails, []string{"support@postmarkapp.com"}) {
		t.Errorf("emails = %q, want [support@postmarkapp.com]", got.Emails)
	}
	if !slices.Equal(got.Phones, []string{"+1-888-993-5273"}) {
		t.Errorf("phones = %q, want [+1-888-993-5273]", got.Phones)
	}
	if got.Social.LinkedIn != "https://www.linkedin.com/company/postmark" {
		t.Errorf("linkedin = %q, want company profile", got.Social.LinkedIn)
	}
}
