// Package unsub builds and verifies one-click unsubscribe tokens (RFC 8058).
//
// A token names the workspace, the campaign and the recipient address, signed
// with HMAC-SHA256 under a key derived from ENCRYPTION_KEY. Binding to the
// address rather than a lead row means the link keeps working if the lead is
// deleted or re-imported, and suppression lands on exactly the address that
// received the mail.
package unsub

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
)

// sigLen truncates the MAC to 128 bits: plenty against forgery, and it keeps
// the URL short enough not to look like tracking junk in a plain-text footer.
const sigLen = 16

// keyLabel separates this key from every other use of ENCRYPTION_KEY.
const keyLabel = "outreachcrm/unsubscribe/v1"

type Signer struct {
	key []byte
}

// NewSigner derives the signing key from the raw ENCRYPTION_KEY value. Returns
// nil for an empty key so callers can treat "no signer" as "cannot unsubscribe".
func NewSigner(encryptionKey string) *Signer {
	if strings.TrimSpace(encryptionKey) == "" {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(encryptionKey))
	mac.Write([]byte(keyLabel))
	return &Signer{key: mac.Sum(nil)}
}

// Claims is what a valid token asserts.
type Claims struct {
	WorkspaceID int64
	CampaignID  int64
	Email       string
}

func normEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func (s *Signer) mac(payload []byte) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write(payload)
	return m.Sum(nil)[:sigLen]
}

// Sign returns a URL-safe token for the recipient.
func (s *Signer) Sign(workspaceID, campaignID int64, email string) string {
	payload := []byte(strconv.FormatInt(workspaceID, 10) + ":" + strconv.FormatInt(campaignID, 10) + ":" + normEmail(email))
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(s.mac(payload))
}

// Verify checks the signature in constant time and returns the claims.
func (s *Signer) Verify(token string) (Claims, bool) {
	if s == nil {
		return Claims{}, false
	}
	p, sig, ok := strings.Cut(token, ".")
	if !ok {
		return Claims{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return Claims{}, false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.mac(payload)) {
		return Claims{}, false
	}
	fields := strings.SplitN(string(payload), ":", 3)
	if len(fields) != 3 {
		return Claims{}, false
	}
	ws, err1 := strconv.ParseInt(fields[0], 10, 64)
	camp, err2 := strconv.ParseInt(fields[1], 10, 64)
	if err1 != nil || err2 != nil || fields[2] == "" || !strings.Contains(fields[2], "@") {
		return Claims{}, false
	}
	return Claims{WorkspaceID: ws, CampaignID: camp, Email: fields[2]}, true
}

// URL returns the public one-click link, or "" when it cannot be built.
func (s *Signer) URL(publicBase string, workspaceID, campaignID int64, email string) string {
	base := strings.TrimRight(strings.TrimSpace(publicBase), "/")
	if s == nil || base == "" || normEmail(email) == "" {
		return ""
	}
	return base + "/u/" + s.Sign(workspaceID, campaignID, email)
}
