package handlers

import (
	"bytes"
	"context"
	"encoding/csv"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/auth"
	"github.com/manishkumar/outreachcrm/internal/models"
)

const revnextHeader = "name,email,company,title,website,phone,mobile,source,notes,address,city,state,pin,country,region,category,packages,gstin,mot_approval,site_confidence,contact_page,listed_in,listing_read_on,contact_read_on,batch,enrichment_status"

func TestTemplateHeaderIsTheRevNextHeader(t *testing.T) {
	if strings.Join(CSVTemplateHeader, ",") != revnextHeader {
		t.Fatalf("template header drifted:\n%s", strings.Join(CSVTemplateHeader, ","))
	}
	if len(csvTemplateExample) != len(CSVTemplateHeader) {
		t.Fatalf("example row has %d cells, header %d", len(csvTemplateExample), len(CSVTemplateHeader))
	}
}

func TestHeaderAliases(t *testing.T) {
	cases := map[string]string{
		"Phone_Office": "phone", " State Name ": "state", "source_url": "contact_page",
		"Contact Source URL": "contact_page", "package_types": "packages", "PIN Code": "pin",
		"\ufeffName": "name", "E-Mail": "email", "GST No": "gstin", "mobile": "mobile",
		"batch": "batch", "Some Custom Field": "some_custom_field",
	}
	for in, want := range cases {
		if got := canonicalHeader(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	if !looksLikeCSVHeader([]string{"Operator Name", "Email ID"}) {
		t.Error("alias-only header not detected")
	}
	if looksLikeCSVHeader([]string{"Asha", "asha@example.com", "https://x.example", "123"}) {
		t.Error("data row detected as header")
	}
}

func csvBody(rows ...[]string) string {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.WriteAll(rows)
	return b.String()
}

func TestImportFullRevNextRow(t *testing.T) {
	_, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("RevNext")
	extraHeader := append(append([]string{}, CSVTemplateHeader...), "Facebook Page")
	row := append(append([]string{}, csvTemplateExample...), "fb.example/tours")
	row[0] = "" // blank name → falls back to company
	c, err := importLeadsCSV(st, strings.NewReader(csvBody(extraHeader, row)), 1, ws)
	if err != nil || c.created != 1 || c.updated != 0 || c.skipped != 0 {
		t.Fatalf("counts %+v err %v", c, err)
	}
	l, err := st.FindLeadByEmailInWorkspace("asha@example-tours.example", ws)
	if err != nil {
		t.Fatal(err)
	}
	if l.Name != "Example Backwaters Tours" {
		t.Errorf("name fallback: %q", l.Name)
	}
	checks := map[string][2]string{
		"mobile": {l.Mobile, "+91 90000 00000"}, "city": {l.City, "Kochi"}, "state": {l.State, "Kerala"},
		"pin": {l.Pin, "682001"}, "country": {l.Country, "IN"}, "region": {l.Region, "South"},
		"category": {l.Category, "tour_operator"}, "packages": {l.Packages, "houseboat; ayurveda; honeymoon"},
		"gstin": {l.GSTIN, "32AAAAA0000A1Z5"}, "mot": {l.MOTApproval, "yes"}, "conf": {l.SiteConfidence, "high"},
		"contact_page": {l.ContactPage, "https://example-tours.example/contact"}, "listed_in": {l.ListedIn, "IATO"},
		"listing_read_on": {l.ListingReadOn, "2026-11-01"}, "contact_read_on": {l.ContactReadOn, "2026-11-02"},
		"batch": {l.Batch, "batch-01"}, "enrichment": {l.EnrichmentStatus, "done"}, "source": {l.Source, "IATO directory"},
		"notes": {l.Notes, "Houseboat specialist"},
	}
	for k, v := range checks {
		if v[0] != v[1] {
			t.Errorf("%s = %q, want %q", k, v[0], v[1])
		}
	}
	if l.Attributes()["facebook_page"] != "fb.example/tours" {
		t.Errorf("unknown header not kept in attributes: %q", l.AttributesJSON)
	}
}

func TestImportUpsertDedupesPerWorkspace(t *testing.T) {
	_, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("RevNext")
	first := csvBody([]string{"email", "company", "city", "notes", "extra_a"},
		[]string{"Ops@Tours.example", "Tours Co", "Kochi", "first", "1"})
	if c, _ := importLeadsCSV(st, strings.NewReader(first), 1, ws); c.created != 1 {
		t.Fatalf("first import %+v", c)
	}
	second := csvBody([]string{"email", "company", "state", "notes", "extra_b"},
		[]string{"ops@tours.example", "", "Kerala", "second", "2"},
		[]string{"", "No Email Co", "", "", ""},
		[]string{"not-an-email", "Bad", "", "", ""})
	c, _ := importLeadsCSV(st, strings.NewReader(second), 1, ws)
	if c.created != 0 || c.updated != 1 || c.skipped != 2 {
		t.Fatalf("second import %+v", c)
	}
	leads, _ := st.ListLeadsFiltered(true, 0, ws, models.LeadFilter{})
	if len(leads) != 1 {
		t.Fatalf("expected 1 lead after re-import, got %d", len(leads))
	}
	l := leads[0]
	if l.Company != "Tours Co" || l.City != "Kochi" || l.State != "Kerala" || l.Notes != "second" {
		t.Fatalf("merge wrong: company=%q city=%q state=%q notes=%q", l.Company, l.City, l.State, l.Notes)
	}
	a := l.Attributes()
	if a["extra_a"] != "1" || a["extra_b"] != "2" {
		t.Fatalf("attributes not merged: %v", a)
	}
	// Same address in another workspace is its own lead.
	other, _ := st.EnsureNamedWorkspace("Other")
	if c, _ := importLeadsCSV(st, strings.NewReader(first), 1, other); c.created != 1 {
		t.Fatalf("other workspace import %+v", c)
	}
}

func TestImportLegacyPositional(t *testing.T) {
	_, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("W")
	c, _ := importLeadsCSV(st, strings.NewReader("Asha,asha@x.example,https://x.example,123\n"), 1, ws)
	l, err := st.FindLeadByEmailInWorkspace("asha@x.example", ws)
	if c.created != 1 || err != nil || l.Name != "Asha" || l.Website != "https://x.example" || l.Phone != "123" {
		t.Fatalf("legacy import %+v %+v %v", c, l, err)
	}
}

func TestEnrichedImportsSkipEnrichmentQueue(t *testing.T) {
	_, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("W")
	body := csvBody([]string{"email", "company", "website", "phone", "contact_page", "enrichment_status"},
		[]string{"a@x.example", "Explicit Done", "", "", "", "enriched"},
		[]string{"b@x.example", "Complete Row", "https://b.example", "", "https://b.example/c", ""},
		[]string{"c@x.example", "Needs Crawl", "https://c.example", "", "", ""},
		[]string{"d@x.example", "Explicit Pending", "https://d.example", "1", "", "pending"})
	if c, _ := importLeadsCSV(st, strings.NewReader(body), 1, ws); c.created != 4 {
		t.Fatalf("counts %+v", c)
	}
	ids, _ := st.ListPendingEnrichIDs(true, 0, 100)
	queued := map[string]bool{}
	for _, id := range ids {
		l, _ := st.GetLead(id)
		queued[l.Email] = true
	}
	if queued["a@x.example"] || queued["b@x.example"] {
		t.Fatalf("enriched rows queued for crawl: %v", queued)
	}
	if !queued["c@x.example"] || !queued["d@x.example"] {
		t.Fatalf("incomplete rows not queued: %v", queued)
	}
	// Re-import with blank status never knocks a done lead back to pending.
	_, _ = importLeadsCSV(st, strings.NewReader(csvBody([]string{"email", "enrichment_status"}, []string{"a@x.example", "pending"})), 1, ws)
	if l, _ := st.FindLeadByEmailInWorkspace("a@x.example", ws); l.EnrichmentStatus != "done" {
		t.Fatalf("done lead reset to %q", l.EnrichmentStatus)
	}
}

func TestImportFiltersAndHTTPFlow(t *testing.T) {
	s, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("W")
	body := csvBody([]string{"email", "company", "state", "region", "batch", "packages"},
		[]string{"k1@x.example", "K1", "Kerala", "South", "batch-01", "houseboat;ayurveda"},
		[]string{"k2@x.example", "K2", "kerala", "South", "batch-02", "trekking"},
		[]string{"g1@x.example", "G1", "Goa", "West", "batch-01", "beach|houseboat"})
	if c, _ := importLeadsCSV(st, strings.NewReader(body), 1, ws); c.created != 3 {
		t.Fatalf("counts %+v", c)
	}
	count := func(f models.LeadFilter) int {
		n, _ := st.CountLeadsFiltered(true, 0, ws, f)
		return n
	}
	if n := count(models.LeadFilter{States: []string{"Kerala"}}); n != 2 {
		t.Errorf("state filter %d", n)
	}
	if n := count(models.LeadFilter{Batches: []string{"batch-01"}}); n != 2 {
		t.Errorf("batch filter %d", n)
	}
	if n := count(models.LeadFilter{Regions: []string{"west"}}); n != 1 {
		t.Errorf("region filter %d", n)
	}
	if n := count(models.LeadFilter{PackagesContains: "houseboat"}); n != 2 {
		t.Errorf("packages filter %d", n)
	}
	if n := count(models.LeadFilter{States: []string{"Kerala"}, Batches: []string{"batch-01"}}); n != 1 {
		t.Errorf("combined filter %d", n)
	}
	f := parseLeadFilterQuery(map[string][]string{"states": {"Kerala, Goa"}, "batches": {"batch-01"}, "packages_contains": {" houseboat "}})
	if len(f.States) != 2 || f.Batches[0] != "batch-01" || f.PackagesContains != "houseboat" || !filterActive(f) {
		t.Errorf("parsed filter %+v", f)
	}
	if got := st.DistinctLeadValues(true, 0, ws, "batch"); len(got) != 2 {
		t.Errorf("distinct batches %v", got)
	}

	// Template download is the full header + example row.
	rec := httptest.NewRecorder()
	s.leadsCSVTemplate(rec, httptest.NewRequest(http.MethodGet, "/leads/template.csv", nil))
	if first, _, _ := strings.Cut(rec.Body.String(), "\n"); first != revnextHeader {
		t.Errorf("template header %q", first)
	}

	// The upload handler redirects with the three counts.
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "leads.csv")
	_, _ = fw.Write([]byte(csvBody([]string{"email", "company"}, []string{"k1@x.example", "K1 renamed"}, []string{"new@x.example", "N"}, []string{"", "skip"})))
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/leads/import", &mp)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req = req.WithContext(withTestUser(req, ws))
	rec = httptest.NewRecorder()
	s.leadsImport(rec, req)
	if loc := rec.Header().Get("Location"); loc != "/leads?imported=1&updated=1&skipped=1" {
		t.Errorf("redirect %q", loc)
	}
}

func withTestUser(r *http.Request, ws int64) context.Context {
	return auth.WithUser(r.Context(), models.SessionUser{ID: 1, Role: models.RoleAdmin, WorkspaceID: ws})
}

func TestLeadsPageAndInspectorRenderImportedFields(t *testing.T) {
	s, st, _ := newUnsubServer(t)
	ws, _ := st.EnsureNamedWorkspace("W")
	row := append(append([]string{}, csvTemplateExample...), "x")
	_, _ = importLeadsCSV(st, strings.NewReader(csvBody(append(append([]string{}, CSVTemplateHeader...), "fb_page"), row)), 1, ws)
	l, _ := st.FindLeadByEmailInWorkspace("asha@example-tours.example", ws)

	req := httptest.NewRequest(http.MethodGet, "/leads?imported=3&updated=2&skipped=1&states=Kerala", nil)
	req = req.WithContext(withTestUser(req, ws))
	rec := httptest.NewRecorder()
	s.leadsGet(rec, req)
	body := rec.Body.String()
	for _, want := range []string{"3 created · 2 updated · 1 skipped", `name="batches"`, `href="/leads/template.csv"`, "Asha Menon"} {
		if !strings.Contains(body, want) {
			t.Errorf("leads page missing %q", want)
		}
	}

	req = httptest.NewRequest(http.MethodGet, "/panel/leads/x", nil)
	req.SetPathValue("id", strconv.FormatInt(l.ID, 10))
	req = req.WithContext(withTestUser(req, ws))
	rec = httptest.NewRecorder()
	s.panelLead(rec, req)
	body = rec.Body.String()
	for _, want := range []string{"32AAAAA0000A1Z5", "batch-01", "houseboat", "Kochi, Kerala 682001", "fb_page", "IATO"} {
		if !strings.Contains(body, want) {
			t.Errorf("inspector missing %q", want)
		}
	}
}
