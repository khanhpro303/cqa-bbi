package dropship

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/crmowners"
	cqadb "github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Service struct {
	DB     *gorm.DB
	Key    string
	Client *http.Client
}

func New(database *gorm.DB, key string) *Service {
	return &Service{DB: database, Key: key, Client: carrierClient}
}

type Fault struct {
	Status int
	Code   string
}

func (f *Fault) Error() string { return f.Code }

var (
	errInvalid           = &Fault{400, "invalid_input"}
	errGroup             = &Fault{409, "crm_group_binding_required"}
	errBank              = &Fault{409, "vietqr_account_required"}
	errReference         = &Fault{409, "reference_already_used"}
	errState             = &Fault{409, "shipment_state_conflict"}
	errBusy              = &Fault{409, "refresh_conflict"}
	errConnect           = &Fault{409, "carrier_connection_required"}
	errLookup            = &Fault{502, "carrier_lookup_unconfirmed"}
	errMissing           = &Fault{404, "not_found"}
	errUnsupportedTenant = &Fault{409, "dropship_tenant_unsupported"}
	errProvider          = &Fault{409, "carrier_contract_unavailable"}
)

var (
	safeRef = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 /_.-]{0,79}$`)
	phone   = regexp.MustCompile(`^\+?[0-9]{8,15}$`)
)

type ConnectionInput struct {
	Token         string `json:"token"`
	ShopID        string `json:"shop_id"`
	PartnerCode   string `json:"partner_code"`
	WebhookSecret string `json:"webhook_secret"`
	Enabled       bool   `json:"enabled"`
	Sandbox       bool   `json:"sandbox"`
}

type ConnectionView struct {
	SandboxOnly       bool       `json:"sandbox_only"`
	Provider          string     `json:"provider"`
	Available         bool       `json:"available"`
	Configured        bool       `json:"configured"`
	Enabled           bool       `json:"enabled"`
	Sandbox           bool       `json:"sandbox"`
	ShopID            string     `json:"shop_id"`
	PartnerConfigured bool       `json:"partner_configured"`
	WebhookConfigured bool       `json:"webhook_configured"`
	WebhookURL        string     `json:"webhook_url,omitempty"`
	WebhookRegistered bool       `json:"webhook_registered"`
	LastWebhookAt     *time.Time `json:"last_webhook_at,omitempty"`
	// Environments that can book now: enabled, with a token. A source that
	// keeps both on (an aggregator) lets the booking form pick one.
	BookingEnvironments []bool `json:"booking_environments"`
}

// webhookURL uses a server-configured HTTPS origin shared by all tenants.
func webhookURL(connectionID string) string {
	base := webhookBase()
	if base == "" {
		return ""
	}
	return base + "/api/v1/dropship/webhook/" + connectionID
}

func webhookBase() string {
	configured := strings.TrimSpace(os.Getenv("CQA_DROPSHIP_PUBLIC_URL"))
	if configured == "" {
		configured = strings.TrimSpace(os.Getenv("APP_URL"))
	}
	parsed, err := url.Parse(configured)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return ""
	}
	return "https://" + parsed.Host
}

// Connections lists the tenant's carrier connections.
func (s *Service) Connections(ctx context.Context, tenant string, admin bool) ([]ConnectionView, error) {
	var rows []models.DropshipConnection
	if err := s.DB.WithContext(ctx).Where("tenant_id = ?", tenant).Order("enabled DESC, updated_at DESC, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	views := make([]ConnectionView, 0, len(providers))
	for _, provider := range providers {
		profile, _ := sourceProfile(provider)
		view := ConnectionView{Provider: provider, Available: true, Sandbox: true, SandboxOnly: profile.SandboxOnly, BookingEnvironments: []bool{}}
		for _, sandbox := range []bool{false, true} {
			if slices.ContainsFunc(rows, func(row models.DropshipConnection) bool {
				return row.Provider == provider && row.Sandbox == sandbox && row.Enabled && len(row.Token) != 0
			}) {
				view.BookingEnvironments = append(view.BookingEnvironments, sandbox)
			}
		}
		for _, row := range rows {
			if row.Provider != provider {
				continue
			}
			view.Configured, view.Enabled, view.Sandbox = len(row.Token) != 0, row.Enabled, row.Sandbox
			if admin {
				view.ShopID = row.ShopID
				view.PartnerConfigured = len(row.PartnerCode) != 0
				view.WebhookConfigured = len(row.WebhookSecret) != 0
				view.WebhookRegistered = row.WebhookRef != ""
				view.LastWebhookAt = row.LastWebhookAt
				if view.WebhookConfigured {
					view.WebhookURL = webhookURL(row.ID)
				}
			}
			break
		}
		views = append(views, view)
	}
	return views, nil
}

// cleanCredential undoes what copying a key from a dashboard or an API
// example adds: spaces and line breaks, wrapping quotes and, for an access
// token, the "Bearer " of an Authorization header. No credential CQA stores
// contains a space, so dropping them never changes a real value.
func cleanCredential(value string, token bool) string {
	value = strings.Trim(strings.TrimSpace(value), "\"'`")
	if token {
		if fields := strings.Fields(value); len(fields) > 1 && strings.EqualFold(fields[0], "bearer") {
			value = strings.Join(fields[1:], "")
		}
	}
	return strings.Trim(strings.Join(strings.Fields(value), ""), "\"'`")
}

func (s *Service) SaveConnection(ctx context.Context, tenant, provider string, input ConnectionInput) error {
	profile, ok := sourceProfile(provider)
	if !ok {
		return errProvider
	}
	input.ShopID, input.Token = strings.TrimSpace(input.ShopID), cleanCredential(input.Token, true)
	input.WebhookSecret = cleanCredential(input.WebhookSecret, false)
	if profile.SandboxOnly && !input.Sandbox {
		return errProvider
	}
	if provider == "ghn" {
		value, err := strconv.ParseInt(input.ShopID, 10, 64)
		if err != nil || value <= 0 {
			return errInvalid
		}
		input.ShopID = strconv.FormatInt(value, 10)
	} else if provider == "vnpost" {
		if len(input.ShopID) > 40 || !validToken(input.ShopID) {
			return errInvalid
		}
	} else if input.ShopID != "" {
		return errInvalid
	}
	var encrypted, partner, webhook []byte
	if input.WebhookSecret != "" {
		if len(input.WebhookSecret) < 24 || len(input.WebhookSecret) > 200 || !validToken(input.WebhookSecret) {
			return errInvalid
		}
		var err error
		webhook, err = pkg.Encrypt([]byte(input.WebhookSecret), s.Key)
		if err != nil {
			return err
		}
	}
	input.PartnerCode = cleanCredential(input.PartnerCode, false)
	if input.PartnerCode != "" {
		if provider != "ghtk" && provider != "vnpost" || len(input.PartnerCode) > 200 || !validToken(input.PartnerCode) {
			return errInvalid
		}
		var err error
		partner, err = pkg.Encrypt([]byte(input.PartnerCode), s.Key)
		if err != nil {
			return err
		}
	}
	if input.Token != "" {
		if !validToken(input.Token) {
			return errInvalid
		}
		var err error
		encrypted, err = pkg.Encrypt([]byte(input.Token), s.Key)
		if err != nil {
			return err
		}
	}
	return s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var scope models.Tenant
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id = ?", tenant).Take(&scope).Error; err != nil {
			return err
		}
		// One environment books at a time. A source that only receives
		// (Goship) keeps both on: turning production off would drop its
		// new shipments while the admin tries sandbox.
		if input.Enabled && profile.oneEnvironment() {
			if err := tx.Model(&models.DropshipConnection{}).Where("tenant_id = ? AND provider = ? AND sandbox <> ? AND enabled = ?", tenant, provider, input.Sandbox, true).Update("enabled", false).Error; err != nil {
				return err
			}
		}
		var row models.DropshipConnection
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND provider = ? AND sandbox = ?", tenant, provider, input.Sandbox).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if len(encrypted) == 0 || profile.webhookSecretRequired && len(webhook) == 0 {
				return errConnect
			}
			return tx.Create(&models.DropshipConnection{
				ID: uuid.NewString(), TenantID: tenant, Provider: provider, Token: encrypted,
				ShopID: input.ShopID, PartnerCode: partner, WebhookSecret: webhook, Sandbox: input.Sandbox, Enabled: input.Enabled,
			}).Error
		}
		if err != nil {
			return err
		}
		if row.ShopID != input.ShopID {
			var count int64
			if err := tx.Model(&models.DropshipShipment{}).Where("connection_id = ?", row.ID).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				return errState
			}
			if len(encrypted) == 0 {
				return errConnect
			}
		}
		fields := map[string]any{"enabled": input.Enabled, "sandbox": input.Sandbox, "shop_id": input.ShopID}
		if len(encrypted) != 0 {
			fields["token"] = encrypted
		}
		if len(partner) != 0 {
			fields["partner_code"] = partner
		}
		if len(webhook) != 0 {
			fields["webhook_secret"] = webhook
		}
		return tx.Model(&row).Updates(fields).Error
	})
}

// GroupView is a customer group that can receive shipping notices, on any
// messaging surface. DebtReady: the group serves exactly one customer code,
// so it may also receive that customer's debt and VietQR. Ready: its surface
// can reach it now (see GroupReadiness).
type GroupView struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Surface       string   `json:"surface"`
	CustomerCodes []string `json:"customer_codes"`
	DebtReady     bool     `json:"debt_ready"`
	Ready         bool     `json:"ready"`
	channelID     string
	chatID        string
}

// activeGroups are the CRM groups on an active channel of a surface that
// can deliver shipping notices (see RegisterGroupSurface).
func activeGroups(database *gorm.DB, tenant string) *gorm.DB {
	channels := database.Model(&models.Channel{}).Select("id").
		Where("tenant_id = ? AND is_active = ? AND channel_type IN ?", tenant, true, surfaceTypes())
	return database.Model(&models.CRMGroup{}).Where("tenant_id = ? AND channel_id IN (?) AND TRIM(zalo_group_id) <> ''", tenant, channels)
}

func (s *Service) Groups(ctx context.Context, tenant string) ([]GroupView, error) {
	groups, err := loadGroups(s.DB.WithContext(ctx), tenant)
	if err == nil {
		markReadiness(ctx, tenant, groups)
	}
	return groups, err
}

func loadGroups(database *gorm.DB, tenant string) ([]GroupView, error) {
	var groups []models.CRMGroup
	if err := activeGroups(database, tenant).Select("id", "name", "customer_code", "channel_id", "zalo_group_id").Order("name, id").Find(&groups).Error; err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(groups))
	channelIDs := make([]string, 0, len(groups))
	for _, group := range groups {
		ids = append(ids, group.ID)
		channelIDs = append(channelIDs, group.ChannelID)
	}
	var links []models.CRMGroupCustomerCode
	surfaceOf := map[string]string{}
	if len(ids) != 0 {
		if err := database.Where("tenant_id = ? AND group_id IN ?", tenant, ids).Order("customer_code").Find(&links).Error; err != nil {
			return nil, err
		}
		var channels []models.Channel
		if err := database.Select("id", "channel_type").Where("tenant_id = ? AND id IN ?", tenant, channelIDs).Find(&channels).Error; err != nil {
			return nil, err
		}
		for _, channel := range channels {
			surfaceOf[channel.ID] = channel.ChannelType
		}
	}
	codes := make(map[string][]string, len(groups))
	for _, link := range links {
		codes[link.GroupID] = append(codes[link.GroupID], link.CustomerCode)
	}
	result := make([]GroupView, 0, len(groups))
	for _, group := range groups {
		all := uniqueCodes(append([]string{group.CustomerCode}, codes[group.ID]...))
		if len(all) > 0 {
			result = append(result, GroupView{ID: group.ID, Name: group.Name, Surface: surfaceOf[group.ChannelID], CustomerCodes: all,
				DebtReady: len(all) == 1, Ready: true, channelID: group.ChannelID, chatID: group.ZaloGroupID})
		}
	}
	return result, nil
}

func uniqueCodes(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, code := range values {
		code = strings.TrimSpace(code)
		if code != "" && !seen[code] {
			seen[code] = true
			out = append(out, code)
		}
	}
	return out
}

// resolveGroup checks that a group can carry a shipment's notices: it is on
// a notice surface and serves the customer code. A debt notice (money and
// VietQR) also needs a group that serves no other customer.
func resolveGroup(database *gorm.DB, tenant, groupID, code string, debt bool) (models.CRMGroup, error) {
	var group models.CRMGroup
	if err := activeGroups(database, tenant).Where("id = ?", groupID).Take(&group).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return group, errGroup
		}
		return group, err
	}
	values := []string{group.CustomerCode}
	var codes []string
	if err := database.Model(&models.CRMGroupCustomerCode{}).Where("tenant_id = ? AND group_id = ?", tenant, groupID).
		Pluck("customer_code", &codes).Error; err != nil {
		return group, err
	}
	all := uniqueCodes(append(values, codes...))
	if !debt {
		for _, linked := range all {
			if linked == code {
				return group, nil
			}
		}
	}
	if len(all) == 1 && all[0] == code {
		return group, nil
	}
	return group, errGroup
}

func validateAddress(a *Address) bool {
	values := []*string{&a.Name, &a.Phone, &a.Address, &a.Province, &a.District, &a.Ward, &a.Street}
	for _, value := range values {
		*value = strings.TrimSpace(*value)
		if len(*value) > 500 || strings.ContainsAny(*value, "\x00\r\n") {
			return false
		}
	}
	return a.Name != "" && a.Address != "" && a.Province != "" && a.Ward != "" && phone.MatchString(a.Phone)
}

func validateInput(input *Input) error {
	id, err := uuid.Parse(input.RequestID)
	if err != nil || id.Version() != 4 || input.Sandbox == nil {
		return errInvalid
	}
	input.RequestID = id.String()
	input.CustomerCode, input.OrderReference = strings.TrimSpace(input.CustomerCode), strings.TrimSpace(input.OrderReference)
	input.Parcel.Description = strings.TrimSpace(input.Parcel.Description)
	p := input.Parcel
	if input.CustomerCode == "" || len(input.CustomerCode) > 50 || strings.ContainsAny(input.CustomerCode, "\x00\r\n") ||
		!safeRef.MatchString(input.OrderReference) || !validateAddress(&input.Recipient) ||
		p.Description == "" || len(p.Description) > 250 || !validParcelSize(p) {
		return errInvalid
	}
	profile, _ := sourceProfile(input.Provider)
	if (profile.Booking.Sender || input.Sender != (Address{})) && !validateAddress(&input.Sender) {
		return errInvalid
	}
	if profile.Booking.Locations && (!sourceLocated(&input.Sender) || !sourceLocated(&input.Recipient)) {
		return errInvalid
	}
	input.Quote = strings.TrimSpace(input.Quote)
	if profile.Booking.Quotes != (input.Quote != "") || input.Quote != "" && !quoteID.MatchString(input.Quote) {
		return errInvalid
	}
	if input.Provider == "viettelpost" {
		input.Parcel.ServiceCode = strings.TrimSpace(input.Parcel.ServiceCode)
		if !safeRef.MatchString(input.Parcel.ServiceCode) || len(input.Parcel.ServiceCode) > 20 ||
			input.Sender.ProvinceID <= 0 || input.Sender.WardID <= 0 || input.Recipient.ProvinceID <= 0 || input.Recipient.WardID <= 0 ||
			input.Sender.DistrictID < 0 || input.Recipient.DistrictID < 0 ||
			len(input.Sender.Address) > 150 || len(input.Recipient.Address) > 150 {
			return errInvalid
		}
	}
	if input.Provider == "vnpost" {
		input.Parcel.ServiceCode = strings.TrimSpace(input.Parcel.ServiceCode)
		if !validToken(input.Parcel.ServiceCode) || len(input.Parcel.ServiceCode) > 20 {
			return errInvalid
		}
		for _, address := range []Address{input.Sender, input.Recipient} {
			if !validToken(address.ProvinceCode) || !validToken(address.WardCode) ||
				len(address.ProvinceCode) > 20 || len(address.WardCode) > 20 ||
				address.DistrictCode != "" && (!validToken(address.DistrictCode) || len(address.DistrictCode) > 20) {
				return errInvalid
			}
		}
	}
	return nil
}

// validParcelSize: weight up to 50 kg, sides up to 2 m, declared value up
// to 5 million ₫.
func validParcelSize(p Parcel) bool {
	return p.WeightGrams >= 1 && p.WeightGrams <= 50000 && p.LengthCM >= 1 && p.WidthCM >= 1 && p.HeightCM >= 1 &&
		p.LengthCM <= 200 && p.WidthCM <= 200 && p.HeightCM <= 200 && p.DeclaredValue >= 0 && p.DeclaredValue <= 5000000
}

// sourceLocated: the address carries the source's own province and ward
// codes (2-level addresses: no district).
func sourceLocated(a *Address) bool {
	a.ProvinceCode, a.WardCode = strings.TrimSpace(a.ProvinceCode), strings.TrimSpace(a.WardCode)
	return locationCode.MatchString(a.ProvinceCode) && locationCode.MatchString(a.WardCode) && strings.TrimSpace(a.DistrictCode) == ""
}

func (s *Service) List(ctx context.Context, tenant, reference string) ([]models.DropshipShipment, error) {
	rows := make([]models.DropshipShipment, 0)
	reference = strings.TrimSpace(reference)
	if len(reference) > 100 {
		return rows, errInvalid
	}
	query := s.DB.WithContext(ctx).Where("tenant_id = ?", tenant)
	limit := 250
	if reference != "" {
		query = query.Where(
			"order_code = ? OR order_reference = ? OR client_ref = ? OR carrier_reference = ? OR carrier_code = ? OR tracking_code = ?",
			reference, reference, reference, reference, reference, reference,
		)
		limit = 25
	}
	err := query.Order("created_at DESC, id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

// TenantConnected reports a tenant that has saved a carrier connection. Like
// KiotViet and SePay, shipping needs no switch: once a company connects a
// carrier, its webhooks, notices and the AI shipment tool run. The accounting
// tenant the server names counts as connected.
func TenantConnected(tenant string) bool {
	return tenantConnected(cqadb.DB, tenant)
}

// AccountingTenant exposes the accounting preference to the tenant UI.
// Booking and voucher writes check the setting on the server independently.
func AccountingTenant(tenant string) bool {
	settings, err := loadAccountingSettings(context.Background(), cqadb.DB, tenant)
	return err == nil && settings.Enabled
}

func tenantConnected(database *gorm.DB, tenant string) bool {
	if bbiProductionTenant(tenant) {
		return true
	}
	if database == nil || strings.TrimSpace(tenant) == "" {
		return false
	}
	var ids []string
	err := database.Model(&models.DropshipConnection{}).Where("tenant_id = ?", tenant).Limit(1).Pluck("id", &ids).Error
	return err == nil && len(ids) > 0
}

// Identifies the legacy installation for settings fallback and tool visibility.
func bbiProductionTenant(tenant string) bool {
	configured := strings.TrimSpace(os.Getenv("CQA_DROPSHIP_BBI_TENANT_ID"))
	id, err := uuid.Parse(configured)
	return err == nil && id != uuid.Nil && strings.EqualFold(id.String(), tenant)
}

// A definitive refusal can be retried under a new billing mode only while
// there is no shipment or financial commitment to move between modes.
func canSwitchRejectedBookingMode(row models.DropshipShipment, next string) bool {
	return row.State == "rejected" && row.Origin == "cqa" && !row.Sandbox &&
		(row.DebtState == trackingOnly && next == "awaiting_fee" || row.DebtState == "awaiting_fee" && next == trackingOnly) &&
		row.CarrierCode == "" && row.CarrierKey == nil && row.CarrierFee == nil && !row.FeeReview &&
		row.ExpenseRef == nil && row.ReceiptRef == nil && row.PaymentRef == nil && row.DebtAmount == 0 && row.DebtERPID == 0
}

func (s *Service) Create(ctx context.Context, tenant, user string, input Input) (models.DropshipShipment, error) {
	var row models.DropshipShipment
	if !canCreate(input.Provider) {
		return row, errProvider
	}
	if err := validateInput(&input); err != nil {
		return row, err
	}
	if err := s.settleAbandoned(ctx, tenant, input); err != nil {
		return row, err
	}
	var accounting accountingScope
	var accountingErr error
	var bill bool
	if !*input.Sandbox {
		settings, err := s.AccountingSettings(ctx, tenant)
		if err != nil {
			return row, err
		}
		bill = settings.Enabled
		if bill && (input.ExpectedAccounting == nil || *input.ExpectedAccounting) {
			accounting, accountingErr = prepareAccounting(ctx, s.DB, tenant, s.Key)
		}
	}
	var connection models.DropshipConnection
	var token string
	var send bool
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serializes booking admission against a change of shop or environment.
		// An aggregator keeps both environments on, so the request names one.
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND provider = ? AND enabled = ? AND sandbox = ?", tenant, input.Provider, true, *input.Sandbox).Take(&connection).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			var other int64
			if err := tx.Model(&models.DropshipConnection{}).Where("tenant_id = ? AND provider = ? AND enabled = ?", tenant, input.Provider, true).
				Count(&other).Error; err != nil {
				return err
			}
			if other != 0 {
				return &Fault{409, "carrier_environment_changed"}
			}
			return errConnect
		}
		if err != nil {
			return err
		}
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND ((sandbox = ? AND order_reference = ?) OR request_id = ?)", tenant, connection.Sandbox, input.OrderReference, input.RequestID).Take(&row).Error
		exists := err == nil
		if exists && (row.OrderReference != input.OrderReference ||
			row.Provider != input.Provider || row.ConnectionID != connection.ID || row.CRMGroupID != input.CRMGroupID || row.CustomerCode != input.CustomerCode) {
			return errReference
		}
		if exists {
			if row.State != "rejected" {
				return nil
			}
			if len(detailCodes(row, detailCancelPending)) != 0 {
				return errCancelPending
			}
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		// The customer code ties the shipment to a customer. A group is only
		// where its notices go, on whichever surface the group lives.
		var group models.CRMGroup
		if input.CRMGroupID != "" {
			if group, err = resolveGroup(tx, tenant, input.CRMGroupID, input.CustomerCode, false); err != nil {
				return err
			}
		}
		if !connection.Sandbox {
			// Do not switch billing modes between ERP preflight and reservation.
			enabled, err := accountingEnabledLocked(ctx, tx, tenant)
			if err != nil {
				return err
			}
			if enabled != bill || input.ExpectedAccounting != nil && *input.ExpectedAccounting != enabled {
				return &Fault{409, "dropship_accounting_changed"}
			}
		}
		if bill {
			known, err := knownCustomer(tx, tenant, input.CustomerCode)
			if err != nil {
				return err
			}
			if !known {
				return errCustomerUnknown
			}
			if group.ID != "" && crmowners.ChatHidesPrices(ctx, tx, tenant, group.ChannelID, group.ZaloGroupID) {
				return &Fault{409, "debt_group_hides_prices"}
			}
			if accountingErr != nil || checkAccountingScope(ctx, tx, tenant, s.Key, accounting) != nil {
				return &Fault{409, "dropship_erp_required"}
			}
			if _, err := paymentAccount(tx, tenant); err != nil {
				return err
			}
		}
		token, err = s.carrierToken(connection)
		if err != nil {
			return errConnect
		}
		send = true
		debtState := "awaiting_fee"
		if !connection.Sandbox && !bill {
			debtState = trackingOnly
		}
		if exists {
			if row.ZaloGroupID != group.ZaloGroupID || row.ChannelID != group.ChannelID {
				return errGroup
			}
			fields := map[string]any{"state": "creating"}
			if row.AccountingBranch != accounting.Branch || row.AccountingScope != accounting.Fingerprint || row.DebtState != debtState {
				if !canSwitchRejectedBookingMode(row, debtState) {
					return &Fault{409, "dropship_erp_required"}
				}
				fields["accounting_scope"], fields["accounting_branch"] = accounting.Fingerprint, accounting.Branch
				fields["debt_state"] = debtState
			}
			return tx.Model(&row).Updates(fields).Error
		}
		row = models.DropshipShipment{
			ID: uuid.NewString(), TenantID: tenant, ConnectionID: connection.ID, RequestID: input.RequestID, ClientRef: "DS" + strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:24]), Sandbox: connection.Sandbox,
			OrderReference: input.OrderReference, Provider: input.Provider, CRMGroupID: group.ID, ChannelID: group.ChannelID,
			ZaloGroupID: group.ZaloGroupID, CustomerCode: input.CustomerCode, CreatedBy: user, State: "creating", DebtState: debtState,
			AccountingBranch: accounting.Branch, AccountingScope: accounting.Fingerprint,
		}
		return tx.Create(&row).Error
	})
	if err != nil || !send {
		return row, err
	}
	order, carrierErr := s.createOrder(ctx, connection, token, row.ClientRef, input)
	// The booking can have succeeded even if the request disconnected. Persist
	// the result with a separate bounded context to retain its reference.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if carrierErr == nil {
		if order.Details == nil {
			order.Details = map[string]any{}
		}
		order.Details[detailRejection] = nil // an earlier refusal no longer applies
		updated, err := s.syncCarrier(persistCtx, row, order, true, nil)
		if errors.Is(err, errBusy) {
			return s.shipment(persistCtx, tenant, row.ID)
		}
		if err == nil {
			// Keep the confirmed booking even when its first fee read is late.
			// Subsequent callbacks or a refresh can supply the missing charge.
			if profile, _ := sourceProfile(row.Provider); profile.readBackAfterCreate {
				readCtx, stopRead := context.WithTimeout(ctx, 7*time.Second)
				verified, lookupErr := s.Refresh(readCtx, tenant, row.ID, "")
				stopRead()
				if lookupErr == nil {
					return verified, nil
				}
			}
			return updated, nil
		}
	}
	row.State = "unconfirmed"
	if errors.Is(carrierErr, errCarrierRejected) {
		row.State = "rejected"
	}
	// The carrier's reason stays on the shipment for staff to read.
	details := map[string]any{detailRejection: nil}
	if row.State == "rejected" {
		details[detailRejection] = rejectionReason(carrierErr)
	}
	var abandoned *abandonedBooking
	if errors.As(carrierErr, &abandoned) {
		details[detailAbandoned] = withCode(abandonedCodes(row), abandoned.Code, true)
		details[detailCancelPending] = withCode(detailCodes(row, detailCancelPending), abandoned.Code, false)
	}
	fields := map[string]any{"state": row.State}
	if merged, changed := mergeDetails(row.Details, details); changed {
		fields["details"] = merged
	}
	result := s.DB.WithContext(persistCtx).Model(&row).Where("state = ? AND version = ?", "creating", row.Version).Updates(fields)
	if result.Error != nil {
		return row, result.Error
	}
	if abandoned != nil && result.RowsAffected != 1 {
		// Callbacks wait while a booking is in flight, so only a booking
		// slower than that wait gets here.
		log.Printf("[dropship] shipment %s changed during an abandoned %s booking; left for staff", row.ID, row.Provider)
	}
	current, err := s.shipment(persistCtx, tenant, row.ID)
	if err != nil || abandoned == nil || result.RowsAffected != 1 {
		return current, err
	}
	// The attempt is on record, so a callback about it cannot pass for this
	// shipment; now cancel it at the source. One that fails is cancelled
	// again before the next try.
	_ = s.cancelAbandoned(persistCtx, current)
	return s.shipment(persistCtx, tenant, row.ID)
}

func (s *Service) shipment(ctx context.Context, tenant, id string) (models.DropshipShipment, error) {
	var row models.DropshipShipment
	err := s.DB.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenant, id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return row, errMissing
	}
	return row, err
}

func validCarrierOrder(order CarrierOrder) bool {
	return order.Code != "" && len(order.Code) <= 100 && !strings.ContainsAny(order.Code, "\r\n\x00") &&
		len(order.Status) <= 100 && !strings.ContainsAny(order.Status, "\r\n\x00") &&
		(order.Fee == nil || *order.Fee >= 0 && *order.Fee <= 9999999999999)
}

// A changed carrier charge requires a finance decision before another accounting
// or QR action. Preserve the original job and its ERP document for that decision.
func needsCarrierFeeReview(row models.DropshipShipment, order CarrierOrder) bool {
	if row.Sandbox || row.FeeReview {
		return false
	}
	if order.BillingTermsMismatch || cancelledShipment(row.Provider, order.Status) || cancelledShipment(row.Provider, row.CarrierStatus) ||
		voidStatus(row.Provider, order.Status) {
		return true
	}
	return row.DebtState != "awaiting_fee" && order.Fee != nil && row.CarrierFee != nil && *order.Fee != *row.CarrierFee
}

func viettelTerminal(status string) bool {
	switch status {
	case "101", "107", "201", "501", "503", "504":
		return true
	}
	return false
}

func (s *Service) Refresh(ctx context.Context, tenant, id, hint string) (models.DropshipShipment, error) {
	row, err := s.shipment(ctx, tenant, id)
	if err != nil {
		return row, err
	}
	if awaitingBookingResponse(row) {
		return row, errBusy
	}
	var connection models.DropshipConnection
	if err := s.DB.WithContext(ctx).Where("id = ? AND tenant_id = ?", row.ConnectionID, tenant).Take(&connection).Error; err != nil {
		return row, errConnect
	}
	code := row.CarrierCode
	if code == "" {
		code = hint
	}
	ref := row.ClientRef
	if row.Origin == carrierOrigin {
		ref = row.CarrierReference
	}
	order, err := s.lookupOrder(ctx, connection, ref, code, abandonedCodes(row)...)
	if err != nil {
		return row, errLookup
	}
	return s.syncCarrier(ctx, row, order, false, &connection)
}

// paymentAccount is the account dropship fees are collected on: the VietQR
// profile chosen for dropship in the Cloudify order settings, else the
// receipt account.
func paymentAccount(database *gorm.DB, tenant string) (cloudifyorders.PaymentAccount, error) {
	settings, err := cloudifyorders.LoadSettings(database, tenant)
	if err != nil {
		return cloudifyorders.PaymentAccount{}, err
	}
	account := settings.PaymentProfileConfig.DropshipAccount()
	if err := account.Validate(); err != nil {
		return cloudifyorders.PaymentAccount{}, errBank
	}
	return account, nil
}
