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
	errKiotVietBranchInUse   = errors.New("KiotViet branch is already assigned")
)

type kiotVietAdminClient interface {
	Verify(context.Context, kiotviet.Credentials) (int64, error)
	ListBranches(context.Context, kiotviet.Credentials) ([]kiotviet.Branch, error)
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

func (a kiotVietAdmin) ListBranches(c *gin.Context) {
	ctx := c.Request.Context()
	database := db.DB.WithContext(ctx)
	tenantID := middleware.GetTenantID(c)
	var customer models.ZaloCustomer
	if id := c.Query("customer_id"); id != "" {
		if err := database.Select("kiotviet_branch_id", "kiotviet_branch_retailer_id").Take(&customer,
			"tenant_id = ? AND id = ? AND status = ?", tenantID, id, "approved").Error; err != nil {
			respondKiotVietCustomerWriteError(c, err)
			return
		}
	}
	var connection models.KiotVietConnection
	if err := database.Take(&connection, "tenant_id = ?", tenantID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			respondKiotVietError(c, http.StatusConflict, "kiotviet_not_connected")
		} else {
			respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
		}
		return
	}
	creds, err := kiotVietCredentials(connection, a.key)
	if err != nil {
		respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
		return
	}
	branches, err := a.client.ListBranches(ctx, creds)
	if err != nil {
		respondKiotVietAPIError(c, err)
		return
	}
	var assignedBranchID int64
	if customer.KiotVietBranchRetailerID == connection.RetailerID {
		for _, branch := range branches {
			if branch.ID == customer.KiotVietBranchID {
				assignedBranchID = branch.ID
				break
			}
		}
	}
	c.JSON(http.StatusOK, gin.H{"branches": branches, "revision": connection.Revision, "assigned_branch_id": assignedBranchID})
}

func (a kiotVietAdmin) UpdateCustomer(c *gin.Context) {
	ctx := c.Request.Context()
	database := db.DB.WithContext(ctx)
	tenantID := middleware.GetTenantID(c)
	customerID := c.Param("id")
	var req struct {
		NeedsManagement *bool  `json:"needs_management"`
		BranchID        *int64 `json:"kiotviet_branch_id"`
		BranchRevision  string `json:"kiotviet_branch_revision"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	if err := c.ShouldBindJSON(&req); err != nil || req.NeedsManagement == nil {
		respondKiotVietError(c, http.StatusBadRequest, "invalid_request")
		return
	}
	req.BranchRevision = strings.TrimSpace(req.BranchRevision)
	var branchID int64
	if req.BranchID != nil {
		branchID = *req.BranchID
	}
	if branchID < 0 {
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
		branchID = 0
	}
	var connection models.KiotVietConnection
	var branch kiotviet.Branch
	if branchID > 0 {
		if req.BranchRevision == "" {
			respondKiotVietError(c, http.StatusConflict, "kiotviet_configuration_changed")
			return
		}
		err := database.Take(&connection, "tenant_id = ?", tenantID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			respondKiotVietError(c, http.StatusConflict, "kiotviet_not_connected")
			return
		}
		if err != nil {
			respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
			return
		}
		if req.BranchRevision != connection.Revision {
			respondKiotVietError(c, http.StatusConflict, "kiotviet_configuration_changed")
			return
		}
		creds, err := kiotVietCredentials(connection, a.key)
		if err != nil {
			respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
			return
		}
		branches, err := a.client.ListBranches(ctx, creds)
		if err != nil {
			respondKiotVietAPIError(c, err)
			return
		}
		for _, candidate := range branches {
			if candidate.ID == branchID {
				branch = candidate
				break
			}
		}
		if branch.ID <= 0 {
			respondKiotVietError(c, http.StatusUnprocessableEntity, "kiotviet_branch_not_found")
			return
		}
	}
	var saved models.ZaloCustomer
	err = database.Transaction(func(tx *gorm.DB) error {
		if branchID > 0 {
			var current models.KiotVietConnection
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("revision", "retailer_id").
				Take(&current, "tenant_id = ?", tenantID).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if current.Revision != connection.Revision || current.Revision != req.BranchRevision || current.RetailerID != connection.RetailerID {
				return errKiotVietConfigChanged
			}
		}
		// Serialize with approval changes and allow writing the same value again.
		customer := tx.Where("tenant_id = ? AND id = ? AND status = ?", tenantID, customerID, "approved")
		if err := customer.Session(&gorm.Session{}).Clauses(clause.Locking{Strength: "UPDATE"}).Take(&saved).Error; err != nil {
			return err
		}
		currentInheritance, err := db.ManagedViaGroupCustomerIDs(tx, tenantID, []string{customerID})
		if err != nil {
			return err
		}
		managed := *req.NeedsManagement || currentInheritance[customerID]
		if branchID > 0 && !managed {
			return errKiotVietConfigChanged
		}
		inherited = currentInheritance
		if branchID > 0 {
			var existing models.ZaloCustomer
			err := tx.Select("id").Take(&existing,
				"tenant_id = ? AND kiotviet_branch_retailer_id = ? AND kiotviet_branch_id = ? AND id <> ?",
				tenantID, connection.RetailerID, branchID, customerID).Error
			if err == nil {
				return errKiotVietBranchInUse
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		updates := map[string]any{"needs_management": *req.NeedsManagement}
		if req.BranchID != nil || !managed {
			saved.KiotVietBranchID = branch.ID
			saved.KiotVietBranchName = branch.Name
			saved.KiotVietBranchCode = branch.Code
			updates["kiotviet_branch_id"] = branch.ID
			updates["kiotviet_branch_name"] = branch.Name
			updates["kiotviet_branch_code"] = branch.Code
			updates["kiotviet_branch_retailer_id"] = connection.RetailerID
		}
		return customer.Model(&models.ZaloCustomer{}).Updates(updates).Error
	})
	if err != nil {
		respondKiotVietCustomerWriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"needs_management": *req.NeedsManagement, "managed_via_group": inherited[customerID],
		"kiotviet_branch_id": saved.KiotVietBranchID, "kiotviet_branch_name": saved.KiotVietBranchName, "kiotviet_branch_code": saved.KiotVietBranchCode,
	})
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
	case errors.Is(err, errKiotVietBranchInUse):
		respondKiotVietError(c, http.StatusConflict, "kiotviet_branch_in_use")
	default:
		respondKiotVietError(c, http.StatusInternalServerError, "kiotviet_unavailable")
	}
}
