package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/auth"
	"github.com/manishkumar/outreachcrm/internal/config"
	"github.com/manishkumar/outreachcrm/internal/models"
	"github.com/manishkumar/outreachcrm/internal/store"
	"github.com/manishkumar/outreachcrm/web"
)

func newUnsubServer(t *testing.T) (*Server, *store.Store, http.Handler) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.Config{EncryptionKey: "test-key", PublicBaseURL: "https://crm.example"}
	s, err := New(st, auth.New("session", false), nil, nil, cfg, nil, nil, nil, nil, nil, web.FS)
	if err != nil {
		t.Fatal(err)
	}
	return s, st, s.Routes()
}

func do(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestOneClickUnsubscribe(t *testing.T) {
	s, st, h := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("W")
	campID, _ := st.CreateCampaign(models.Campaign{Name: "c", WorkspaceID: ws, Status: "active"})
	_, _ = st.AddStep(models.SequenceStep{CampaignID: campID, StepOrder: 1, SubjectTemplate: "s", BodySpintax: "b"})
	leadID, _ := st.CreateLead(models.Lead{Name: "A", Email: "Asha@Example.com", WorkspaceID: ws})
	if err := st.EnrollLead(campID, leadID); err != nil {
		t.Fatal(err)
	}
	path := "/u/" + s.Unsub.Sign(ws, campID, "asha@example.com")

	// GET is public, shows a confirm button, and changes nothing.
	rec := do(h, http.MethodGet, path, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `method="post"`) {
		t.Fatalf("GET: %d %s", rec.Code, rec.Body.String())
	}
	if sup, _ := st.IsSuppressed("asha@example.com"); sup {
		t.Fatal("GET unsubscribed the address")
	}

	// RFC 8058 one-click POST, twice: idempotent.
	for i := 0; i < 2; i++ {
		rec = do(h, http.MethodPost, path, "List-Unsubscribe=One-Click")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "You've been unsubscribed") {
			t.Fatalf("POST %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if sup, _ := st.IsSuppressed("asha@example.com"); !sup {
		t.Fatal("address not suppressed")
	}
	if hist := st.GetRecipientHistory("asha@example.com"); hist.Unsubscribes < 1 {
		t.Fatalf("unsubscribe event not recorded: %+v", hist)
	}
	if n, _ := st.ClaimDueMessages(10, "t", 0); len(n) != 0 {
		t.Fatalf("queued message still due after unsubscribe: %d", len(n))
	}
	// Re-enrolment is refused for a suppressed address.
	if err := st.EnrollLead(campID, leadID); err == nil {
		t.Fatal("suppressed lead re-enrolled")
	}
}

func TestUnsubscribeRejectsBadTokens(t *testing.T) {
	s, _, h := newUnsubServer(t)
	good := s.Unsub.Sign(1, 1, "a@b.com")
	for _, tok := range []string{"nope", good[:len(good)-2] + "AA"} {
		for _, m := range []string{http.MethodGet, http.MethodPost} {
			if rec := do(h, m, "/u/"+tok, ""); rec.Code != http.StatusBadRequest {
				t.Fatalf("%s %s: %d", m, tok, rec.Code)
			}
		}
	}
}

// Links already sent in mail use the older lead-id token; they must keep working.
func TestLegacyUnsubscribeTokenStillWorks(t *testing.T) {
	s, st, h := newUnsubServer(t)
	leadID, _ := st.CreateLead(models.Lead{Name: "B", Email: "old@example.com", WorkspaceID: 1})
	rec := do(h, http.MethodPost, "/u/"+s.Auth.SignUnsubscribe(leadID, 9), "")
	if rec.Code != 200 {
		t.Fatalf("legacy POST: %d", rec.Code)
	}
	if sup, _ := st.IsSuppressed("old@example.com"); !sup {
		t.Fatal("legacy token did not suppress")
	}
}
