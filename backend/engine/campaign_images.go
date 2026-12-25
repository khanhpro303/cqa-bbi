package engine

import (
	"path"
	"strings"

	"github.com/google/uuid"
)

// CampaignImageDir is the folder of a tenant's uploaded campaign images.
const CampaignImageDir = "campaigns"

// CampaignImageExtensions are the accepted extensions of an uploaded image.
var CampaignImageExtensions = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

// ValidCampaignImage reports whether rel names an image that the tenant
// uploaded for a campaign: <tenant>/campaigns/<uuid>.<ext>. The same folder
// tree holds every tenant's files, so no other path may be saved on a campaign,
// read for a send, or deleted with one.
func ValidCampaignImage(tenantID, rel string) bool {
	parts := strings.Split(rel, "/")
	if tenantID == "" || len(parts) != 3 || parts[0] != tenantID || parts[1] != CampaignImageDir {
		return false
	}
	extension := path.Ext(parts[2])
	name := strings.TrimSuffix(parts[2], extension)
	_, err := uuid.Parse(name)
	return CampaignImageExtensions[extension] && len(name) == 36 && err == nil
}
