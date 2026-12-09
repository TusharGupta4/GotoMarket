package collect

import (
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/searchprofile"
)

func TestExtractInstitutionalContactsRoleMailboxAndOfficer(t *testing.T) {
	html := `
<html><body>
<p>Controller of Examinations: Dr. Anita Sharma, email coe@uni.ac.in</p>
<p>Office of the Registrar — registrar@uni.ac.in</p>
<p>Prof. Ravi Kumar, Dean of Academics</p>
<p>Dr. Anita Sharma, Controller of Examinations</p>
<a href="/circulars/exam-notice.pdf">Exam circular</a>
</body></html>`
	got := ExtractInstitutionalContacts(html, "https://uni.ac.in/examination")
	if len(got) < 2 {
		t.Fatalf("expected contacts, got %+v", got)
	}
	var hasCOE, hasRegistrar, hasDean bool
	for _, c := range got {
		if strings.Contains(strings.ToLower(c.Email), "coe@") {
			hasCOE = true
			if c.Persona != "Controller of Examinations" {
				t.Fatalf("coe persona=%q", c.Persona)
			}
			if c.SourceURL == "" || c.Quote == "" {
				t.Fatal("missing provenance")
			}
		}
		if strings.Contains(strings.ToLower(c.Email), "registrar@") {
			hasRegistrar = true
		}
		if strings.Contains(strings.ToLower(c.Title), "dean") {
			hasDean = true
		}
	}
	if !hasCOE || !hasRegistrar {
		t.Fatalf("missing role mailboxes: %+v", got)
	}
	if !hasDean {
		t.Fatalf("missing named dean: %+v", got)
	}
}

func TestApplyInstitutionalContactsSetsRoleMailboxWithoutPersonalEmail(t *testing.T) {
	l := &Lead{Company: "State University", Website: "https://uni.ac.in"}
	ApplyInstitutionalContacts(l, []InstitutionalContact{{
		Email: "registrar@uni.ac.in", Title: "Registrar", Persona: "Registrar",
		SourceURL: "https://uni.ac.in/registrar", Quote: "registrar@uni.ac.in",
	}})
	if l.Email != "registrar@uni.ac.in" {
		t.Fatalf("email=%q", l.Email)
	}
	if l.EmailProvider != "official_website" || l.EmailConfidence != "website_verified" {
		t.Fatalf("provider/confidence=%s/%s", l.EmailProvider, l.EmailConfidence)
	}
	if l.DecisionMakers != "" {
		t.Fatal("role mailbox alone must not stamp decision_makers (blocks person enrichment)")
	}
	if l.ContactTitle != "Registrar" {
		t.Fatalf("expected role title, got %q", l.ContactTitle)
	}
}

func TestPrioritizeInstitutionalTitles(t *testing.T) {
	got := prioritizeInstitutionalTitles([]string{"CEO", "Registrar"})
	if got[0] != "Controller of Examinations" {
		t.Fatalf("expected CoE first, got %v", got)
	}
	joined := strings.Join(got, ",")
	if !strings.Contains(joined, "Registrar") {
		t.Fatalf("registrar dropped: %v", got)
	}
}

func TestEducationalEntityUsesInstitutionalTitlePriority(t *testing.T) {
	p := searchprofile.PresetEducationICloudEMS()
	if p.EffectiveEntityMode() != searchprofile.EntityEducationalInstitution {
		t.Fatalf("mode=%s", p.EffectiveEntityMode())
	}
	titles := prioritizeInstitutionalTitles(p.DecisionMakerTitles)
	if len(titles) == 0 || titles[0] != "Controller of Examinations" {
		t.Fatalf("titles=%v", titles)
	}
}
