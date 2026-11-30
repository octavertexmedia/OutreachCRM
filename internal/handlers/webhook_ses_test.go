package handlers

import (
	"encoding/json"
	"net/http"
	"testing"
)

// snsWrap wraps an SES notification the way SNS delivers it over HTTPS.
func snsWrap(t *testing.T, notification map[string]any) string {
	t.Helper()
	inner, _ := json.Marshal(notification)
	outer, _ := json.Marshal(map[string]any{"Type": "Notification", "TopicArn": "arn:aws:sns:ap-south-1:1:ses", "Message": string(inner)})
	return string(outer)
}

func TestSESWebhookSuppressesBouncesAndComplaints(t *testing.T) {
	_, st, h := newUnsubServer(t)
	post := func(body string) {
		req := do(h, http.MethodPost, "/webhooks/ses", body)
		if req.Code != 200 {
			t.Fatalf("webhook status %d", req.Code)
		}
	}
	post(snsWrap(t, map[string]any{"notificationType": "Bounce", "bounce": map[string]any{
		"bounceType": "Permanent", "bouncedRecipients": []any{map[string]any{"emailAddress": "Hard@Example.com"}}}}))
	post(snsWrap(t, map[string]any{"notificationType": "Bounce", "bounce": map[string]any{
		"bounceType": "Transient", "bouncedRecipients": []any{map[string]any{"emailAddress": "soft@example.com"}}}}))
	post(snsWrap(t, map[string]any{"notificationType": "Complaint", "complaint": map[string]any{
		"complainedRecipients": []any{map[string]any{"emailAddress": "angry@example.com"}}}}))

	for email, want := range map[string]bool{"hard@example.com": true, "angry@example.com": true, "soft@example.com": false} {
		if got, _ := st.IsSuppressed(email); got != want {
			t.Fatalf("%s suppressed=%v want %v", email, got, want)
		}
	}
	if h := st.GetRecipientHistory("angry@example.com"); h.Complaints < 1 {
		t.Fatalf("complaint not recorded: %+v", h)
	}
	if h := st.GetRecipientHistory("soft@example.com"); h.SoftBounces < 1 {
		t.Fatalf("soft bounce not recorded: %+v", h)
	}
}

func TestSESWebhookAcknowledgesSubscriptionConfirmation(t *testing.T) {
	_, st, h := newUnsubServer(t)
	body, _ := json.Marshal(map[string]any{"Type": "SubscriptionConfirmation", "TopicArn": "arn:aws:sns:x",
		"SubscribeURL": "https://sns.ap-south-1.amazonaws.com/?Action=ConfirmSubscription&Token=t"})
	if rec := do(h, http.MethodPost, "/webhooks/ses", string(body)); rec.Code != 200 {
		t.Fatalf("status %d", rec.Code)
	}
	if n, _ := st.ListSuppressions(); len(n) != 0 {
		t.Fatalf("confirmation created suppressions: %v", n)
	}
}
