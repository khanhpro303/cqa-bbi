package handlers

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A company's own banner photos, shown on its dashboard and its card in the
// company list. The list lives in one setting and the files under the tenant's
// folder, so deleting the tenant removes both. A company without photos shows a
// placeholder.
const (
	tenantBannersKey       = "banner_images"
	maxTenantBanners       = 8
	maxTenantBannerBytes   = 10 << 20
	maxTenantBannerPixels  = 20_000_000
	tenantBannerFullSide   = 2560
	tenantBannerCardSide   = 1600
	tenantBannerTinySide   = 48
	defaultBannerOffset    = 50
	tenantBannersDirectory = "banners"
)

// Variable so tests can write elsewhere.
var tenantFilesRoot = "/var/lib/cqa/files"

var (
	errTooManyBanners = errors.New("too_many_banners")
	errBannersChanged = errors.New("banners_changed")
	errInvalidBanner  = errors.New("invalid_image")
	errBannerTooLarge = errors.New("image_too_large")
	errBannerNotFound = errors.New("banner_not_found")
	tenantBannerSizes = map[string]int{"full": tenantBannerFullSide, "card": tenantBannerCardSide}
)

// TenantBanner is one photo in display order; the first is the cover.
type TenantBanner struct {
	ID string `json:"id"`
	// Offset is the vertical focal point in percent.
	Offset float64 `json:"offset"`
	// Tiny is a 48px data URL: an instant placeholder while the photo loads.
	Tiny string `json:"tiny"`
}

func parseTenantBanners(raw string) []TenantBanner {
	banners := []TenantBanner{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &banners); err != nil {
			return []TenantBanner{}
		}
	}
	return banners
}

// loadTenantBanners returns an entry for every requested tenant.
func loadTenantBanners(tx *gorm.DB, tenantIDs ...string) (map[string][]TenantBanner, error) {
	result := make(map[string][]TenantBanner, len(tenantIDs))
	for _, id := range tenantIDs {
		result[id] = []TenantBanner{}
	}
	var rows []models.AppSetting
	err := tx.Select("tenant_id", "value_plain").
		Where("tenant_id IN ? AND setting_key = ?", tenantIDs, tenantBannersKey).Find(&rows).Error
	if err != nil {
		return result, err
	}
	for _, row := range rows {
		result[row.TenantID] = parseTenantBanners(row.ValuePlain)
	}
	return result, nil
}

func changeTenantBanners(c *gin.Context, change func([]TenantBanner) ([]TenantBanner, error)) ([]TenantBanner, error) {
	var next []TenantBanner
	err := db.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) (err error) {
		next, err = editTenantBanners(tx, middleware.GetTenantID(c), change)
		return err
	})
	return next, err
}

// editTenantBanners applies one edit under a lock on the tenant row, so two
// admins editing at once cannot drop each other's photos.
func editTenantBanners(tx *gorm.DB, tenantID string, change func([]TenantBanner) ([]TenantBanner, error)) ([]TenantBanner, error) {
	var tenant models.Tenant
	if err := tx.Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", tenantID).Take(&tenant).Error; err != nil {
		return nil, err
	}
	current, err := loadTenantBanners(tx, tenantID)
	if err != nil {
		return nil, err
	}
	next, err := change(current[tenantID])
	if err != nil {
		return nil, err
	}
	value, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	return next, tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "setting_key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value_plain", "updated_at"}),
	}).Create(&models.AppSetting{
		ID: pkg.NewUUID(), TenantID: tenantID, SettingKey: tenantBannersKey,
		ValuePlain: string(value), CreatedAt: now, UpdatedAt: now,
	}).Error
}

func writeTenantBanners(c *gin.Context, status int, banners []TenantBanner, err error) {
	switch {
	case err == nil:
		c.JSON(status, gin.H{"banners": banners})
	case errors.Is(err, errTooManyBanners), errors.Is(err, errBannersChanged):
		// The current list lets the page catch up without a reload.
		body := gin.H{"error": err.Error()}
		tenantID := middleware.GetTenantID(c)
		if current, loadErr := loadTenantBanners(db.DB, tenantID); loadErr == nil {
			body["banners"] = current[tenantID]
		}
		c.JSON(http.StatusConflict, body)
	case errors.Is(err, errBannerNotFound), errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": errBannerNotFound.Error()})
	default:
		log.Printf("tenant banners: tenant=%s: %v", middleware.GetTenantID(c), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "banner_save_failed"})
	}
}

func logTenantBanners(c *gin.Context, action, bannerID string) {
	db.LogActivity(middleware.GetTenantID(c), middleware.GetUserID(c), middleware.GetUserEmail(c), action, "settings", bannerID, "", "", c.ClientIP())
}

func tenantBannerPath(tenantID, bannerID, size string) string {
	return filepath.Join(tenantFilesRoot, tenantID, tenantBannersDirectory, bannerID+"-"+size+".jpg")
}

func removeTenantBannerFiles(tenantID, bannerID string) {
	for size := range tenantBannerSizes {
		if err := os.Remove(tenantBannerPath(tenantID, bannerID, size)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("tenant banners: remove %s/%s: %v", tenantID, bannerID, err)
		}
	}
}

// UploadTenantBanner adds the photo in the "image" field to the end of the list.
func UploadTenantBanner(c *gin.Context) {
	tenantID := middleware.GetTenantID(c)
	photo, ok := readPhotoUpload(c, maxTenantBannerPixels)
	if !ok {
		return
	}

	banner, err := storeTenantBanner(tenantID, photo, defaultBannerOffset)
	if err != nil {
		writeTenantBanners(c, 0, nil, err)
		return
	}

	banners, err := changeTenantBanners(c, func(current []TenantBanner) ([]TenantBanner, error) {
		if len(current) >= maxTenantBanners {
			return nil, errTooManyBanners
		}
		return append(current, banner), nil
	})
	if err != nil {
		removeTenantBannerFiles(tenantID, banner.ID)
	} else {
		logTenantBanners(c, "banner.uploaded", banner.ID)
	}
	writeTenantBanners(c, http.StatusCreated, banners, err)
}

// UpdateTenantBanners saves the order and crop of the existing photos. It never
// adds or removes one: a stale list gets 409 instead of undoing someone's edit.
func UpdateTenantBanners(c *gin.Context) {
	var req struct {
		Banners []struct {
			ID     string  `json:"id"`
			Offset float64 `json:"offset"`
		} `json:"banners"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	banners, err := changeTenantBanners(c, func(current []TenantBanner) ([]TenantBanner, error) {
		if len(req.Banners) != len(current) {
			return nil, errBannersChanged
		}
		next := make([]TenantBanner, 0, len(current))
		for _, wanted := range req.Banners {
			i := slices.IndexFunc(current, func(b TenantBanner) bool { return b.ID == wanted.ID })
			if i < 0 || slices.ContainsFunc(next, func(b TenantBanner) bool { return b.ID == wanted.ID }) {
				return nil, errBannersChanged
			}
			banner := current[i]
			banner.Offset = clampBannerOffset(wanted.Offset)
			next = append(next, banner)
		}
		return next, nil
	})
	writeTenantBanners(c, http.StatusOK, banners, err)
}

// DeleteTenantBanner removes one photo, the last one included.
func DeleteTenantBanner(c *gin.Context) {
	bannerID := c.Param("bannerId")
	banners, err := changeTenantBanners(c, func(current []TenantBanner) ([]TenantBanner, error) {
		next := slices.DeleteFunc(slices.Clone(current), func(b TenantBanner) bool { return b.ID == bannerID })
		if len(next) == len(current) {
			return nil, errBannerNotFound
		}
		return next, nil
	})
	if err == nil {
		// Only an id found in the list reaches the file system.
		removeTenantBannerFiles(middleware.GetTenantID(c), bannerID)
		logTenantBanners(c, "banner.deleted", bannerID)
	}
	writeTenantBanners(c, http.StatusOK, banners, err)
}

// GetTenantBannerImage serves one size of a photo to the tenant's members.
func GetTenantBannerImage(c *gin.Context) {
	id, err := uuid.Parse(c.Param("bannerId"))
	size := c.Param("size")
	if _, known := tenantBannerSizes[size]; err != nil || !known {
		c.JSON(http.StatusNotFound, gin.H{"error": errBannerNotFound.Error()})
		return
	}
	path := tenantBannerPath(middleware.GetTenantID(c), id.String(), size)
	if _, err := os.Stat(path); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": errBannerNotFound.Error()})
		return
	}
	// A photo never changes under its id.
	c.Header("Cache-Control", "private, max-age=604800, immutable")
	c.Header("X-Content-Type-Options", "nosniff")
	c.File(path)
}

// readPhotoUpload decodes the photo in the "image" field, up to maxPixels. When
// it cannot, it answers the request and returns false.
func readPhotoUpload(c *gin.Context, maxPixels int64) (image.Image, bool) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxTenantBannerBytes+(1<<20))
	photo, err := readTenantBannerUpload(c, maxPixels)
	if err == nil {
		return photo, true
	}
	status := http.StatusBadRequest
	if errors.Is(err, errBannerTooLarge) {
		status = http.StatusRequestEntityTooLarge
	}
	c.JSON(status, gin.H{"error": err.Error()})
	return nil, false
}

func readTenantBannerUpload(c *gin.Context, maxPixels int64) (image.Image, error) {
	header, err := c.FormFile("image")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, errBannerTooLarge
		}
		return nil, errInvalidBanner
	}
	defer c.Request.MultipartForm.RemoveAll()
	if header.Size > maxTenantBannerBytes {
		return nil, errBannerTooLarge
	}
	file, err := header.Open()
	if err != nil {
		return nil, errInvalidBanner
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, errInvalidBanner
	}
	// Check dimensions before decoding untrusted image data.
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return nil, errInvalidBanner
	}
	if int64(config.Width)*int64(config.Height) > maxPixels {
		return nil, errBannerTooLarge
	}
	photo, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errInvalidBanner
	}
	return photo, nil
}

// storeTenantBanner writes the files of a new photo; the caller adds it to the list.
func storeTenantBanner(tenantID string, photo image.Image, offset float64) (TenantBanner, error) {
	tiny, err := encodeBannerJPEG(photo, tenantBannerTinySide, 60)
	if err != nil {
		return TenantBanner{}, err
	}
	banner := TenantBanner{
		ID: pkg.NewUUID(), Offset: clampBannerOffset(offset),
		Tiny: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(tiny),
	}
	if err := saveTenantBannerFiles(tenantID, banner.ID, photo); err != nil {
		removeTenantBannerFiles(tenantID, banner.ID)
		return TenantBanner{}, err
	}
	return banner, nil
}

func clampBannerOffset(offset float64) float64 {
	return min(100, max(0, offset))
}

func saveTenantBannerFiles(tenantID, bannerID string, photo image.Image) error {
	if err := os.MkdirAll(filepath.Join(tenantFilesRoot, tenantID, tenantBannersDirectory), 0o755); err != nil {
		return err
	}
	for size, side := range tenantBannerSizes {
		data, err := encodeBannerJPEG(photo, side, 84)
		if err != nil {
			return err
		}
		if err := os.WriteFile(tenantBannerPath(tenantID, bannerID, size), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// encodeBannerJPEG scales the photo down to fit maxSide. Re-encoding also drops
// metadata such as the location a phone stores in its photos.
func encodeBannerJPEG(photo image.Image, maxSide, quality int) ([]byte, error) {
	width, height := photo.Bounds().Dx(), photo.Bounds().Dy()
	longest := max(width, height)
	side := min(longest, maxSide)
	bounds := image.Rect(0, 0, max(1, width*side/longest), max(1, height*side/longest))
	canvas := image.NewRGBA(bounds)
	draw.Draw(canvas, bounds, image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(canvas, bounds, photo, photo.Bounds(), draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, canvas, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
