package mail

import (
	"bufio"
	"net"
	"strings"
	"testing"

	"github.com/manishkumar/outreachcrm/internal/models"
)

// fakeSMTP accepts one message on 127.0.0.1 and returns its DATA. net/smtp
// allows PLAIN auth without TLS only on localhost, which is what lets the real
// SES code path run here unchanged.
func fakeSMTP(t *testing.T) (port int, got <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	ch := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 fake ESMTP")
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				say("250-fake")
				say("250 AUTH PLAIN")
			case strings.HasPrefix(cmd, "AUTH"):
				say("235 ok")
			case strings.HasPrefix(cmd, "MAIL"), strings.HasPrefix(cmd, "RCPT"):
				say("250 ok")
			case cmd == "DATA":
				say("354 go")
				var b strings.Builder
				for {
					l, err := r.ReadString('\n')
					if err != nil || l == ".\r\n" {
						break
					}
					b.WriteString(l)
				}
				ch <- b.String()
				say("250 queued")
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, ch
}

func TestSESSendCarriesReplyToAndOneClickHeaders(t *testing.T) {
	port, got := fakeSMTP(t)
	m := models.MarketingSMTP{Provider: models.ProviderSES, Host: "127.0.0.1", Port: port, Username: "AKIAEXAMPLE",
		FromEmail: "hello@vertexcrm.in", FromName: "RevNext", ReplyTo: "partners@revnext.in", Enabled: true}
	acc := m.AsAccount()
	err := (&Sender{}).Send(acc, "", "", "ses-smtp-password", Outgoing{
		To: "op@example.com", Subject: "Hi", Body: "Hello\n\n---\nUnsubscribe: https://crm.example/u/tok",
		MessageID: "m1@x", ListUnsubscribeURL: "https://crm.example/u/tok",
	})
	if err != nil {
		t.Fatal(err)
	}
	data := <-got
	head, _, _ := strings.Cut(data, "\r\n\r\n")
	for _, want := range []string{
		"Reply-To: partners@revnext.in",
		"List-Unsubscribe: <https://crm.example/u/tok>, <mailto:partners@revnext.in?subject=unsubscribe>",
		"List-Unsubscribe-Post: List-Unsubscribe=One-Click",
	} {
		if !strings.Contains(head, want) {
			t.Fatalf("SES message missing %q:\n%s", want, head)
		}
	}
	if !strings.Contains(data, "Unsubscribe: https://crm.example/u/tok") {
		t.Fatal("footer link missing from body")
	}
}

func TestSESPresetIsSMTP(t *testing.T) {
	h, p := models.MarketingPreset(models.ProviderSES)
	if !strings.HasPrefix(h, "email-smtp.") || p != 587 {
		t.Fatalf("SES preset %s:%d", h, p)
	}
}
