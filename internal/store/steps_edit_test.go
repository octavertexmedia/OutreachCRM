package store

import (
	"testing"

	"github.com/manishkumar/outreachcrm/internal/models"
)

func stepFixture(t *testing.T, nSteps int) (*Store, int64, int64) {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	camp, _ := st.CreateCampaign(models.Campaign{Name: "c", Status: "paused"})
	for i := 1; i <= nSteps; i++ {
		if _, err := st.AddStep(models.SequenceStep{CampaignID: camp, StepOrder: i, DelayDays: i,
			SubjectTemplate: "s" + string(rune('0'+i)), BodySpintax: "b" + string(rune('0'+i))}); err != nil {
			t.Fatal(err)
		}
	}
	lead, _ := st.CreateLead(models.Lead{Name: "A", Email: "a@x.example"})
	if err := st.EnrollLead(camp, lead); err != nil {
		t.Fatal(err)
	}
	return st, camp, lead
}

func scheduled(t *testing.T, st *Store, camp int64) []models.OutboundMessage {
	t.Helper()
	rows, err := st.db.Query(`SELECT step_order, subject, body FROM outbound_messages WHERE campaign_id=? AND status='scheduled'`, camp)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []models.OutboundMessage
	for rows.Next() {
		var m models.OutboundMessage
		_ = rows.Scan(&m.StepOrder, &m.Subject, &m.Body)
		out = append(out, m)
	}
	return out
}

func TestUpdateStepRewritesQueuedCopy(t *testing.T) {
	st, camp, _ := stepFixture(t, 2)
	if err := st.UpdateStep(camp, 1, 0, "New subject", "New body"); err != nil {
		t.Fatal(err)
	}
	steps, _ := st.ListSteps(camp)
	if steps[0].SubjectTemplate != "New subject" || steps[0].DelayDays != 0 {
		t.Fatalf("step not updated: %+v", steps[0])
	}
	q := scheduled(t, st, camp)
	if len(q) != 1 || q[0].Subject != "New subject" || q[0].Body != "New body" {
		t.Fatalf("queued message not updated: %+v", q)
	}
	if err := st.UpdateStep(camp, 9, 0, "x", "y"); err != ErrStepNotFound {
		t.Fatalf("missing step err = %v", err)
	}
}

func TestDeleteOnlyStepCompletesLead(t *testing.T) {
	st, camp, lead := stepFixture(t, 1)
	n, err := st.DeleteStep(camp, 1)
	if err != nil || n != 1 {
		t.Fatalf("dropped=%d err=%v", n, err)
	}
	if steps, _ := st.ListSteps(camp); len(steps) != 0 {
		t.Fatalf("steps left: %v", steps)
	}
	if q := scheduled(t, st, camp); len(q) != 0 {
		t.Fatalf("message still scheduled: %+v", q)
	}
	var status string
	_ = st.db.QueryRow(`SELECT status FROM campaign_leads WHERE campaign_id=? AND lead_id=?`, camp, lead).Scan(&status)
	if status != "completed" {
		t.Fatalf("campaign lead status %q", status)
	}
}

func TestDeleteFirstOfThreeRenumbersAndMovesOn(t *testing.T) {
	st, camp, _ := stepFixture(t, 3)
	if _, err := st.DeleteStep(camp, 1); err != nil {
		t.Fatal(err)
	}
	steps, _ := st.ListSteps(camp)
	if len(steps) != 2 || steps[0].StepOrder != 1 || steps[0].SubjectTemplate != "s2" || steps[1].StepOrder != 2 || steps[1].SubjectTemplate != "s3" {
		t.Fatalf("renumber wrong: %+v", steps)
	}
	q := scheduled(t, st, camp)
	if len(q) != 1 || q[0].StepOrder != 1 || q[0].Subject != "s2" {
		t.Fatalf("lead should now wait on old step 2 as step 1: %+v", q)
	}
}

func TestSequencerCompletesWhenNextStepGone(t *testing.T) {
	st, camp, _ := stepFixture(t, 2)
	if _, err := st.DeleteStep(camp, 2); err != nil {
		t.Fatal(err)
	}
	// The lead's step-1 message is still queued; once it sends, there is no
	// step 2 to schedule, so the lead completes and nothing new is queued.
	msgs, _ := st.ClaimDueMessages(10, "t", 0)
	if len(msgs) != 1 {
		t.Fatalf("claimed %d", len(msgs))
	}
	if err := st.ScheduleNextStep(msgs[0]); err != nil {
		t.Fatal(err)
	}
	var status string
	_ = st.db.QueryRow(`SELECT status FROM campaign_leads WHERE id=?`, msgs[0].CampaignLeadID).Scan(&status)
	if status != "completed" {
		t.Fatalf("status %q", status)
	}
	var n int
	_ = st.db.QueryRow(`SELECT COUNT(*) FROM outbound_messages WHERE campaign_id=? AND step_order=2`, camp).Scan(&n)
	if n != 0 {
		t.Fatalf("scheduled a deleted step: %d", n)
	}
}
