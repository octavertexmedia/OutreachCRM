package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/auth"
	"github.com/manishkumar/outreachcrm/internal/models"
)

func postForm(s *Server, h func(http.ResponseWriter, *http.Request), path string, vals url.Values, pv map[string]string, ws int64) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(vals.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range pv {
		req.SetPathValue(k, v)
	}
	req = req.WithContext(stepsTestUser(req, ws))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestCreateCampaignBlankOrDefault(t *testing.T) {
	s, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("W")
	postForm(s, s.campaignsPost, "/campaigns", url.Values{"name": {"Blank one"}, "start_with": {"blank"}}, nil, ws)
	postForm(s, s.campaignsPost, "/campaigns", url.Values{"name": {"Default one"}}, nil, ws)
	camps, _ := st.ListCampaigns(true, 0, ws)
	got := map[string]int{}
	for _, c := range camps {
		steps, _ := st.ListSteps(c.ID)
		got[c.Name] = len(steps)
	}
	if got["Blank one"] != 0 || got["Default one"] != 3 {
		t.Fatalf("steps per campaign: %v", got)
	}
}

func TestEditAndDeleteStepRoutes(t *testing.T) {
	s, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("W")
	camp, _ := st.CreateCampaign(models.Campaign{Name: "c", WorkspaceID: ws, Status: "draft"})
	for i := 1; i <= 2; i++ {
		_, _ = st.AddStep(models.SequenceStep{CampaignID: camp, StepOrder: i, SubjectTemplate: "s", BodySpintax: "b"})
	}
	id := strconv.FormatInt(camp, 10)

	rec := postForm(s, s.campaignEditStep, "/campaigns/"+id+"/steps/1",
		url.Values{"subject_template": {"Partnering with {{company}}"}, "body_spintax": {"Hi"}, "delay_days": {"0"}},
		map[string]string{"id": id, "order": "1"}, ws)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body.String())
	}
	if steps, _ := st.ListSteps(camp); steps[0].SubjectTemplate != "Partnering with {{company}}" {
		t.Fatalf("edit not saved: %+v", steps[0])
	}
	if rec := postForm(s, s.campaignEditStep, "/x", url.Values{"subject_template": {""}, "body_spintax": {"b"}},
		map[string]string{"id": id, "order": "1"}, ws); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty subject accepted: %d", rec.Code)
	}
	if rec := postForm(s, s.campaignDeleteStep, "/x", nil, map[string]string{"id": id, "order": "7"}, ws); rec.Code != http.StatusNotFound {
		t.Fatalf("missing step delete: %d", rec.Code)
	}
	if rec := postForm(s, s.campaignDeleteStep, "/x", nil, map[string]string{"id": id, "order": "2"}, ws); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", rec.Code)
	}
	if steps, _ := st.ListSteps(camp); len(steps) != 1 {
		t.Fatalf("steps after delete: %d", len(steps))
	}

	// Active campaigns are locked.
	_ = st.SetCampaignStatus(camp, "active")
	if rec := postForm(s, s.campaignDeleteStep, "/x", nil, map[string]string{"id": id, "order": "1"}, ws); rec.Code != http.StatusConflict {
		t.Fatalf("active delete: %d", rec.Code)
	}
	if rec := postForm(s, s.campaignEditStep, "/x", url.Values{"subject_template": {"x"}, "body_spintax": {"y"}},
		map[string]string{"id": id, "order": "1"}, ws); rec.Code != http.StatusConflict {
		t.Fatalf("active edit: %d", rec.Code)
	}
}

func stepsTestUser(r *http.Request, ws int64) context.Context {
	return auth.WithUser(r.Context(), models.SessionUser{ID: 1, Role: models.RoleAdmin, WorkspaceID: ws})
}

func TestCampaignsPageShowsStepEditorOnlyWhenEditable(t *testing.T) {
	s, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("W")
	draft, _ := st.CreateCampaign(models.Campaign{Name: "Draft", WorkspaceID: ws, Status: "draft"})
	_, _ = st.AddStep(models.SequenceStep{CampaignID: draft, StepOrder: 1, SubjectTemplate: "S", BodySpintax: "B"})
	render := func() string {
		req := httptest.NewRequest(http.MethodGet, "/campaigns", nil)
		req = req.WithContext(stepsTestUser(req, ws))
		rec := httptest.NewRecorder()
		s.campaignsGet(rec, req)
		return rec.Body.String()
	}
	body := render()
	for _, want := range []string{"Edit step 1", `/steps/1/delete`, `value="blank"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
	_ = st.SetCampaignStatus(draft, "active")
	if strings.Contains(render(), "Edit step 1") {
		t.Fatal("editor shown on an active campaign")
	}
}
