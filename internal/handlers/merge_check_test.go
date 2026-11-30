package handlers

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/models"
)

func TestCampaignPanelListsLeadsMissingMergeFields(t *testing.T) {
	s, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("Hotels")
	camp, _ := st.CreateCampaign(models.Campaign{Name: "Hotels claim", WorkspaceID: ws, Status: "draft"})
	_, _ = st.AddStep(models.SequenceStep{CampaignID: camp, StepOrder: 1,
		SubjectTemplate: "Claim {{company}} in {{city}}", BodySpintax: "Your listing: {{listing_url}}\nUnsubscribe: {{unsubscribe_url}}"})
	ok, _, err := st.UpsertImportedLead(models.Lead{Name: "A", Email: "ok@x.example", WorkspaceID: ws, City: "Goa",
		AttributesJSON: `{"listing_url":"https://l.example/a"}`})
	if err != nil {
		t.Fatal(err)
	}
	bad, _ := st.CreateLead(models.Lead{Name: "B", Email: "bad@x.example", WorkspaceID: ws})
	for _, id := range []int64{ok, bad} {
		if err := st.EnrollLead(camp, id); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/panel/campaigns/x", nil)
	req.SetPathValue("id", strconv.FormatInt(camp, 10))
	req = req.WithContext(withTestUser(req, ws))
	rec := httptest.NewRecorder()
	s.panelCampaign(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, "1 problem(s)") || !strings.Contains(body, "bad@x.example · step 1 · missing") ||
		!strings.Contains(body, "{{city}}, {{listing_url}}") {
		t.Fatalf("panel check wrong:\n%s", body)
	}
	if strings.Contains(body, "ok@x.example") {
		t.Fatal("complete lead listed as a problem")
	}
}
