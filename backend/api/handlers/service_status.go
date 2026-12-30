package handlers

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/hibiken/asynq"

	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
)

const (
	serviceOK      = "ok"
	serviceWarn    = "warn"
	serviceError   = "error"
	serviceOff     = "off"     // nothing to check
	serviceUnknown = "unknown" // could not be checked
)

// serviceState is one row of the home page's service status. It never carries
// an error message: those can name hosts and credentials.
type serviceState struct {
	Key    string `json:"key"`
	Status string `json:"status"`
	Failed *int64 `json:"failed,omitempty"`
	Total  *int64 `json:"total,omitempty"`
}

// GetServiceStatus checks what the app itself runs on. Every member sees the
// states, so it stays cheap and local: no call to Langflow, the ERP or a chat
// platform. The counts behind a state are for members who may see AI Engines.
func GetServiceStatus(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()

	database := serviceState{Key: "database", Status: serviceError}
	if sqlDB, err := db.DB.DB(); err == nil && sqlDB.PingContext(ctx) == nil {
		database.Status = serviceOK
	}

	queue := serviceState{Key: "queue", Status: serviceError}
	worker := serviceState{Key: "worker", Status: serviceUnknown}
	if db.RedisClient != nil && db.RedisClient.Ping(ctx).Err() == nil {
		queue.Status = serviceOK
		if cfg, err := config.Load(); err == nil {
			worker.Status = messageWorkerStatus(cfg)
		}
	}

	scheduler := serviceState{Key: "scheduler", Status: serviceError}
	if engine.SchedulerAlive() {
		scheduler.Status = serviceOK
	}

	// The state of each channel's last sync, as the sync itself recorded it.
	var total, failed int64
	// An imported channel never records a failed sync, so it says nothing here.
	channels := db.DB.WithContext(ctx).Model(&models.Channel{}).
		Where("tenant_id = ? AND is_active = true AND channel_type <> ?", middleware.GetTenantID(c), "personal_zalo_import")
	err := channels.Count(&total).Error
	if err == nil {
		err = channels.Where("last_sync_status = ?", "error").Count(&failed).Error
	}
	sync := serviceState{Key: "channels", Status: channelSyncStatus(total, failed)}
	switch {
	case err != nil:
		sync.Status = serviceUnknown
	case middleware.HasTenantPermission(c, models.PermAIEngines, "r"):
		sync.Failed, sync.Total = &failed, &total
	}

	c.JSON(http.StatusOK, gin.H{
		// An answer at all means the API server is up.
		"services": []serviceState{{Key: "api", Status: serviceOK}, database, queue, worker, scheduler, sync},
		"checked":  time.Now().UTC().Format(time.RFC3339),
	})
}

// messageWorkerStatus asks first for a server that takes messages: the browser
// and agent task servers share this Redis, and queueHealth counts them too.
func messageWorkerStatus(cfg *config.Config) string {
	opt, err := asynq.ParseRedisURI(cfg.RedisURL)
	if err != nil {
		return serviceUnknown
	}
	inspector := asynq.NewInspector(opt)
	defer inspector.Close()
	servers, err := inspector.Servers()
	switch {
	case err != nil:
		return serviceUnknown
	case !takesMessages(servers):
		return serviceError
	}
	return queueHealth(cfg).Status
}

func takesMessages(servers []*asynq.ServerInfo) bool {
	return slices.ContainsFunc(servers, func(s *asynq.ServerInfo) bool {
		return s.Status == "active" && s.Queues["default"] > 0
	})
}

func channelSyncStatus(total, failed int64) string {
	switch {
	case total == 0:
		return serviceOff
	case failed == 0:
		return serviceOK
	case failed < total:
		return serviceWarn
	default:
		return serviceError
	}
}
