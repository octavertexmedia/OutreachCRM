package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/manishkumar/outreachcrm/internal/models"
)

// ImportResult says what UpsertImportedLead did with one row.
type ImportResult int

const (
	ImportCreated ImportResult = iota + 1
	ImportUpdated
)

// UpsertImportedLead creates a lead, or — when the workspace already has one
// with the same address (case-insensitive) — updates it in place. On update,
// every field the import supplies replaces the stored value and blank import
// fields leave the stored value alone; attributes merge key by key. Dedupe is
// per workspace, so the same address may exist once in each workspace.
func (s *Store) UpsertImportedLead(l models.Lead) (int64, ImportResult, error) {
	l.Email = strings.TrimSpace(l.Email)
	if l.Email == "" {
		return 0, 0, errors.New("email required")
	}
	if l.WorkspaceID == 0 {
		l.WorkspaceID = 1
	}
	var existing models.Lead
	row := s.db.QueryRow(`SELECT `+leadSelectCols+` FROM leads WHERE workspace_id=? AND lower(email)=lower(?) ORDER BY id ASC LIMIT 1`,
		l.WorkspaceID, l.Email)
	existing, err := scanLead(row)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return s.insertImportedLead(l)
	case err != nil:
		return 0, 0, err
	}
	m := mergeImported(existing, l)
	_, err = s.db.Exec(`UPDATE leads SET name=?, company=?, title=?, website=?, phone=?, source=?, notes=?, category=?,
		enrichment_status=?, mobile=?, address=?, city=?, state=?, pin=?, country=?, region=?, packages=?, gstin=?,
		mot_approval=?, site_confidence=?, contact_page=?, listed_in=?, listing_read_on=?, contact_read_on=?, batch=?,
		attributes=?, updated_at=? WHERE id=?`,
		m.Name, m.Company, m.Title, m.Website, m.Phone, m.Source, m.Notes, m.Category,
		m.EnrichmentStatus, m.Mobile, m.Address, m.City, m.State, m.Pin, m.Country, m.Region, m.Packages, m.GSTIN,
		m.MOTApproval, m.SiteConfidence, m.ContactPage, m.ListedIn, m.ListingReadOn, m.ContactReadOn, m.Batch,
		nullIfEmpty(m.AttributesJSON), fmtTime(now()), existing.ID)
	if err != nil {
		return 0, 0, err
	}
	return existing.ID, ImportUpdated, nil
}

func (s *Store) insertImportedLead(l models.Lead) (int64, ImportResult, error) {
	if l.Source == "" {
		l.Source = "csv"
	}
	if l.Country == "" {
		l.Country = "IN"
	}
	t := fmtTime(now())
	id, err := s.db.InsertID(`INSERT INTO leads(owner_id, workspace_id, name, website, phone, email, google_rating, category, issues_json,
		premium_score, enrichment_status, notes, source, company, title, draft_subject, draft_body,
		mobile, address, city, state, pin, country, region, packages, gstin, mot_approval, site_confidence,
		contact_page, listed_in, listing_read_on, contact_read_on, batch, attributes, created_at, updated_at)
		VALUES(?,?,?,?,?,?,0,?,'[]',0,?,?,?,?,?,'','',?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		l.OwnerID, l.WorkspaceID, l.Name, l.Website, l.Phone, l.Email, l.Category,
		defaultStatus(l.EnrichmentStatus), l.Notes, l.Source, l.Company, l.Title,
		l.Mobile, l.Address, l.City, l.State, l.Pin, l.Country, l.Region, l.Packages, l.GSTIN, l.MOTApproval, l.SiteConfidence,
		l.ContactPage, l.ListedIn, l.ListingReadOn, l.ContactReadOn, l.Batch, nullIfEmpty(l.AttributesJSON), t, t)
	if err != nil {
		return 0, 0, err
	}
	return id, ImportCreated, nil
}

// mergeImported overlays the non-empty fields of in onto ex.
func mergeImported(ex, in models.Lead) models.Lead {
	pick := func(dst *string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*dst = v
		}
	}
	m := ex
	for _, f := range []struct {
		dst *string
		v   string
	}{
		{&m.Name, in.Name}, {&m.Company, in.Company}, {&m.Title, in.Title}, {&m.Website, in.Website},
		{&m.Phone, in.Phone}, {&m.Source, in.Source}, {&m.Notes, in.Notes}, {&m.Category, in.Category},
		{&m.Mobile, in.Mobile}, {&m.Address, in.Address}, {&m.City, in.City}, {&m.State, in.State},
		{&m.Pin, in.Pin}, {&m.Country, in.Country}, {&m.Region, in.Region}, {&m.Packages, in.Packages},
		{&m.GSTIN, in.GSTIN}, {&m.MOTApproval, in.MOTApproval}, {&m.SiteConfidence, in.SiteConfidence},
		{&m.ContactPage, in.ContactPage}, {&m.ListedIn, in.ListedIn}, {&m.ListingReadOn, in.ListingReadOn},
		{&m.ContactReadOn, in.ContactReadOn}, {&m.Batch, in.Batch},
	} {
		pick(f.dst, f.v)
	}
	// Only an explicit status moves enrichment; never knock a finished lead back
	// to pending, and never interrupt one being enriched right now.
	if st := strings.TrimSpace(in.EnrichmentStatus); st != "" && ex.EnrichmentStatus != "enriching" {
		if !(st == "pending" && ex.EnrichmentStatus == "done") {
			m.EnrichmentStatus = st
		}
	}
	attrs := ex.Attributes()
	for k, v := range in.Attributes() {
		attrs[k] = v
	}
	if len(attrs) > 0 {
		b, _ := json.Marshal(attrs)
		m.AttributesJSON = string(b)
	}
	return m
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}
