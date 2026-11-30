package store

import (
	"database/sql"
	"errors"

	"github.com/manishkumar/outreachcrm/internal/models"
)

// ErrStepNotFound is returned when a campaign has no step at that order.
var ErrStepNotFound = errors.New("step not found")

// UpdateStep edits one step. Scheduled (not yet sent) messages for the step
// carry a copy of its subject and body, so they are updated too; sent mail is
// history and is left alone.
func (s *Store) UpdateStep(campaignID int64, order, delayDays int, subject, body string) error {
	res, err := s.db.Exec(`UPDATE sequence_steps SET delay_days=?, subject_template=?, body_spintax=? WHERE campaign_id=? AND step_order=?`,
		delayDays, subject, body, campaignID, order)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrStepNotFound
	}
	_, err = s.db.Exec(`UPDATE outbound_messages SET subject=?, body=? WHERE campaign_id=? AND step_order=? AND status='scheduled'`,
		subject, body, campaignID, order)
	return err
}

// DeleteStep removes one step and renumbers the later ones down by one.
// Scheduled messages for the deleted step are dead-lettered, and each lead
// that was waiting on it moves on to the step that now follows — or completes
// when it was the last step. Returns how many queued messages were dropped.
func (s *Store) DeleteStep(campaignID int64, order int) (int, error) {
	type waiting struct{ leadID, campaignLeadID int64 }
	var affected []waiting

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	var stepID int64
	if err := tx.QueryRow(`SELECT id FROM sequence_steps WHERE campaign_id=? AND step_order=?`, campaignID, order).Scan(&stepID); err != nil {
		_ = tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrStepNotFound
		}
		return 0, err
	}
	rows, err := tx.Query(`SELECT lead_id, campaign_lead_id FROM outbound_messages WHERE campaign_id=? AND step_order=? AND status='scheduled'`,
		campaignID, order)
	if err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	for rows.Next() {
		var w waiting
		if err := rows.Scan(&w.leadID, &w.campaignLeadID); err != nil {
			rows.Close()
			_ = tx.Rollback()
			return 0, err
		}
		affected = append(affected, w)
	}
	rows.Close()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM sequence_steps WHERE id=?`, []any{stepID}},
		{`UPDATE outbound_messages SET status='dead', last_error='step deleted' WHERE campaign_id=? AND step_order=? AND status='scheduled'`, []any{campaignID, order}},
		{`UPDATE sequence_steps SET step_order=step_order-1 WHERE campaign_id=? AND step_order>?`, []any{campaignID, order}},
		{`UPDATE outbound_messages SET step_order=step_order-1 WHERE campaign_id=? AND step_order>? AND status IN ('scheduled','sending')`, []any{campaignID, order}},
		{`UPDATE campaign_leads SET current_step=current_step-1 WHERE campaign_id=? AND current_step>?`, []any{campaignID, order}},
	} {
		if _, err := tx.Exec(q.sql, q.args...); err != nil {
			_ = tx.Rollback()
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	// Leads that were waiting on the deleted step continue from the step
	// before it: the next step now at `order`, or completion.
	for _, w := range affected {
		if err := s.ScheduleNextStep(models.OutboundMessage{
			CampaignID: campaignID, LeadID: w.leadID, CampaignLeadID: w.campaignLeadID, StepOrder: order - 1,
		}); err != nil {
			return len(affected), err
		}
	}
	return len(affected), nil
}

// ListCampaignPendingLeads returns leads still waiting on this campaign
// (enrolled or active), for pre-send checks.
func (s *Store) ListCampaignPendingLeads(campaignID int64, limit int) ([]models.Lead, error) {
	rows, err := s.db.Query(`SELECT `+leadSelectCols+` FROM leads WHERE id IN
		(SELECT lead_id FROM campaign_leads WHERE campaign_id=? AND status IN ('active','enrolled'))
		ORDER BY id LIMIT ?`, campaignID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.Lead
	for rows.Next() {
		l, err := scanLead(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
