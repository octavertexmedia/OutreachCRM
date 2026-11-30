package handlers

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/models"
)

func TestParseReplyTo(t *testing.T) {
	for in, want := range map[string]string{"": "", " partners@revnext.in ": "partners@revnext.in"} {
		if got, err := parseReplyTo(in); err != nil || got != want {
			t.Fatalf("%q -> %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"not-an-email", "A <a@b.com>", "a@b.com, c@d.com", "a@b.com\r\nBcc: x@y.com"} {
		if _, err := parseReplyTo(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestNormalizePostalAddress(t *testing.T) {
	got := normalizePostalAddress("Octavertex Media Private Limited,\r\n184, 124 Devi Mandap\n\n Ranchi, Jharkhand 834003 ")
	want := "Octavertex Media Private Limited, 184, 124 Devi Mandap, Ranchi, Jharkhand 834003"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestSettingsEmailPageRendersComplianceFields(t *testing.T) {
	s, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("W")
	_ = st.SetWorkspacePostalAddress(ws, "184 Devi Mandap, Ranchi")
	rec := httptest.NewRecorder()
	s.render(rec, "settings_email.html", map[string]any{
		"Marketing":     models.MarketingSMTP{ReplyTo: "partners@revnext.in"},
		"AI":            models.WorkspaceAI{},
		"ESPProviders":  []string{"brevo"},
		"PostalAddress": st.WorkspacePostalAddress(ws),
		"PublicBaseURL": "https://crm.example",
	})
	body := rec.Body.String()
	for _, want := range []string{`name="reply_to"`, `value="partners@revnext.in"`, "184 Devi Mandap, Ranchi", "{{unsubscribe_url}}", `action="/settings/email/footer"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
}
