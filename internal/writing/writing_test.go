package writing

import (
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/models"
)

func TestPersonalizeLead_MergesCompanyWebsite(t *testing.T) {
	subj, body := PersonalizeLead(
		"{{company}} catalogue → quote flow",
		"Hi {{name}}, looked at {{website}} ({{title}}).",
		models.Lead{
			Name: "Suresh Patil", Company: "PackRight", Website: "https://packright.example.com", Title: "Owner",
		},
	)
	if subj != "PackRight catalogue → quote flow" {
		t.Fatalf("subject: %q", subj)
	}
	if !strings.Contains(body, "Hi Suresh Patil") || !strings.Contains(body, "https://packright.example.com") || !strings.Contains(body, "Owner") {
		t.Fatalf("body: %q", body)
	}
}

func TestPersonalizeLead_Fallbacks(t *testing.T) {
	subj, body := PersonalizeLead("{{company}} · {{website}}", "Hi {{name}}", models.Lead{})
	if subj != "there · your site" {
		t.Fatalf("subject: %q", subj)
	}
	if body != "Hi there" {
		t.Fatalf("body: %q", body)
	}
}

func TestPersonalizeLeadVars_SourceAndUnsubscribe(t *testing.T) {
	const u = "https://crm.example/u/abc.def"
	_, body := PersonalizeLeadVars("x",
		"{Hi|Hello} {{name}}, found you via {{source}}.\nOpt out: {{unsubscribe_url}}",
		models.Lead{Name: "Asha", Source: "IATO directory"},
		map[string]string{"unsubscribe_url": u})
	if !strings.Contains(body, "found you via IATO directory.") {
		t.Fatalf("source not merged: %q", body)
	}
	if !strings.Contains(body, "Opt out: "+u) {
		t.Fatalf("unsubscribe_url not merged: %q", body)
	}
	if strings.Contains(body, "{") {
		t.Fatalf("unexpanded braces: %q", body)
	}
}

func TestPersonalizeLead_ValuesNotReadAsSpintax(t *testing.T) {
	_, body := PersonalizeLead("x", "Hi {{company}}", models.Lead{Name: "A", Company: "Tours {North|South}"})
	if body != "Hi Tours {North|South}" {
		t.Fatalf("lead value was spun: %q", body)
	}
}

func TestAppendComplianceFooter(t *testing.T) {
	const u = "https://crm.example/u/t"
	const addr = "Octavertex Media Private Limited, Ranchi, Jharkhand 834003"
	got := AppendComplianceFooter("Hello\n", u, addr)
	want := "Hello\n\n---\nUnsubscribe: " + u + "\n" + addr
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	// Link already placed by {{unsubscribe_url}}: no second link, address still added.
	got = AppendComplianceFooter("Hello. Opt out: "+u, u, addr)
	if strings.Count(got, u) != 1 || !strings.HasSuffix(got, addr) {
		t.Fatalf("got %q", got)
	}
	if AppendComplianceFooter("Hello", "", "") != "Hello" {
		t.Fatal("footer added with nothing to add")
	}
}

// The approved RevNext batch-01 body: both merge fields must survive spintax
// and personalisation exactly.
func TestRevNextBodyMergeFieldsSurvive(t *testing.T) {
	const u = "https://outreach.vertexcrm.in/u/abc.def"
	body := "I found {{company}} through the {{source}} member list.\n\nUnsubscribe: {{unsubscribe_url}}"
	for i := 0; i < 20; i++ {
		_, got := PersonalizeLeadVars("s", body,
			models.Lead{Name: "Ravi", Company: "Example Holidays", Source: "IATO"},
			map[string]string{"unsubscribe_url": u})
		want := "I found Example Holidays through the IATO member list.\n\nUnsubscribe: " + u
		if got != want {
			t.Fatalf("got %q\nwant %q", got, want)
		}
		if AppendComplianceFooter(got, u, "") != got {
			t.Fatal("footer duplicated the unsubscribe link")
		}
	}
}
