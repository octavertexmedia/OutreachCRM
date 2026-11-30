package models

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	RoleAdmin  = "admin"
	RoleSender = "sender"

	ProviderSMTP      = "smtp"
	ProviderGoogle    = "google"
	ProviderMicrosoft = "microsoft"
	ProviderPostmark  = "postmark"
	ProviderSES       = "ses"
	ProviderBrevo     = "brevo"
	ProviderSendGrid  = "sendgrid"
	ProviderMailgun   = "mailgun"
	ProviderSmartlead = "smartlead"

	ProviderSmartflo = "smartflo"

	AIModeOff     = "off"
	AIModeSuggest = "suggest"
	AIModeAuto    = "auto"

	LeadStatusNew           = "new"
	LeadStatusContacted     = "contacted"
	LeadStatusInterested    = "interested"
	LeadStatusNotInterested = "not_interested"
	LeadStatusUnsubscribed  = "unsubscribed"
	LeadStatusCustomer      = "customer"

	AccountRoleMailbox   = "mailbox"
	AccountRoleMarketing = "marketing"

	CallStatusInitiated = "initiated"
	CallStatusAnswered  = "answered"
	CallStatusMissed    = "missed"
	CallStatusFailed    = "failed"

	HITLAuto        = "auto"
	HITLNeedsReview = "needs_review"
	HITLDone        = "done"
)

type User struct {
	ID            int64
	Email         string
	PasswordHash  string
	Role          string
	Active        bool
	TOTPSecretEnc string
	TOTPEnabled   bool
	WorkspaceID   int64
	CreatedAt     time.Time
}

type SessionUser struct {
	ID          int64
	Email       string
	Role        string
	WorkspaceID int64
}

func (u SessionUser) IsAdmin() bool {
	return strings.EqualFold(strings.TrimSpace(u.Role), RoleAdmin)
}

func (u User) IsAdmin() bool {
	return strings.EqualFold(strings.TrimSpace(u.Role), RoleAdmin)
}

type Workspace struct {
	ID        int64
	Name      string
	CreatedAt time.Time
}

type AuditEntry struct {
	ID          int64
	WorkspaceID int64
	UserID      int64
	UserEmail   string
	Action      string
	Entity      string
	EntityID    string
	Meta        string
	CreatedAt   time.Time
}

type Lead struct {
	ID               int64
	OwnerID          int64
	WorkspaceID      int64
	Name             string
	Website          string
	Phone            string
	Email            string
	GoogleRating     float64
	Category         string
	IssuesJSON       string
	PremiumScore     int
	Confidence       int
	EnrichmentCost   int // cents
	EnrichmentStatus string
	Notes            string
	Source           string // manual | csv | api | seed
	Company          string
	Title            string
	DraftSubject     string
	DraftBody        string
	Status           string // new | contacted | interested | not_interested | unsubscribed | customer
	EmailBounceProb  float64
	EmailValidation  string
	ConsentAt        *time.Time
	ConsentSource    string
	CreatedAt        time.Time
	UpdatedAt        time.Time

	// Imported directory fields (migration 16).
	Mobile         string
	Address        string
	City           string
	State          string
	Pin            string
	Country        string
	Region         string
	Packages       string // semicolon-separated
	GSTIN          string
	MOTApproval    string
	SiteConfidence string
	ContactPage    string
	ListedIn       string
	ListingReadOn  string
	ContactReadOn  string
	Batch          string
	AttributesJSON string // unknown CSV headers → value, JSON object
}

// Attributes decodes AttributesJSON; empty map when unset or invalid.
func (l Lead) Attributes() map[string]string {
	m := map[string]string{}
	if strings.TrimSpace(l.AttributesJSON) != "" {
		_ = json.Unmarshal([]byte(l.AttributesJSON), &m)
	}
	return m
}

// PackageList splits Packages on ';'.
func (l Lead) PackageList() []string {
	var out []string
	for _, p := range strings.Split(l.Packages, ";") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

type Campaign struct {
	ID              int64
	OwnerID         int64
	WorkspaceID     int64
	Name            string
	Status          string
	DailySendLimit  int
	Timezone        string
	SendWindowStart int // hour 0-23
	SendWindowEnd   int // hour 0-23
	ABEnabled       bool
	DeliverabilityPaused bool
	CreatedAt       time.Time
}

// LeadFilter is AND-combined criteria for listing leads / building audiences.
type LeadFilter struct {
	Categories          []string `json:"categories,omitempty"`
	Sources             []string `json:"sources,omitempty"`
	EnrichmentStatuses  []string `json:"enrichmentStatuses,omitempty"`
	MinPremium          int      `json:"minPremium,omitempty"`
	HasEmail            bool     `json:"hasEmail,omitempty"`
	ExcludeSuppressed   bool     `json:"excludeSuppressed,omitempty"`
	CompanyContains     string   `json:"companyContains,omitempty"`
	Q                   string   `json:"q,omitempty"` // name / email / company LIKE
	ExcludeEnrolledIn   int64    `json:"excludeEnrolledIn,omitempty"`
	States              []string `json:"states,omitempty"`
	Regions             []string `json:"regions,omitempty"`
	Batches             []string `json:"batches,omitempty"`
	PackagesContains    string   `json:"packagesContains,omitempty"`
}

// Audience is a named saved filter with a member snapshot for enroll.
type Audience struct {
	ID          int64
	WorkspaceID int64
	OwnerID     int64
	Name        string
	Description string
	Filter      LeadFilter
	FilterJSON  string
	MemberCount int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// AudienceEnrollResult summarizes bulk enrollment from an audience.
type AudienceEnrollResult struct {
	Enrolled int
	Skipped  int
	Errors   []string
	RunID    int64
}

// CampaignAudienceRun links a selected audience to the campaign funnel it runs through.
type CampaignAudienceRun struct {
	ID           int64
	WorkspaceID  int64
	CampaignID   int64
	AudienceID   int64
	CampaignName string
	AudienceName string
	Enrolled     int
	Skipped      int
	Status       string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Funnel       CampaignFunnelStats
}

// CampaignFunnelStats is live progress for an audience inside one campaign sequence.
type CampaignFunnelStats struct {
	Members      int // enrolled via this audience into the campaign
	Queued       int // have scheduled/sending messages
	Sent         int // at least one sent message
	Replied      int
	Positive     int
	Unsubscribed int
	Completed    int
	ByStep       []NamedCount // current_step distribution
}

type EmailAccount struct {
	ID               int64
	OwnerID          int64
	WorkspaceID      int64
	Email            string
	Provider         string
	SMTPHost         string
	SMTPPort         int
	Username         string
	PasswordEnc      string
	AccessTokenEnc   string
	RefreshTokenEnc  string
	TokenExpiry      *time.Time
	IMAPHost         string
	IMAPPort         int
	IMAPLastUID      uint32
	DailyQuota       int
	SentToday        int
	QuotaDate        string
	LastSentAt       *time.Time
	Domain           string
	DomainDailyLimit int
	WarmupDay        int
	WarmupEnabled    bool
	ESPAPIKeyEnc     string
	FromName         string // not persisted on email_accounts; set from marketing SMTP
	ReplyTo          string // optional Reply-To header; replies route here instead of Email
	CreatedAt        time.Time
}

// MarketingSMTP is the workspace-level paid ESP used for campaign blasts.
type MarketingSMTP struct {
	WorkspaceID int64
	Provider    string
	Host        string
	Port        int
	Username    string
	PasswordEnc string
	APIKeyEnc   string
	FromEmail   string
	FromName    string
	ReplyTo     string
	DailyQuota  int
	SentToday   int
	QuotaDate   string
	Enabled     bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (m MarketingSMTP) Configured() bool {
	if !m.Enabled {
		return false
	}
	if strings.TrimSpace(m.FromEmail) == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(m.Provider)) {
	case ProviderPostmark, ProviderSES, ProviderBrevo, ProviderSendGrid, ProviderMailgun:
		return m.APIKeyEnc != "" || m.PasswordEnc != "" || (m.Host != "" && m.Username != "")
	default:
		return m.Host != "" && (m.PasswordEnc != "" || m.APIKeyEnc != "")
	}
}

func (m MarketingSMTP) AsAccount() EmailAccount {
	host, port := m.Host, m.Port
	if host == "" || port == 0 {
		h, p := MarketingPreset(m.Provider)
		if host == "" {
			host = h
		}
		if port == 0 {
			port = p
		}
	}
	return EmailAccount{
		WorkspaceID:  m.WorkspaceID,
		Email:        m.FromEmail,
		Provider:     m.Provider,
		SMTPHost:     host,
		SMTPPort:     port,
		Username:     m.Username,
		PasswordEnc:  m.PasswordEnc,
		ESPAPIKeyEnc: m.APIKeyEnc,
		DailyQuota:   m.DailyQuota,
		SentToday:    m.SentToday,
		QuotaDate:    m.QuotaDate,
		FromName:     m.FromName,
		ReplyTo:      m.ReplyTo,
	}
}

// MarketingPreset returns default SMTP host/port for a paid ESP.
func MarketingPreset(provider string) (host string, port int) {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case ProviderBrevo:
		return "smtp-relay.brevo.com", 587
	case ProviderSendGrid:
		return "smtp.sendgrid.net", 587
	case ProviderMailgun:
		return "smtp.mailgun.org", 587
	case ProviderPostmark:
		return "smtp.postmarkapp.com", 587
	case ProviderSES:
		return "email-smtp.us-east-1.amazonaws.com", 587
	default:
		return "", 587
	}
}

// WorkspaceAI holds optional per-workspace LLM prompts and key override.
type WorkspaceAI struct {
	WorkspaceID    int64
	SystemPrompt   string
	BusinessPrompt string
	OpenAIKeyEnc   string
	OpenAIBaseURL  string
	OpenAIModel    string
	UpdatedAt      time.Time
}

type SequenceStep struct {
	ID              int64
	CampaignID      int64
	StepOrder       int
	DelayDays       int
	SubjectTemplate string
	BodySpintax     string
	VariantBSubject string
	VariantBBody    string
}

type CampaignLead struct {
	ID          int64
	CampaignID  int64
	LeadID      int64
	CurrentStep int
	Status      string
	EnrolledAt  time.Time
	NextSendAt  *time.Time
	Variant     string // a|b
}

type OutboundMessage struct {
	ID             int64
	CampaignID     int64
	LeadID         int64
	CampaignLeadID int64
	StepOrder      int
	AccountID      *int64
	ToEmail        string
	Subject        string
	Body           string
	Status         string
	ScheduledAt    time.Time
	NextAttemptAt  time.Time
	Attempts       int
	SentAt         *time.Time
	Error          string
	LastError      string
	LockedUntil    *time.Time
	LockOwner      string
	Variant        string
	MessageID      string
	Opened         bool
	Replied        bool
}

type InboundReply struct {
	ID         int64
	OwnerID    *int64
	WorkspaceID *int64
	LeadID     *int64
	LeadName   string
	FromEmail  string
	Subject    string
	Body       string
	Intent     string
	MessageID  string
	ThreadID   string
	HITLStatus string
	CreatedAt  time.Time
}

type Suppression struct {
	ID          int64
	WorkspaceID int64
	Email       string
	Reason      string
	CreatedAt   time.Time
}

type EmailTemplate struct {
	ID          int64
	WorkspaceID int64
	Name        string
	Subject     string
	Body        string
	CreatedAt   time.Time
}

type DomainCheck struct {
	Domain    string
	SPF       bool
	DKIM      bool
	DMARC     bool
	Detail    string
	CheckedAt time.Time
}

type DashboardStats struct {
	Leads      int `json:"leads"`
	Premium    int `json:"premium"`
	Campaigns  int `json:"campaigns"`
	Accounts   int `json:"accounts"`
	Scheduled  int `json:"scheduled"`
	Positive   int `json:"positive"`
	Dead       int `json:"dead"`
	HITLOpen   int `json:"hitlOpen"`
	SentToday  int `json:"sentToday"`
	Bounces    int `json:"bounces"`
}

type Analytics struct {
	Sent       int     `json:"sent"`
	Failed     int     `json:"failed"`
	Dead       int     `json:"dead"`
	Positive   int     `json:"positive"`
	Unsub      int     `json:"unsub"`
	OpenHITL   int     `json:"openHitl"`
	ByVariantA int     `json:"byVariantA"`
	ByVariantB int     `json:"byVariantB"`
	Enriched   int     `json:"enriched"`
	WithDraft  int     `json:"withDraft"`
	Enrolled   int     `json:"enrolled"`
	Replies    int     `json:"replies"` // all inbound_replies in workspace (imported + live)
	ReplyRate  float64 `json:"replyRate"` // positive / sent * 100
	UnsubRate  float64 `json:"unsubRate"`
	Queued     int     `json:"queued"`
}

// LeadMailItem is one outbound or inbound row on a lead's read-only thread.
type LeadMailItem struct {
	Kind      string // "out" or "in"
	ID        int64
	Subject   string
	Body      string
	Status    string
	At        time.Time
}

type PipelineFunnel struct {
	Sourced   int `json:"sourced"`
	Enriched  int `json:"enriched"`
	Drafted   int `json:"drafted"`
	Sequenced int `json:"sequenced"`
	Replied   int `json:"replied"`
	Positive  int `json:"positive"`
}

// NamedCount is a labeled aggregate for charts.
type NamedCount struct {
	Name  string  `json:"name"`
	Count int     `json:"count"`
	Value float64 `json:"value,omitempty"`
}

// GeoPoint is a location proxy (from website/email TLD) for map bubbles.
type GeoPoint struct {
	Code    string  `json:"code"`
	Country string  `json:"country"`
	Count   int     `json:"count"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
}

// DayCount is a time-series point.
type DayCount struct {
	Day   string `json:"day"`
	Count int    `json:"count"`
	Prev  int    `json:"prev,omitempty"` // prior-period parallel day
}

// CampaignNode powers the campaign treemap / schedule bars.
type CampaignNode struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Enrolled int    `json:"enrolled"`
	Sent     int    `json:"sent"`
	Failed   int    `json:"failed"`
	Queued   int    `json:"queued"`
}

// WordWeight is a token for the word cloud.
type WordWeight struct {
	Text  string `json:"text"`
	Value int    `json:"value"`
}

// BusinessSnapshot is the full dashboard payload for D3 infographics.
type BusinessSnapshot struct {
	GeneratedAt string         `json:"generatedAt"`
	KPIs        DashboardStats `json:"kpis"`
	Funnel      PipelineFunnel `json:"funnel"`
	Analytics   Analytics      `json:"analytics"`
	Locations   []GeoPoint     `json:"locations"`
	Campaigns   []CampaignNode `json:"campaigns"`
	Categories  []NamedCount   `json:"categories"`
	Sources     []NamedCount   `json:"sources"`
	LeadDays    []DayCount     `json:"leadDays"`
	SendDays    []DayCount     `json:"sendDays"`
	Words       []WordWeight   `json:"words"`
	Intents     []NamedCount   `json:"intents"`
}

type DeliverabilityDecisionRow struct {
	ID             int64
	WorkspaceID    int64
	CampaignID     int64
	Email          string
	Action         string
	BounceProb     float64
	SpamTrapRisk   float64
	EngagementProb float64
	ContentRisk    float64
	ISP            string
	Reasons        string
	CreatedAt      time.Time
}

// TelephonyAccount is one workspace's Tata Smartflo connection. Password and
// permanent token are AES-GCM encrypted at rest like every other credential.
type TelephonyAccount struct {
	WorkspaceID   int64
	Provider      string
	BaseURL       string
	LoginEmail    string
	PasswordEnc   string
	TokenEnc      string
	AuthScheme    string
	AgentNumber   string
	CallerID      string
	CallTimeout   int
	WebhookSecret string
	Enabled       bool
	LastError     string
	LastVerified  *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// HasPassword / HasToken drive the UI without ever decrypting for display.
func (t TelephonyAccount) HasPassword() bool { return t.PasswordEnc != "" }
func (t TelephonyAccount) HasToken() bool    { return t.TokenEnc != "" }
func (t TelephonyAccount) Configured() bool {
	return t.TokenEnc != "" || (t.LoginEmail != "" && t.PasswordEnc != "")
}

// CallLog is one call, created on click-to-call and completed by webhook or
// CDR sync. Provider identifiers are kept so both sources reconcile onto one row.
type CallLog struct {
	ID           int64
	WorkspaceID  int64
	LeadID       *int64
	LeadName     string
	UserID       int64
	Provider     string
	CallID       string
	UUID         string
	RefID        string
	Direction    string
	Status       string
	AgentNumber  string
	AgentName    string
	ClientNumber string
	CallerID     string
	Duration     int
	BillSec      int
	RecordingURL string
	HangupCause  string
	Notes        string
	StartedAt    *time.Time
	AnsweredAt   *time.Time
	EndedAt      *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// CallStats is the headline strip on /calls.
type CallStats struct {
	Total     int `json:"total"`
	Answered  int `json:"answered"`
	Missed    int `json:"missed"`
	Today     int `json:"today"`
	TalkTime  int `json:"talkTime"` // seconds
	Connected int `json:"connected"`
}

type BlacklistCheck struct {
	Key       string
	Listed    bool
	Zones     string
	CheckedAt time.Time
}

