package handlers

import (
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/pkg"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A system user's own avatar is a short reference in users.avatar:
//
//	photo:<uuid>   a photo they uploaded, served by GetUserAvatarPhoto
//	mascot:<name>  a picture that ships with the web app
//
// Empty means they never chose one. db.UserAvatars decides what pages show.
const (
	avatarPhotoPrefix  = "photo:"
	avatarMascotPrefix = "mascot:"
	avatarPhotoSide    = 320
	// The web app sends at most 1024x1024. Decoding costs memory per pixel, so
	// anyone signed in gets no more than this.
	maxAvatarPixels = 2048 * 2048
	// Sits beside the tenant folders. It is not a tenant ID, so the tenant file
	// route never serves it.
	avatarPhotoDirectory = "avatars"
)

// The web app owns the list of mascots; a name it does not know shows initials.
var avatarMascotName = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

type profileAvatar struct {
	Avatar string `json:"avatar"`
	// ZaloAvatar is what shows once the user removes their own.
	ZaloAvatar string `json:"zalo_avatar"`
}

func loadProfileAvatar(tx *gorm.DB, userID string) (profileAvatar, error) {
	zalo, err := db.LinkedZaloAvatars(tx, "", userID)
	if err != nil {
		return profileAvatar{}, err
	}
	own, err := db.OwnUserAvatars(tx, userID)
	if err != nil {
		return profileAvatar{}, err
	}
	return profileAvatar{Avatar: firstNonEmpty(own[userID], zalo[userID]), ZaloAvatar: zalo[userID]}, nil
}

// UploadProfileAvatar uses the photo in the "image" field, already cropped by the
// user, as their avatar.
func UploadProfileAvatar(c *gin.Context) {
	photo, ok := readPhotoUpload(c, maxAvatarPixels)
	if !ok {
		return
	}
	avatar := avatarPhotoPrefix + pkg.NewUUID()
	data, err := encodeBannerJPEG(photo, avatarPhotoSide, 88)
	if err == nil {
		err = os.MkdirAll(filepath.Join(tenantFilesRoot, avatarPhotoDirectory), 0o755)
	}
	if err == nil {
		err = os.WriteFile(avatarPhotoPath(avatar), data, 0o644)
	}
	if err != nil {
		removeAvatarPhoto(avatar)
		log.Printf("user avatar: user=%s: %v", middleware.GetUserID(c), err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "avatar_save_failed"})
		return
	}
	if !saveProfileAvatar(c, avatar) {
		removeAvatarPhoto(avatar)
	}
}

// PickProfileMascot uses one of the web app's mascots as the user's avatar.
func PickProfileMascot(c *gin.Context) {
	var req struct {
		Mascot string `json:"mascot"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !avatarMascotName.MatchString(req.Mascot) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_mascot"})
		return
	}
	saveProfileAvatar(c, avatarMascotPrefix+req.Mascot)
}

// DeleteProfileAvatar goes back to the linked Zalo photo, or to initials.
func DeleteProfileAvatar(c *gin.Context) {
	saveProfileAvatar(c, "")
}

// saveProfileAvatar stores the reference, removes the photo it replaces and
// answers the request. It reports whether the reference was stored.
func saveProfileAvatar(c *gin.Context, avatar string) bool {
	userID := middleware.GetUserID(c)
	conn := db.DB.WithContext(c.Request.Context())
	var user models.User
	err := conn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Select("id", "avatar").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", userID).Take(&user).Error; err != nil {
			return err
		}
		return tx.Model(&models.User{}).Where("id = ?", userID).Update("avatar", avatar).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "user_not_found"})
		return false
	}
	if err != nil {
		log.Printf("user avatar: user=%s: %v", userID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "avatar_save_failed"})
		return false
	}
	removeAvatarPhoto(user.Avatar)

	current, err := loadProfileAvatar(conn, userID)
	if err != nil {
		log.Printf("user avatar: user=%s: %v", userID, err)
		current = profileAvatar{Avatar: avatar}
	}
	c.JSON(http.StatusOK, current)
	return true
}

func avatarPhotoPath(avatar string) string {
	return filepath.Join(tenantFilesRoot, avatarPhotoDirectory, strings.TrimPrefix(avatar, avatarPhotoPrefix)+".jpg")
}

func removeAvatarPhoto(avatar string) {
	if !strings.HasPrefix(avatar, avatarPhotoPrefix) {
		return
	}
	if err := os.Remove(avatarPhotoPath(avatar)); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("user avatar: remove %s: %v", avatar, err)
	}
}

// GetUserAvatarPhoto serves an uploaded avatar without sign-in, because an <img>
// cannot send the access token. Like the Zalo photos shown beside it, the photo
// is protected by its random address, which only signed-in members receive.
func GetUserAvatarPhoto(c *gin.Context) {
	id, err := uuid.Parse(c.Param("photoId"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "avatar_not_found"})
		return
	}
	path := avatarPhotoPath(id.String())
	if _, err := os.Stat(path); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "avatar_not_found"})
		return
	}
	// A photo never changes under its id.
	c.Header("Cache-Control", "private, max-age=604800, immutable")
	c.Header("X-Content-Type-Options", "nosniff")
	c.File(path)
}
