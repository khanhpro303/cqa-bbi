package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/db"
)

func GetDeliveryGeography(c *gin.Context) {
	geography, err := cloudifyorders.LoadDeliveryGeography(db.DB.WithContext(c.Request.Context()), middleware.GetTenantID(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không tải được địa lý giao hàng"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"geography": geography,
		"defaults":  cloudifyorders.DefaultDeliveryGeography(),
		"provinces": cloudifyorders.DeliveryProvinces(),
	})
}

func SaveDeliveryGeography(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var body cloudifyorders.DeliveryGeography
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "địa lý giao hàng không hợp lệ"})
		return
	}
	geography, err := body.Normalize()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	tenantID := middleware.GetTenantID(c)
	encoded, err := json.Marshal(geography)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không lưu được địa lý giao hàng"})
		return
	}
	if err := upsertPlainSetting(tenantID, cloudifyorders.KeyDeliveryGeography, string(encoded)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "không lưu được địa lý giao hàng"})
		return
	}
	db.LogActivity(tenantID, middleware.GetUserID(c), middleware.GetUserEmail(c), "settings.delivery_geography_saved", "tenant", tenantID, "", "", c.ClientIP())
	c.JSON(http.StatusOK, geography)
}
