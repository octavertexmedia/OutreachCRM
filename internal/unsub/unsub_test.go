package unsub

import (
	"strings"
	"testing"
)

func TestSignVerifyRoundTrip(t *testing.T) {
	s := NewSigner("k1")
	tok := s.Sign(7, 42, " Someone@Example.COM ")
	c, ok := s.Verify(tok)
	if !ok {
		t.Fatal("valid token rejected")
	}
	if c.WorkspaceID != 7 || c.CampaignID != 42 || c.Email != "someone@example.com" {
		t.Fatalf("claims = %+v", c)
	}
}

func TestVerifyRejectsTamperingAndOtherKeys(t *testing.T) {
	s := NewSigner("k1")
	tok := s.Sign(7, 42, "a@b.com")
	if _, ok := NewSigner("k2").Verify(tok); ok {
		t.Fatal("token verified under a different ENCRYPTION_KEY")
	}
	forged := s.Sign(8, 42, "a@b.com")
	mixed := strings.Split(forged, ".")[0] + "." + strings.Split(tok, ".")[1]
	if _, ok := s.Verify(mixed); ok {
		t.Fatal("payload swapped under an old signature verified")
	}
	for _, bad := range []string{"", ".", "abc", tok + "x", "x." + strings.Split(tok, ".")[1]} {
		if _, ok := s.Verify(bad); ok {
			t.Fatalf("verified garbage %q", bad)
		}
	}
	var nilSigner *Signer
	if _, ok := nilSigner.Verify(tok); ok {
		t.Fatal("nil signer verified")
	}
}

func TestURL(t *testing.T) {
	s := NewSigner("k1")
	u := s.URL("https://outreach.example/", 1, 2, "a@b.com")
	if !strings.HasPrefix(u, "https://outreach.example/u/") {
		t.Fatalf("url = %q", u)
	}
	if s.URL("", 1, 2, "a@b.com") != "" || s.URL("https://x", 1, 2, "") != "" {
		t.Fatal("expected empty URL without base or email")
	}
	if NewSigner("") != nil {
		t.Fatal("empty key must give nil signer")
	}
}
