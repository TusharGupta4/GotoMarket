package leadweb

import (
	"strings"
	"testing"
)

func TestVerifyWebsiteIdentityRejectsBodyOnlyMention(t *testing.T) {
	id := PageIdentity{
		Title: "Education Directory — Find Colleges",
		PlainText: "Apex Institute is a leading college listed among many universities and institutes in the region. " +
			stringsRepeat("other college names ", 20),
	}
	ok, reason := VerifyWebsiteIdentity("Apex Institute", "https://listings.example/colleges/apex", id, nil, nil)
	if ok {
		t.Fatalf("body-only/listing page must not verify as official website; reason=%s", reason)
	}
	if reason != "website_listing_or_directory_page" && reason != "website_body_only_mention" && reason != "website_directory_or_article_page" {
		// Accept listing heuristics or body-only rejection.
		t.Logf("rejected with reason=%s (acceptable)", reason)
	}
}

func TestVerifyWebsiteIdentityAcceptsHeadMatch(t *testing.T) {
	id := PageIdentity{
		Title:     "Apex Institute of Technology",
		OrgName:   "Apex Institute of Technology",
		H1:        "Welcome to Apex Institute",
		PlainText: "About us\nApex Institute of Technology is a higher education institution.",
	}
	ok, reason := VerifyWebsiteIdentity("Apex Institute", "https://apexinstitute.example", id, nil, nil)
	if !ok {
		t.Fatalf("official site with head/org identity must verify; reason=%s", reason)
	}
}

func TestAssessWebsiteIdentityDirectoryNotCanonical(t *testing.T) {
	id := PageIdentity{
		Title:     "Apex Institute - College Details",
		PlainText: "Apex Institute admissions ranking compare colleges",
	}
	a := AssessWebsiteIdentity("Apex Institute", "https://educationdunia.com/college/apex-institute", id, nil, nil)
	if a.WebsiteVerified || a.OK {
		t.Fatal("directory host must not become canonical official website")
	}
	if a.ListingDomain == "" && !a.DirectoryOnly {
		t.Fatalf("expected listing/directory assessment, got %+v", a)
	}
}

func TestEducationDuniaIsPlatformDomain(t *testing.T) {
	if !IsPlatformOrDirectoryDomain("https://www.educationdunia.com/college/x") {
		t.Fatal("educationdunia.com must be treated as directory/platform")
	}
}

func TestAboutContactFocusRequiresCue(t *testing.T) {
	// Listing-style body without About/Contact must not contribute strong identity text.
	body := "Apex Institute is listed among the top colleges. Admissions ranking fees compare colleges nearby. " +
		stringsRepeat("other college names ", 30)
	if got := aboutContactFocus(body); got != "" {
		snip := got
		if len(snip) > 80 {
			snip = snip[:80]
		}
		t.Fatalf("without About/Contact cue aboutContactFocus must be empty, got %q", snip)
	}
	withCue := "Welcome\n\nAbout Us\nApex Institute of Technology is a higher education institution founded in 1998."
	got := aboutContactFocus(withCue)
	if got == "" || !strings.Contains(strings.ToLower(got), "apex institute") {
		t.Fatalf("About cue must return focused window, got %q", got)
	}
}

func TestVerifyRejectsListingPageWithoutHeadIdentity(t *testing.T) {
	// Non-blocklisted listing host with org name only in early body (no About/Contact, no head match)
	// must not verify as canonical website.
	id := PageIdentity{
		Title:       "College Search Results",
		Description: "Find Apex Institute and other colleges",
		PlainText: "Apex Institute appears in our college directory. Compare fees rankings admissions. " +
			stringsRepeat("listed college ", 40),
	}
	ok, reason := VerifyWebsiteIdentity("Apex Institute", "https://collegesearch.example/results/apex", id, nil, nil)
	if ok {
		t.Fatalf("listing-style page without official head identity must not verify; reason=%s", reason)
	}
}

func TestAssessMissingWebsiteNotDirectoryOnly(t *testing.T) {
	a := AssessWebsiteIdentity("Apex Institute", "", PageIdentity{}, nil, nil)
	if a.DirectoryOnly {
		t.Fatal("missing website must not set directory_only")
	}
	if a.Reason != "missing_website" {
		t.Fatalf("reason=%s", a.Reason)
	}
}

func TestAssessBodyOnlyMentionNotDirectoryOnly(t *testing.T) {
	id := PageIdentity{
		Title:     "Regional News Daily",
		PlainText: "Yesterday Apex Institute announced a new campus wing. " + stringsRepeat("local news ", 40),
	}
	a := AssessWebsiteIdentity("Apex Institute", "https://regionalnews.example/story/123", id, nil, nil)
	if a.WebsiteVerified {
		t.Fatal("body-only mention must not verify")
	}
	if a.DirectoryOnly {
		t.Fatal("body-only verification failure must not set directory_only")
	}
}

func stringsRepeat(s string, n int) string {
	out := ""
	for i := 0; i < n; i++ {
		out += s
	}
	return out
}
