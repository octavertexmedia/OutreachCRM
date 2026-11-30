package mail

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/manishkumar/outreachcrm/internal/models"
)

type Sender struct {
	DryRun     bool
	HTTPClient *http.Client
}

func (s *Sender) client() *http.Client {
	if s.HTTPClient == nil {
		s.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	return s.HTTPClient
}

// Outgoing is one rendered message. Header fields are optional; empty ones are
// left out of the wire message.
type Outgoing struct {
	To           string
	Subject      string
	Body         string
	MessageID    string
	OpenPixelURL string
	// ListUnsubscribeURL is the RFC 8058 one-click https endpoint. When set,
	// List-Unsubscribe and List-Unsubscribe-Post are emitted.
	ListUnsubscribeURL string
}

func (s *Sender) Send(account models.EmailAccount, accessToken, smtpPassword, espKey string, m Outgoing) error {
	if s.DryRun {
		return nil
	}
	switch account.Provider {
	case models.ProviderPostmark:
		return s.sendPostmark(espKey, account, m)
	case models.ProviderSES, models.ProviderBrevo, models.ProviderSendGrid, models.ProviderMailgun:
		if espKey != "" && smtpPassword == "" {
			smtpPassword = espKey
		}
		return s.sendSMTP(account, "", smtpPassword, m)
	case models.ProviderGoogle, models.ProviderMicrosoft:
		return s.sendSMTP(account, accessToken, "", m)
	default:
		if espKey != "" && smtpPassword == "" {
			smtpPassword = espKey
		}
		return s.sendSMTP(account, "", smtpPassword, m)
	}
}

// listUnsubscribe returns the List-Unsubscribe header value: the https one-click
// URL first, plus a mailto: to the Reply-To mailbox when one exists (the sending
// domain itself may accept no mail).
func listUnsubscribe(account models.EmailAccount, m Outgoing) string {
	if m.ListUnsubscribeURL == "" {
		return ""
	}
	v := "<" + headerSafe(m.ListUnsubscribeURL) + ">"
	if rt := headerSafe(account.ReplyTo); rt != "" {
		v += ", <mailto:" + rt + "?subject=unsubscribe>"
	}
	return v
}

// headerSafe strips CR/LF so a stored value cannot inject extra headers.
func headerSafe(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.ReplaceAll(v, "\n", "")
	return strings.TrimSpace(v)
}

func fromAddr(account models.EmailAccount) string {
	if strings.TrimSpace(account.FromName) != "" && strings.TrimSpace(account.Email) != "" {
		return account.FromName + " <" + account.Email + ">"
	}
	return account.Email
}

func (s *Sender) sendPostmark(token string, account models.EmailAccount, m Outgoing) error {
	payload := map[string]any{
		"From":     fromAddr(account),
		"To":       m.To,
		"Subject":  m.Subject,
		"TextBody": m.Body,
		"HtmlBody": textToHTML(m.Body, m.OpenPixelURL),
	}
	if rt := headerSafe(account.ReplyTo); rt != "" {
		payload["ReplyTo"] = rt
	}
	var headers []map[string]string
	if m.MessageID != "" {
		headers = append(headers, map[string]string{"Name": "Message-ID", "Value": "<" + m.MessageID + ">"})
	}
	if lu := listUnsubscribe(account, m); lu != "" {
		headers = append(headers,
			map[string]string{"Name": "List-Unsubscribe", "Value": lu},
			map[string]string{"Name": "List-Unsubscribe-Post", "Value": "List-Unsubscribe=One-Click"})
	}
	if len(headers) > 0 {
		payload["Headers"] = headers
	}
	b, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, "https://api.postmarkapp.com/email", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Postmark-Server-Token", token)
	res, err := s.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return fmt.Errorf("postmark %d: %s", res.StatusCode, string(raw))
	}
	return nil
}
