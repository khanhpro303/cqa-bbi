package handlers

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/kiotviet"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	kiotVietClient           = kiotviet.NewClient()
	kiotVietRetailerPattern  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,99}$`)
	errKiotVietConfigChanged = errors.New("KiotViet connection changed")
)

type kiotVietAdminClient interface {
	Verify(context.Context, kiotviet.Credentials) (int64, error)
	LookupCustomer(context.Context, kiotviet.Credentials, string) (int64, error)
}

type kiotVietAdmin struct {
	key    string
	client kiotVietAdminClient
}

func NewKiotVietAdmin(cfg *config.Config) kiotVietAdmin {
	return kiotVietAdmin{key: cfg.EncryptionKey, client: kiotVietClient}
}

type kiotVietConnectionStatus struct {
	Connected  bool       `json:"connected"`
	Retailer   string     `json:"retailer,omitempty"`
	ClientID   string     `json:"client_id,omitempty"`
	VerifiedAt *time.Time `json:"verified_at,omitempty"`
}

func kiotVietStatus(connection models.KiotVietConnection) kiotVietConnectionStatus {
	if connection.RetailerID <= 0 {
		return kiotVietConnectionStatus{}
	}
	return kiotVietConnectionStatus{
		Connected: true, Retailer: connection.Retailer, ClientID: connection.ClientID, VerifiedAt: &connection.VerifiedAt,
	}
}

func (a kiotVietAdmin) Get(c *gin.Context) {
	var connection models.KiotVietConnection
	err := db.DB.WithContext(c.Request.Context()).Take(&connection, "tenant_id = ?", middleware.GetTenantID(c)).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
		return
	}
	c.JSON(http.StatusOK, kiotVietStatus(connection))
}

func (a kiotVietAdmin) Test(c *gin.Context) {
	a.verifyConnection(c, false)
}

func (a kiotVietAdmin) Save(c *gin.Context) {
	a.verifyConnection(c, true)
}

func (a kiotVietAdmin) verifyConnection(c *gin.Context, save bool) {
	ctx := c.Request.Context()
	database := db.DB.WithContext(ctx)
	tenantID := middleware.GetTenantID(c)
	var req struct {
		Retailer     string `json:"retailer"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		respondKiotVietError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	req.Retailer = strings.ToLower(strings.TrimSpace(req.Retailer))
	req.ClientID = strings.TrimSpace(req.ClientID)
	req.ClientSecret = strings.TrimSpace(req.ClientSecret)
	if !kiotVietRetailerPattern.MatchString(req.Retailer) || req.ClientID == "" || len(req.ClientID) > 255 ||
		len(req.ClientSecret) > 1024 {
		respondKiotVietError(c, http.StatusBadRequest, "invalid_request")
		return
	}

	var previous models.KiotVietConnection
	err := database.Take(&previous, "tenant_id = ?", tenantID).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
		return
	}
	creds := kiotviet.Credentials{Retailer: req.Retailer, ClientID: req.ClientID, ClientSecret: req.ClientSecret}
	if creds.ClientSecret == "" {
		if previous.Revision == "" || previous.Retailer != req.Retailer || previous.ClientID != req.ClientID {
			respondKiotVietError(c, http.StatusBadRequest, "invalid_request")
			return
		}
		creds, err = kiotVietCredentials(previous, a.key)
		if err != nil {
			respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
			return
		}
	}
	retailerID, err := a.client.Verify(ctx, creds)
	if err != nil || retailerID <= 0 {
		respondKiotVietAPIError(c, err)
		return
	}
	connection := models.KiotVietConnection{
		TenantID: tenantID, Retailer: creds.Retailer, RetailerID: retailerID, ClientID: creds.ClientID,
		Revision: pkg.NewUUID(), VerifiedAt: time.Now().UTC(),
	}
	if save {
		connection.ClientSecretEncrypted, err = pkg.Encrypt([]byte(creds.ClientSecret), a.key)
		if err != nil {
			respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
			return
		}
		if err := saveKiotVietConnection(database, previous.Revision, connection); err != nil {
			if errors.Is(err, errKiotVietConfigChanged) {
				respondKiotVietError(c, http.StatusConflict, "kiotviet_configuration_changed")
			} else {
				respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
			}
			return
		}
	}
	c.JSON(http.StatusOK, kiotVietStatus(connection))
}

func saveKiotVietConnection(database *gorm.DB, previousRevision string, connection models.KiotVietConnection) error {
	if previousRevision == "" {
		err := database.Create(&connection).Error
		var duplicate *mysql.MySQLError
		if errors.Is(err, gorm.ErrDuplicatedKey) || (errors.As(err, &duplicate) && duplicate.Number == 1062) {
			return errKiotVietConfigChanged
		}
		return err
	}
	result := database.Model(&models.KiotVietConnection{}).
		Where("tenant_id = ? AND revision = ?", connection.TenantID, previousRevision).
		Updates(map[string]any{
			"retailer": connection.Retailer, "retailer_id": connection.RetailerID, "client_id": connection.ClientID,
			"client_secret_encrypted": connection.ClientSecretEncrypted, "verified_at": connection.VerifiedAt, "revision": connection.Revision,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errKiotVietConfigChanged
	}
	return nil
}

func (a kiotVietAdmin) Disconnect(c *gin.Context) {
	err := db.DB.WithContext(c.Request.Context()).
		Delete(&models.KiotVietConnection{}, "tenant_id = ?", middleware.GetTenantID(c)).Error
	if err != nil {
		respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
		return
	}
	c.JSON(http.StatusOK, kiotVietConnectionStatus{})
}

func (a kiotVietAdmin) UpdateCustomer(c *gin.Context) {
	ctx := c.Request.Context()
	database := db.DB.WithContext(ctx)
	tenantID := middleware.GetTenantID(c)
	customerID := c.Param("id")
	var req struct {
		NeedsManagement *bool  `json:"needs_management"`
		CustomerCode    string `json:"kiotviet_customer_code"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&req); err != nil || req.NeedsManagement == nil {
		respondKiotVietError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	code := strings.TrimSpace(req.CustomerCode)
	if len(code) > 100 {
		respondKiotVietError(c, http.StatusBadRequest, "invalid_request")
		return
	}

	var approved models.ZaloCustomer
	if err := database.Select("id").Take(&approved, "tenant_id = ? AND id = ? AND status = ?", tenantID, customerID, "approved").Error; err != nil {
		respondKiotVietCustomerWriteError(c, err)
		return
	}
	inherited, err := db.ManagedViaGroupCustomerIDs(database, tenantID, []string{customerID})
	if err != nil {
		respondKiotVietCustomerWriteError(c, err)
		return
	}
	if !*req.NeedsManagement && !inherited[customerID] {
		code = ""
	}
	var connection models.KiotVietConnection
	var kiotCustomerID int64
	if code != "" {
		err := database.Take(&connection, "tenant_id = ?", tenantID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			respondKiotVietError(c, http.StatusConflict, "kiotviet_not_connected")
			return
		}
		if err != nil {
			respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
			return
		}
		creds, err := kiotVietCredentials(connection, a.key)
		if err != nil {
			respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
			return
		}
		kiotCustomerID, err = a.client.LookupCustomer(ctx, creds, code)
		if err != nil || kiotCustomerID <= 0 {
			respondKiotVietAPIError(c, err)
			return
		}
	}
	err = database.Transaction(func(tx *gorm.DB) error {
		if code != "" {
			var current models.KiotVietConnection
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("revision").
				Take(&current, "tenant_id = ?", tenantID).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if current.Revision != connection.Revision {
				return errKiotVietConfigChanged
			}
		}
		// Serialize with approval changes and allow writing the same value again.
		customer := tx.Where("tenant_id = ? AND id = ? AND status = ?", tenantID, customerID, "approved")
		var current models.ZaloCustomer
		if err := customer.Session(&gorm.Session{}).Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Take(&current).Error; err != nil {
			return err
		}
		currentInheritance, err := db.ManagedViaGroupCustomerIDs(tx, tenantID, []string{customerID})
		if err != nil {
			return err
		}
		if code != "" && !*req.NeedsManagement && !currentInheritance[customerID] {
			return errKiotVietConfigChanged
		}
		inherited = currentInheritance
		return customer.Model(&models.ZaloCustomer{}).Updates(map[string]any{
			"needs_management": *req.NeedsManagement, "kiotviet_customer_code": code,
			"kiotviet_customer_id": kiotCustomerID, "kiotviet_retailer_id": connection.RetailerID,
		}).Error
	})
	if err != nil {
		respondKiotVietCustomerWriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"needs_management": *req.NeedsManagement, "managed_via_group": inherited[customerID], "kiotviet_customer_code": code})
}

func kiotVietCredentials(connection models.KiotVietConnection, key string) (kiotviet.Credentials, error) {
	secret, err := pkg.Decrypt(connection.ClientSecretEncrypted, key)
	if err != nil {
		return kiotviet.Credentials{}, err
	}
	return kiotviet.Credentials{Retailer: connection.Retailer, ClientID: connection.ClientID, ClientSecret: string(secret), RetailerID: connection.RetailerID}, nil
}

func respondKiotVietError(c *gin.Context, status int, code string) {
	c.JSON(status, gin.H{"error": code})
}

func respondKiotVietAPIError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, kiotviet.ErrCredentials), errors.Is(err, kiotviet.ErrScope):
		respondKiotVietError(c, http.StatusUnprocessableEntity, "kiotviet_invalid_credentials")
	case errors.Is(err, kiotviet.ErrNotFound):
		respondKiotVietError(c, http.StatusUnprocessableEntity, "kiotviet_customer_not_found")
	case errors.Is(err, kiotviet.ErrInvalidInput):
		respondKiotVietError(c, http.StatusBadRequest, "invalid_request")
	default:
		respondKiotVietError(c, http.StatusBadGateway, "kiotviet_unavailable")
	}
}

func respondKiotVietCustomerWriteError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		respondKiotVietError(c, http.StatusNotFound, "customer_not_found")
	case errors.Is(err, errKiotVietConfigChanged):
		respondKiotVietError(c, http.StatusConflict, "kiotviet_configuration_changed")
	default:
		respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
	}
}
