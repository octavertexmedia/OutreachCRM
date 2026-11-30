package handlers

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/manishkumar/outreachcrm/internal/models"
	"github.com/manishkumar/outreachcrm/internal/store"
)

// CSVTemplateHeader is the header row /leads/template.csv serves and the
// importer understands natively. Any other column is kept in attributes.
var CSVTemplateHeader = []string{
	"name", "email", "company", "title", "website", "phone", "mobile", "source", "notes",
	"address", "city", "state", "pin", "country", "region", "category", "packages", "gstin",
	"mot_approval", "site_confidence", "contact_page", "listed_in", "listing_read_on",
	"contact_read_on", "batch", "enrichment_status",
}

// csvAliases maps alternative header spellings (after normalisation) to a
// canonical field.
var csvAliases = map[string]string{
	"full_name": "name", "contact": "name", "contact_name": "name", "contact_person": "name", "person": "name",
	"e_mail": "email", "email_address": "email", "email_id": "email", "mail": "email",
	"organisation": "company", "organization": "company", "org": "company", "company_name": "company",
	"business_name": "company", "operator": "company", "operator_name": "company",
	"job_title": "title", "role": "title", "designation": "title",
	"web": "website", "url": "website", "site": "website", "website_url": "website", "homepage": "website",
	"phone_office": "phone", "office_phone": "phone", "telephone": "phone", "tel": "phone",
	"landline": "phone", "phone_number": "phone",
	"mobile_number": "mobile", "mobile_no": "mobile", "cell": "mobile", "cellphone": "mobile",
	"whatsapp": "mobile", "phone_mobile": "mobile",
	"note": "notes", "trigger": "notes", "comments": "notes", "remarks": "notes",
	"tag": "source", "list": "source", "segment": "source", "lead_source": "source",
	"street": "address", "address_line": "address", "full_address": "address",
	"town": "city", "state_name": "state", "province": "state",
	"pincode": "pin", "pin_code": "pin", "zip": "pin", "zipcode": "pin", "zip_code": "pin", "postal_code": "pin",
	"country_code": "country", "zone": "region",
	"business_type": "category", "operator_type": "category",
	"package_types": "packages", "package_type": "packages", "tour_types": "packages", "packages_offered": "packages",
	"gst": "gstin", "gst_no": "gstin", "gst_number": "gstin", "gstin_number": "gstin",
	"mot": "mot_approval", "mot_approved": "mot_approval", "mot_status": "mot_approval",
	"website_confidence": "site_confidence",
	"source_url": "contact_page", "contact_source_url": "contact_page", "contact_url": "contact_page",
	"listing": "listed_in", "listing_source": "listed_in", "listed_on": "listed_in", "directory": "listed_in",
	"listing_date": "listing_read_on", "contact_date": "contact_read_on",
	"batch_id": "batch", "batch_name": "batch",
	"enrichment": "enrichment_status",
}

var canonicalCSVFields = func() map[string]bool {
	m := map[string]bool{}
	for _, h := range CSVTemplateHeader {
		m[h] = true
	}
	return m
}()

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

// canonicalHeader lower-cases, folds spaces/hyphens/punctuation to "_", strips
// a UTF-8 BOM, and resolves aliases. Unknown headers come back normalised.
func canonicalHeader(h string) string {
	h = strings.TrimPrefix(h, "\ufeff")
	h = strings.Trim(nonWord.ReplaceAllString(strings.ToLower(strings.TrimSpace(h)), "_"), "_")
	if a, ok := csvAliases[h]; ok {
		return a
	}
	return h
}

func normalizeCSVHeaders(rec []string) []string {
	out := make([]string, len(rec))
	for i, h := range rec {
		out[i] = canonicalHeader(h)
	}
	return out
}

// looksLikeCSVHeader: a row is a header when any cell names a known field.
func looksLikeCSVHeader(rec []string) bool {
	for _, c := range rec {
		if canonicalCSVFields[canonicalHeader(c)] {
			return true
		}
	}
	return false
}

// legacyHeaders is the old headerless positional layout.
var legacyHeaders = []string{"name", "email", "website", "phone"}

func mapCSVRow(headers, rec []string) map[string]string {
	m := make(map[string]string, len(headers))
	for i, h := range headers {
		if i >= len(rec) || h == "" {
			continue
		}
		v := strings.TrimSpace(rec[i])
		if v == "" {
			continue
		}
		if prev, ok := m[h]; ok && prev != "" {
			continue // first non-empty duplicate column wins
		}
		m[h] = v
	}
	return m
}

// importEnrichmentStatus maps a CSV value onto the lead's enrichment states
// (pending | enriching | done | error). A blank value means "done" when the row
// already carries what crawl enrichment would find (website, email, and a phone
// or contact page), so it is not queued again; otherwise "".
func importEnrichmentStatus(row map[string]string) string {
	switch strings.ToLower(strings.TrimSpace(row["enrichment_status"])) {
	case "done", "enriched", "complete", "completed", "finished", "yes", "true":
		return "done"
	case "pending", "new", "todo", "no", "false":
		return "pending"
	case "error", "failed":
		return "error"
	}
	if row["website"] != "" && row["email"] != "" &&
		(row["phone"] != "" || row["mobile"] != "" || row["contact_page"] != "") {
		return "done"
	}
	return ""
}

func normalizePackages(v string) string {
	var parts []string
	for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == '|' }) {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "; ")
}

// leadFromCSVRow builds the lead for one mapped row. ok=false means skip
// (no usable email).
func leadFromCSVRow(row map[string]string) (models.Lead, bool) {
	email := strings.TrimSpace(row["email"])
	if email == "" || !strings.Contains(email, "@") {
		return models.Lead{}, false
	}
	name := row["name"]
	if name == "" {
		name = row["company"]
	}
	if name == "" {
		name = email
	}
	attrs := map[string]string{}
	for k, v := range row {
		if !canonicalCSVFields[k] && k != "" {
			attrs[k] = v
		}
	}
	attrJSON := ""
	if len(attrs) > 0 {
		b, _ := json.Marshal(attrs) // map keys marshal sorted
		attrJSON = string(b)
	}
	return models.Lead{
		Name: name, Email: email,
		Company: row["company"], Title: row["title"], Website: row["website"],
		Phone: row["phone"], Mobile: row["mobile"], Source: row["source"], Notes: row["notes"],
		Address: row["address"], City: row["city"], State: row["state"], Pin: row["pin"],
		Country: strings.ToUpper(row["country"]), Region: row["region"], Category: row["category"],
		Packages: normalizePackages(row["packages"]), GSTIN: strings.ToUpper(row["gstin"]),
		MOTApproval: row["mot_approval"], SiteConfidence: row["site_confidence"],
		ContactPage: row["contact_page"], ListedIn: row["listed_in"],
		ListingReadOn: row["listing_read_on"], ContactReadOn: row["contact_read_on"],
		Batch: row["batch"], EnrichmentStatus: importEnrichmentStatus(row),
		AttributesJSON: attrJSON,
	}, true
}

type importCounts struct{ created, updated, skipped int }

// importLeadsCSV reads a CSV and upserts every row into the workspace.
func importLeadsCSV(st *store.Store, r io.Reader, ownerID, workspaceID int64) (importCounts, error) {
	rd := csv.NewReader(r)
	rd.FieldsPerRecord = -1
	rd.TrimLeadingSpace = true
	rd.LazyQuotes = true
	var c importCounts
	var headers []string
	for {
		rec, err := rd.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			c.skipped++
			continue
		}
		if headers == nil {
			if looksLikeCSVHeader(rec) {
				headers = normalizeCSVHeaders(rec)
				continue
			}
			headers = legacyHeaders
		}
		if len(strings.TrimSpace(strings.Join(rec, ""))) == 0 {
			continue // blank line
		}
		lead, ok := leadFromCSVRow(mapCSVRow(headers, rec))
		if !ok {
			c.skipped++
			continue
		}
		lead.OwnerID, lead.WorkspaceID = ownerID, workspaceID
		_, res, err := st.UpsertImportedLead(lead)
		switch {
		case err != nil:
			c.skipped++
		case res == store.ImportCreated:
			c.created++
			src := strings.ToLower(lead.Source)
			if strings.Contains(src, "purchas") || strings.Contains(src, "bought") || strings.Contains(src, "scrape") {
				st.MarkPurchasedList(workspaceID, lead.Email)
			}
		default:
			c.updated++
		}
	}
	return c, nil
}

func (s *Server) leadsImport(w http.ResponseWriter, r *http.Request) {
	u := s.current(r)
	file, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "csv file required", 400)
		return
	}
	defer file.Close()
	c, err := importLeadsCSV(s.Store, file, u.ID, u.WorkspaceID)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	s.Store.Audit(u.WorkspaceID, u.ID, "lead.import", "lead", "",
		fmt.Sprintf("created=%d updated=%d skipped=%d", c.created, c.updated, c.skipped))
	http.Redirect(w, r, fmt.Sprintf("/leads?imported=%d&updated=%d&skipped=%d", c.created, c.updated, c.skipped), http.StatusSeeOther)
}

// leadsCSVTemplate serves the import template: the full header plus one
// fictional example row.
func (s *Server) leadsCSVTemplate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="outreachcrm-leads-template.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write(CSVTemplateHeader)
	_ = cw.Write(csvTemplateExample)
	cw.Flush()
}

// csvTemplateExample is fictional: example.com domains, a made-up GSTIN.
var csvTemplateExample = []string{
	"Asha Menon", "asha@example-tours.example", "Example Backwaters Tours", "Owner",
	"https://example-tours.example", "+91 484 000 0000", "+91 90000 00000", "IATO directory",
	"Houseboat specialist", "1 Example Road, Fort Kochi", "Kochi", "Kerala", "682001", "IN", "South",
	"tour_operator", "houseboat; ayurveda; honeymoon", "32AAAAA0000A1Z5", "yes", "high",
	"https://example-tours.example/contact", "IATO", "2026-11-01", "2026-11-02", "batch-01", "done",
}
