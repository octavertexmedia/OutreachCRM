package sequencing

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/manishkumar/outreachcrm/internal/auth"
	"github.com/manishkumar/outreachcrm/internal/crypto"
	"github.com/manishkumar/outreachcrm/internal/deliverability"
	"github.com/manishkumar/outreachcrm/internal/mail"
	"github.com/manishkumar/outreachcrm/internal/models"
	"github.com/manishkumar/outreachcrm/internal/oauth"
	"github.com/manishkumar/outreachcrm/internal/store"
	"github.com/manishkumar/outreachcrm/internal/unsub"
	"github.com/manishkumar/outreachcrm/internal/writing"
)

// MailSender is satisfied by *mail.Sender; tests substitute a recorder.
type MailSender interface {
	Send(account models.EmailAccount, accessToken, smtpPassword, espKey string, m mail.Outgoing) error
}

type Worker struct {
	Store           *store.Store
	Sender          MailSender
	Unsub           *unsub.Signer
	Box             *crypto.Box
	OAuth           *oauth.Managers
	Auth            *auth.Manager
	Deliverability  *deliverability.Engine
	PublicBaseURL   string
	Interval        time.Duration
	Batch           int
	MaxAttempts     int
	OwnerID         string
}

func (w *Worker) Run(ctx context.Context) {
	if w.Interval <= 0 {
		w.Interval = 30 * time.Second
	}
	if w.Batch <= 0 {
		w.Batch = 10
	}
	if w.MaxAttempts <= 0 {
		w.MaxAttempts = 5
	}
	if w.OwnerID == "" {
		host, _ := os.Hostname()
		w.OwnerID = fmt.Sprintf("%s-%d", host, os.Getpid())
	}
	if w.Deliverability == nil {
		w.Deliverability = deliverability.New(deliverability.DefaultConfig())
	}
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	day := time.NewTicker(24 * time.Hour)
	defer day.Stop()
	w.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.tick(ctx)
		case <-day.C:
			_ = w.Store.BumpWarmupDays()
		}
	}
}

func (w *Worker) tick(ctx context.Context) {
	msgs, err := w.Store.ClaimDueMessages(w.Batch, w.OwnerID, 2*time.Minute)
	if err != nil {
		slog.Error("sequencer claim", "err", err)
		return
	}
	for _, m := range msgs {
		if err := w.process(ctx, m); err != nil {
			slog.Error("sequencer process", "id", m.ID, "err", err)
		}
	}
}

func (w *Worker) process(ctx context.Context, msg models.OutboundMessage) error {
	camp, err := w.Store.GetCampaign(msg.CampaignID)
	if err != nil {
		return err
	}
	if camp.Status != "active" {
		return nil
	}
	if camp.DeliverabilityPaused {
		return w.Store.RescheduleMessageAt(msg.ID, time.Now().UTC().Add(time.Hour), "campaign deliverability paused")
	}
	if !w.Store.InWindow(camp, time.Now()) {
		return w.Store.FailMessageRetry(msg.ID, "outside send window", w.MaxAttempts+10, 15*time.Minute)
	}

	sup, _ := w.Store.IsSuppressed(msg.ToEmail)
	if sup {
		return w.Store.DeadLetterMessage(msg.ID, "suppressed")
	}

	sentToday, err := w.Store.CountCampaignSentToday(msg.CampaignID)
	if err != nil {
		return err
	}
	if camp.DailySendLimit > 0 && sentToday >= camp.DailySendLimit {
		return w.Store.FailMessageRetry(msg.ID, "campaign daily limit", w.MaxAttempts+10, 30*time.Minute)
	}

	account, usedMarketing, err := w.pickCampaignAccount(camp)
	if err != nil {
		backoff := time.Duration(1<<minInt(msg.Attempts, 4)) * time.Minute
		if usedMarketing && strings.Contains(err.Error(), "quota") {
			return w.Store.FailMessageRetry(msg.ID, err.Error(), w.MaxAttempts+10, 20*time.Minute)
		}
		if err == sql.ErrNoRows {
			return w.Store.FailMessageRetry(msg.ID, "no account with quota", w.MaxAttempts, backoff)
		}
		return w.Store.FailMessageRetry(msg.ID, err.Error(), w.MaxAttempts, backoff)
	}

	eff := mail.EffectiveDailyQuota(account)
	if account.SentToday >= eff {
		return w.Store.FailMessageRetry(msg.ID, "account warmup/quota", w.MaxAttempts+10, 20*time.Minute)
	}
	if account.Domain != "" && account.DomainDailyLimit > 0 {
		n, _ := w.Store.CountDomainSentToday(account.Domain)
		if n >= account.DomainDailyLimit {
			return w.Store.FailMessageRetry(msg.ID, "domain daily limit", w.MaxAttempts+10, 30*time.Minute)
		}
	}

	lead, err := w.Store.GetLead(msg.LeadID)
	if err != nil {
		return w.Store.FailMessageRetry(msg.ID, err.Error(), w.MaxAttempts, time.Minute)
	}

	subject, body := msg.Subject, msg.Body
	if camp.ABEnabled && msg.Variant == "b" {
		steps, _ := w.Store.ListSteps(msg.CampaignID)
		for _, st := range steps {
			if st.StepOrder == msg.StepOrder && st.VariantBSubject != "" {
				subject, body = st.VariantBSubject, st.VariantBBody
				break
			}
		}
	}
	subject, body, unsubURL := w.render(camp, msg, lead, subject, body)
	if unsubURL == "" {
		// Never send campaign mail without a working opt-out.
		return w.Store.FailMessageRetry(msg.ID, "no unsubscribe link: set PUBLIC_BASE_URL and ENCRYPTION_KEY", w.MaxAttempts+10, time.Hour)
	}
	// A half-filled email never goes out: any {{field}} or [[placeholder]] left
	// after rendering dead-letters the message with the field named.
	if left := writing.UnfilledPlaceholders(subject + "\n" + body); len(left) > 0 {
		return w.Store.DeadLetterMessage(msg.ID, "unfilled merge field: "+strings.Join(left, ", "))
	}

	// Email Deliverability Engine — gate before SMTP
	hist := w.Store.GetRecipientHistory(msg.ToEmail)
	src := strings.ToLower(lead.Source)
	if strings.Contains(src, "purchas") || strings.Contains(src, "bought") || strings.Contains(src, "scrape") ||
		strings.Contains(src, "bought-list") || strings.Contains(src, "list-buy") {
		hist.PurchasedList = true
		w.Store.MarkPurchasedList(camp.WorkspaceID, msg.ToEmail)
	}
	health := w.Store.WorkspaceHealth(camp.WorkspaceID)
	health.CampaignPaused = camp.DeliverabilityPaused
	sendDomain := account.Domain
	if sendDomain == "" {
		if _, d, ok := deliverability.SplitEmail(account.Email); ok {
			sendDomain = d
		}
	}
	senderAuth := deliverability.AuthStatus{}
	skipBL := true
	if w.Deliverability != nil && w.Deliverability.Cfg.BlacklistCheck && sendDomain != "" {
		// Prefer 24h cache; otherwise probe sending IPs (bounded) and persist.
		blKey := sendDomain
		if listed, zones, ok := w.Store.GetCachedBlacklist(blKey, 24*time.Hour); ok {
			senderAuth.Blacklisted = listed
			senderAuth.Zones = zones
		} else {
			blCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			ips := deliverability.ResolveSendingIPs(sendDomain)
			if len(ips) == 0 {
				ips = deliverability.ResolveSendingIPs("mail." + sendDomain)
			}
			anyListed := false
			var allZones []string
			for _, ip := range ips {
				if listed, zones, ok := w.Store.GetCachedBlacklist(ip, 24*time.Hour); ok {
					if listed {
						anyListed = true
						allZones = append(allZones, zones...)
					}
					continue
				}
				listed, zones := deliverability.CheckBlacklists(blCtx, ip)
				w.Store.SaveBlacklistCheck(ip, listed, zones)
				if listed {
					anyListed = true
					allZones = append(allZones, zones...)
				}
			}
			senderAuth.Blacklisted = anyListed
			senderAuth.Zones = allZones
			w.Store.SaveBlacklistCheck(blKey, anyListed, allZones)
			cancel()
		}
		skipBL = true // already applied via SenderAuth
	}
	decision := w.Deliverability.Evaluate(ctx, deliverability.Input{
		Email:           msg.ToEmail,
		Subject:         subject,
		Body:            body,
		SendingDomain:   sendDomain,
		AccountWarmup:   account.WarmupEnabled,
		CampaignID:      camp.ID,
		WorkspaceID:     camp.WorkspaceID,
		Recipient:       hist,
		WorkspaceHealth: health,
		SenderAuth:      senderAuth,
		Now:             time.Now().UTC(),
		SkipBlacklist:   skipBL,
		SkipSMTPVerify:  w.Deliverability == nil || !w.Deliverability.Cfg.SMTPVerify,
	})
	w.Store.LogDeliverabilityDecision(camp.WorkspaceID, camp.ID, decision)

	switch decision.Action {
	case deliverability.ActionSuppress:
		_ = w.Store.AddSuppressionWS(camp.WorkspaceID, msg.ToEmail, "deliverability")
		return w.Store.DeadLetterMessage(msg.ID, "deliverability: "+strings.Join(decision.Reasons, "; "))
	case deliverability.ActionDelay:
		when := time.Now().UTC().Add(30 * time.Minute)
		if decision.DelayUntil != nil {
			when = *decision.DelayUntil
		}
		return w.Store.RescheduleMessageAt(msg.ID, when, "deliverability: "+strings.Join(decision.Reasons, "; "))
	}

	// Layer 10 — ISP throttling
	isp := decision.ISP
	if isp == "" {
		isp = "other"
	}
	win := time.Duration(deliverability.ISPWindowMinutes(isp)) * time.Minute
	if n := w.Store.CountISPSentSince(camp.WorkspaceID, isp, time.Now().UTC().Add(-win)); n >= deliverability.ISPBurstLimit(isp) {
		return w.Store.RescheduleMessageAt(msg.ID, time.Now().UTC().Add(win), "isp throttle: "+isp)
	}

	// Auto-pause if health thresholds breached
	_ = w.Store.PauseHotCampaigns(camp.WorkspaceID, w.Deliverability.Cfg.MaxBounceRatePct, w.Deliverability.Cfg.MaxComplaintRatePct)

	claimed, err := w.Store.ClaimMessage(msg.ID)
	if err != nil || !claimed {
		return err
	}

	access, smtpPass, espKey, err := w.resolveCredentials(ctx, &account)
	if err != nil {
		backoff := time.Duration(1<<minInt(msg.Attempts, 4)) * time.Minute
		return w.Store.FailMessageRetry(msg.ID, err.Error(), w.MaxAttempts, backoff)
	}

	mid := msg.MessageID
	if mid == "" {
		mid = newMessageID()
	}

	openPixel := ""
	if w.Auth != nil && w.PublicBaseURL != "" {
		openPixel = strings.TrimRight(w.PublicBaseURL, "/") + "/t/" + w.Auth.SignTrack("o", msg.LeadID, msg.CampaignID, "")
	}
	out := mail.Outgoing{
		To: msg.ToEmail, Subject: subject, Body: body, MessageID: mid,
		OpenPixelURL: openPixel, ListUnsubscribeURL: unsubURL,
	}
	if err := w.Sender.Send(account, access, smtpPass, espKey, out); err != nil {
		backoff := time.Duration(1<<minInt(msg.Attempts, 4)) * time.Minute
		return w.Store.FailMessageRetry(msg.ID, err.Error(), w.MaxAttempts, backoff)
	}
	if err := w.Store.MarkMessageSent(msg.ID, account.ID, subject, body); err != nil {
		return err
	}
	_ = w.Store.SetMessageMeta(msg.ID, mid, msg.Variant)
	if usedMarketing {
		if err := w.Store.MarkMarketingSent(camp.WorkspaceID); err != nil {
			return err
		}
	} else if err := w.Store.MarkAccountSent(account.ID); err != nil {
		return err
	}
	w.Store.RecordISPSend(camp.WorkspaceID, isp)
	_ = w.Store.RecordRecipientEvent(camp.WorkspaceID, msg.ToEmail, "sent")
	return w.Store.ScheduleNextStep(msg)
}

// render personalises one send: merge fields (including {{unsubscribe_url}}),
// click tracking, then the compliance footer — an unsubscribe line unless the
// body already placed the link, and the workspace postal address when set.
// unsubURL is "" when no signed link can be built.
func (w *Worker) render(camp models.Campaign, msg models.OutboundMessage, lead models.Lead, subject, body string) (string, string, string) {
	unsubURL := w.Unsub.URL(w.PublicBaseURL, camp.WorkspaceID, msg.CampaignID, msg.ToEmail)
	subject, body = writing.PersonalizeLeadVars(subject, body, lead, map[string]string{"unsubscribe_url": unsubURL})
	if w.Auth != nil && w.PublicBaseURL != "" {
		body = injectTracking(body, w.PublicBaseURL, w.Auth, msg.LeadID, msg.CampaignID)
	}
	body = writing.AppendComplianceFooter(body, unsubURL, w.Store.WorkspacePostalAddress(camp.WorkspaceID))
	return subject, body, unsubURL
}

// injectTracking rewrites http(s) links to click trackers (feeds engagement scoring).
func injectTracking(body, base string, a *auth.Manager, leadID, campaignID int64) string {
	if a == nil || base == "" {
		return body
	}
	base = strings.TrimRight(base, "/")
	var b strings.Builder
	rest := body
	for {
		i := strings.Index(rest, "http://")
		j := strings.Index(rest, "https://")
		start := -1
		if i >= 0 && (j < 0 || i < j) {
			start = i
		} else if j >= 0 {
			start = j
		}
		if start < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:start])
		rest = rest[start:]
		end := strings.IndexAny(rest, " \t\r\n<>\"')")
		url := rest
		if end >= 0 {
			url = rest[:end]
			rest = rest[end:]
		} else {
			rest = ""
		}
		// Don't re-wrap our own track/unsub URLs.
		if strings.HasPrefix(url, base+"/t/") || strings.HasPrefix(url, base+"/u/") {
			b.WriteString(url)
			continue
		}
		tok := a.SignTrack("c", leadID, campaignID, url)
		b.WriteString(base + "/t/" + tok)
	}
	return b.String()
}

func (w *Worker) pickCampaignAccount(camp models.Campaign) (models.EmailAccount, bool, error) {
	if m, err := w.Store.GetMarketingSMTP(camp.WorkspaceID); err == nil && m.Configured() {
		acc := m.AsAccount()
		eff := acc.DailyQuota
		if eff <= 0 {
			eff = 200
		}
		if acc.SentToday >= eff {
			return models.EmailAccount{}, true, fmt.Errorf("marketing smtp daily quota")
		}
		return acc, true, nil
	}
	acc, err := w.Store.PickAccount(camp.OwnerID, false)
	return acc, false, err
}

func (w *Worker) resolveCredentials(ctx context.Context, account *models.EmailAccount) (access, smtpPass, espKey string, err error) {
	switch account.Provider {
	case models.ProviderPostmark, models.ProviderSES:
		espKey, err = w.Box.Decrypt(account.ESPAPIKeyEnc)
		if err != nil {
			espKey = account.ESPAPIKeyEnc
			err = nil
		}
		pass, _ := w.Box.Decrypt(account.PasswordEnc)
		return "", pass, espKey, nil
	case models.ProviderGoogle, models.ProviderMicrosoft:
		refresh, err := w.Box.Decrypt(account.RefreshTokenEnc)
		if err != nil {
			return "", "", "", err
		}
		access, err = w.Box.Decrypt(account.AccessTokenEnc)
		if err != nil {
			return "", "", "", err
		}
		needRefresh := account.TokenExpiry == nil || account.TokenExpiry.Before(time.Now().UTC().Add(2*time.Minute))
		if needRefresh && refresh != "" && w.OAuth != nil {
			cfg, err := w.OAuth.ConfigFor(account.Provider)
			if err != nil {
				return "", "", "", err
			}
			tok, err := oauth.Refresh(ctx, cfg, refresh)
			if err != nil {
				return "", "", "", err
			}
			access = tok.AccessToken
			accessEnc, _ := w.Box.Encrypt(tok.AccessToken)
			refEnc := account.RefreshTokenEnc
			if tok.RefreshToken != "" {
				refEnc, _ = w.Box.Encrypt(tok.RefreshToken)
			}
			_ = w.Store.UpdateAccountTokens(account.ID, accessEnc, refEnc, oauth.TokenExpiry(tok))
		}
		return access, "", "", nil
	default:
		pass, err := w.Box.Decrypt(account.PasswordEnc)
		if err != nil {
			if _, berr := base64.StdEncoding.DecodeString(account.PasswordEnc); berr != nil || len(account.PasswordEnc) < 32 {
				return "", account.PasswordEnc, "", nil
			}
			return "", "", "", err
		}
		return "", pass, "", nil
	}
}

func newMessageID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b) + "@outreachcrm.local"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
