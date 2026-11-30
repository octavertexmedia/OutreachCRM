package store

import (
	"testing"

	"github.com/manishkumar/outreachcrm/internal/models"
)

func TestComplianceFieldsRoundTrip(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ws, _ := st.EnsureNamedWorkspace("W")

	if err := st.UpsertMarketingSMTP(models.MarketingSMTP{WorkspaceID: ws, Provider: "brevo", FromEmail: "hello@vertexcrm.in",
		ReplyTo: "partners@revnext.in", APIKeyEnc: "x", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	m, err := st.GetMarketingSMTP(ws)
	if err != nil || m.ReplyTo != "partners@revnext.in" || m.AsAccount().ReplyTo != "partners@revnext.in" {
		t.Fatalf("marketing reply_to: %q err=%v", m.ReplyTo, err)
	}

	id, err := st.CreateAccount(models.EmailAccount{WorkspaceID: ws, Email: "a@x.com", ReplyTo: "r@x.com"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.GetAccount(id)
	if err != nil || a.ReplyTo != "r@x.com" {
		t.Fatalf("account reply_to: %q err=%v", a.ReplyTo, err)
	}

	if got := st.WorkspacePostalAddress(ws); got != "" {
		t.Fatalf("default postal address %q", got)
	}
	_ = st.SetWorkspacePostalAddress(ws, "184 Devi Mandap, Ranchi 834003")
	if got := st.WorkspacePostalAddress(ws); got != "184 Devi Mandap, Ranchi 834003" {
		t.Fatalf("postal address %q", got)
	}
}
