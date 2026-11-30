package sequencing

import (
	"context"
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/mail"
	"github.com/manishkumar/outreachcrm/internal/models"
	"github.com/manishkumar/outreachcrm/internal/store"
	"github.com/manishkumar/outreachcrm/internal/unsub"
)

type recordingSender struct{ sent []mail.Outgoing }

func (r *recordingSender) Send(_ models.EmailAccount, _, _, _ string, m mail.Outgoing) error {
	r.sent = append(r.sent, m)
	return nil
}

// fixture: an active, always-in-window campaign with one lead enrolled and its
// first message scheduled.
func fixture(t *testing.T, email string) (*store.Store, int64, models.OutboundMessage) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ws, err := st.EnsureNamedWorkspace("Compliance Test")
	if err != nil {
		t.Fatal(err)
	}
	campID, err := st.CreateCampaign(models.Campaign{Name: "c", WorkspaceID: ws, Status: "active", DailySendLimit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddStep(models.SequenceStep{CampaignID: campID, StepOrder: 1,
		SubjectTemplate: "Hi {{name}}", BodySpintax: "{Hello|Hi} {{name}}, via {{source}}."}); err != nil {
		t.Fatal(err)
	}
	leadID, err := st.CreateLead(models.Lead{Name: "Asha", Email: email, WorkspaceID: ws, Source: "IATO directory"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.EnrollLead(campID, leadID); err != nil {
		t.Fatal(err)
	}
	msgs, err := st.ClaimDueMessages(10, "test", 0)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("claim: %v %d", err, len(msgs))
	}
	return st, ws, msgs[0]
}

// A suppressed address is never handed to the sender, even with a message
// already queued for it (e.g. suppressed by a bounce webhook after enrolment).
func TestSuppressedAddressIsNeverSent(t *testing.T) {
	st, ws, msg := fixture(t, "optout@example.com")
	if err := st.AddSuppressionWS(ws, "OptOut@Example.com", "unsubscribe"); err != nil {
		t.Fatal(err)
	}
	rec := &recordingSender{}
	w := &Worker{Store: st, Sender: rec, Unsub: unsub.NewSigner("k"), PublicBaseURL: "https://crm.example", MaxAttempts: 5}
	if err := w.process(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if len(rec.sent) != 0 {
		t.Fatalf("sent to a suppressed address: %+v", rec.sent)
	}
	got, err := st.GetOutboundMessage(msg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "dead" {
		t.Fatalf("status = %q, want dead", got.Status)
	}
}

func TestRenderAddsUnsubscribeFooterAndPostalAddress(t *testing.T) {
	st, ws, msg := fixture(t, "asha@example.com")
	const addr = "Octavertex Media Private Limited, Ranchi, Jharkhand 834003"
	if err := st.SetWorkspacePostalAddress(ws, addr); err != nil {
		t.Fatal(err)
	}
	signer := unsub.NewSigner("k")
	w := &Worker{Store: st, Unsub: signer, PublicBaseURL: "https://crm.example/"}
	camp, _ := st.GetCampaign(msg.CampaignID)
	lead, _ := st.GetLead(msg.LeadID)

	subj, body, u := w.render(camp, msg, lead, msg.Subject, msg.Body)
	if subj != "Hi Asha" {
		t.Fatalf("subject %q", subj)
	}
	if !strings.HasPrefix(u, "https://crm.example/u/") {
		t.Fatalf("unsubscribe url %q", u)
	}
	c, ok := signer.Verify(strings.TrimPrefix(u, "https://crm.example/u/"))
	if !ok || c.Email != "asha@example.com" || c.WorkspaceID != ws || c.CampaignID != msg.CampaignID {
		t.Fatalf("token claims %+v ok=%v", c, ok)
	}
	if !strings.Contains(body, "via IATO directory.") {
		t.Fatalf("source merge: %q", body)
	}
	if !strings.HasSuffix(body, "---\nUnsubscribe: "+u+"\n"+addr) {
		t.Fatalf("footer: %q", body)
	}

	// Placing {{unsubscribe_url}} in the body suppresses the extra footer link.
	_, body, u = w.render(camp, msg, lead, "s", "Opt out here: {{unsubscribe_url}}")
	if strings.Count(body, u) != 1 || !strings.HasSuffix(body, addr) {
		t.Fatalf("placed link: %q", body)
	}

	// No signer or base URL: no link, and process() refuses to send.
	w.Unsub = nil
	if _, _, u := w.render(camp, msg, lead, "s", "b"); u != "" {
		t.Fatalf("expected no url, got %q", u)
	}
}

func TestNoUnsubscribeLinkMeansNoSend(t *testing.T) {
	st, ws, msg := fixture(t, "asha@example.com")
	if _, err := st.CreateAccount(models.EmailAccount{WorkspaceID: ws, Email: "s@sender.example",
		SMTPHost: "localhost", SMTPPort: 25, DailyQuota: 10}); err != nil {
		t.Fatal(err)
	}
	rec := &recordingSender{}
	w := &Worker{Store: st, Sender: rec, PublicBaseURL: "", MaxAttempts: 5}
	if err := w.process(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if len(rec.sent) != 0 {
		t.Fatal("sent without an unsubscribe link")
	}
	got, _ := st.GetOutboundMessage(msg.ID)
	if !strings.Contains(got.LastError, "no unsubscribe link") {
		t.Fatalf("expected refusal for missing link, got status=%q err=%q", got.Status, got.LastError)
	}
}

func TestUnfilledMergeFieldIsNeverSent(t *testing.T) {
	st, ws, msg := fixture(t, "asha@example.com")
	if _, err := st.CreateAccount(models.EmailAccount{WorkspaceID: ws, Email: "s@sender.example",
		SMTPHost: "localhost", SMTPPort: 25, DailyQuota: 10}); err != nil {
		t.Fatal(err)
	}
	// The lead has no city and no listing_url attribute.
	msg.Body = "Your page {{listing_url}} in {{city}}."
	rec := &recordingSender{}
	w := &Worker{Store: st, Sender: rec, Unsub: unsub.NewSigner("k"), PublicBaseURL: "https://crm.example", MaxAttempts: 5}
	if err := w.process(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if len(rec.sent) != 0 {
		t.Fatalf("sent a half-filled email: %+v", rec.sent)
	}
	got, _ := st.GetOutboundMessage(msg.ID)
	if got.Status != "dead" || !strings.Contains(got.LastError, "unfilled merge field: {{listing_url}}, {{city}}") {
		t.Fatalf("status=%q err=%q", got.Status, got.LastError)
	}
}
