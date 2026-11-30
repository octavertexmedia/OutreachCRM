package mail

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/models"
)

func headerBlock(raw []byte) string {
	h, _, _ := strings.Cut(string(raw), "\r\n\r\n")
	return h + "\r\n"
}

func TestBuildMIME_ReplyToAndListUnsubscribe(t *testing.T) {
	acc := models.EmailAccount{Email: "hello@vertexcrm.in", FromName: "RevNext", ReplyTo: "partners@revnext.in"}
	h := headerBlock(buildMIME(acc, Outgoing{
		To: "a@b.com", Subject: "Hi", Body: "x", MessageID: "m1@x",
		ListUnsubscribeURL: "https://crm.example/u/tok",
	}))
	for _, want := range []string{
		"From: RevNext <hello@vertexcrm.in>\r\n",
		"Reply-To: partners@revnext.in\r\n",
		"List-Unsubscribe: <https://crm.example/u/tok>, <mailto:partners@revnext.in?subject=unsubscribe>\r\n",
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n",
	} {
		if !strings.Contains(h, want) {
			t.Fatalf("missing %q in:\n%s", want, h)
		}
	}
}

func TestBuildMIME_OmitsOptionalHeaders(t *testing.T) {
	h := headerBlock(buildMIME(models.EmailAccount{Email: "a@x.com"}, Outgoing{To: "b@y.com", Subject: "s", Body: "b"}))
	for _, bad := range []string{"Reply-To:", "List-Unsubscribe"} {
		if strings.Contains(h, bad) {
			t.Fatalf("unexpected %q in:\n%s", bad, h)
		}
	}
	// One-click URL without a Reply-To: https only, no mailto.
	h = headerBlock(buildMIME(models.EmailAccount{Email: "a@x.com"}, Outgoing{To: "b@y.com", ListUnsubscribeURL: "https://c/u/t"}))
	if !strings.Contains(h, "List-Unsubscribe: <https://c/u/t>\r\n") {
		t.Fatalf("headers:\n%s", h)
	}
}

func TestBuildMIME_NoHeaderInjection(t *testing.T) {
	acc := models.EmailAccount{Email: "a@x.com", ReplyTo: "r@x.com\r\nBcc: victim@z.com"}
	h := headerBlock(buildMIME(acc, Outgoing{To: "b@y.com", Subject: "s\r\nBcc: v@z.com"}))
	if strings.Contains(h, "\r\nBcc:") {
		t.Fatalf("header injected:\n%s", h)
	}
}

type captureRT struct{ body []byte }

func (c *captureRT) RoundTrip(r *http.Request) (*http.Response, error) {
	c.body, _ = io.ReadAll(r.Body)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}, nil
}

func TestPostmark_ReplyToAndListUnsubscribe(t *testing.T) {
	rt := &captureRT{}
	s := &Sender{HTTPClient: &http.Client{Transport: rt}}
	acc := models.EmailAccount{Provider: models.ProviderPostmark, Email: "a@x.com", ReplyTo: "partners@revnext.in"}
	if err := s.Send(acc, "", "", "tok", Outgoing{To: "b@y.com", Subject: "s", Body: "b", ListUnsubscribeURL: "https://c/u/t"}); err != nil {
		t.Fatal(err)
	}
	var p struct {
		ReplyTo string
		Headers []map[string]string
	}
	if err := json.Unmarshal(rt.body, &p); err != nil {
		t.Fatal(err)
	}
	if p.ReplyTo != "partners@revnext.in" {
		t.Fatalf("ReplyTo = %q", p.ReplyTo)
	}
	got := map[string]string{}
	for _, h := range p.Headers {
		got[h["Name"]] = h["Value"]
	}
	if got["List-Unsubscribe"] != "<https://c/u/t>, <mailto:partners@revnext.in?subject=unsubscribe>" ||
		got["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" {
		t.Fatalf("headers = %v", got)
	}
}
