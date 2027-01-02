package api

import (
	"bytes"
	stdhtml "html"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/vietbui/chat-quality-agent/agentreview"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/api/handlers"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/mcp"
)

func SetupRouter(cfg *config.Config, browser ...*handlers.BrowserTaskAPI) *gin.Engine {
	kiotViet := handlers.NewKiotVietAdmin(cfg)
	if cfg.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}

	r := gin.New()
	// Google returns a one-time code in this address. The handler logs failures.
	r.Use(gin.LoggerWithConfig(gin.LoggerConfig{SkipPaths: []string{"/api/v1/auth/google/callback"}}))
	r.Use(gin.Recovery())
	r.Use(staticCacheHeaders())

	// Serve static frontend files in production
	if cfg.IsProduction() {
		serveFrontendIndex := frontendIndexHandler("./static/index.html")
		r.Static("/assets", "./static/assets")
		r.Static("/guides", "./static/guides")
		r.Static("/maps", "./static/maps")
		registerPrivacyPolicyRoute(r, "./static/privacy-policy.html")
		r.StaticFile("/favicon.png", "./static/favicon.png")
		r.StaticFile("/favicon.ico", "./static/assets/brand/icons/favicon.ico")
		r.StaticFile("/bbi-logo.ico", "./static/bbi-logo.ico")
		r.GET("/site.webmanifest", func(c *gin.Context) {
			c.Header("Cache-Control", "public, max-age=3600")
			c.Header("Content-Type", "application/manifest+json")
			c.File("./static/assets/brand/site.webmanifest")
		})
		r.GET("/", serveFrontendIndex)
		r.NoRoute(func(c *gin.Context) {
			// SPA fallback: serve index.html for non-API routes
			if len(c.Request.URL.Path) > 4 && c.Request.URL.Path[:4] == "/api" {
				c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
				return
			}
			serveFrontendIndex(c)
		})
	}

	// Serve uploaded files (requires JWT auth + tenant ownership)
	r.GET("/api/v1/files/*filepath", middleware.JWTAuth(), func(c *gin.Context) {
		fp := c.Param("filepath")
		// Security: clean path and verify it stays within base directory
		cleanPath := filepath.Clean(fp)
		if strings.Contains(cleanPath, "..") || strings.HasPrefix(cleanPath, "/") && strings.Contains(cleanPath[1:], "..") {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
			return
		}
		fullPath := filepath.Join("/var/lib/cqa/files", cleanPath)
		// Verify resolved path is within base directory
		if !strings.HasPrefix(fullPath, "/var/lib/cqa/files") {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
			return
		}
		// Security: verify user belongs to the tenant owning this file
		// Path structure: /{tenantID}/{convID}/{filename}
		pathParts := strings.SplitN(strings.TrimPrefix(cleanPath, "/"), "/", 3)
		if len(pathParts) < 1 || pathParts[0] == "" || pathParts[0] == casework.AttachmentDirectory {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
			return
		}
		fileTenantID := pathParts[0]
		userID := middleware.GetUserID(c)
		var membership models.UserTenant
		if err := db.DB.WithContext(c.Request.Context()).Where("user_id = ? AND tenant_id = ?", userID, fileTenantID).First(&membership).Error; err != nil {
			log.Printf("[security] tenant access denied: user=%s tenant=%s ip=%s path=%s", userID, fileTenantID, c.ClientIP(), fp)
			c.JSON(http.StatusForbidden, gin.H{"error": "tenant_access_denied"})
			return
		}
		if len(pathParts) == 3 && strings.HasPrefix(pathParts[2], channels.PersonalZaloAttachmentDirectory+"/") {
			c.Set("tenant_role", membership.Role)
			c.Set("tenant_permissions", membership.Permissions)
			middleware.RequirePermission("messages", "r")(c)
			if c.IsAborted() {
				return
			}
			var referenced models.Message
			err := db.DB.WithContext(c.Request.Context()).Model(&models.Message{}).
				Select("id").
				Where("tenant_id = ? AND conversation_id = ?", fileTenantID, pathParts[1]).
				Where("JSON_CONTAINS(attachments, JSON_OBJECT('local_path', ?)) = 1", strings.TrimPrefix(cleanPath, "/")).
				Take(&referenced).Error
			if err != nil {
				c.JSON(http.StatusNotFound, gin.H{"error": "file_not_found"})
				return
			}
			c.Header("X-Content-Type-Options", "nosniff")
			c.Header("Cache-Control", "private, no-store")
			if filepath.Ext(fullPath) == ".bin" {
				c.Header("Content-Type", "application/octet-stream")
				c.Header("Content-Disposition", "attachment")
			}
		}
		c.File(fullPath)
	})

	// Uploaded avatars, by random ID (see GetUserAvatarPhoto)
	r.GET("/api/v1/avatars/:photoId", handlers.GetUserAvatarPhoto)

	// CORS
	r.Use(corsMiddleware(cfg))

	// Rate limiting, per minute: 1000 for each signed-in user, 500 for each IP
	// address otherwise (defaults)
	r.Use(middleware.RateLimitCallers(cfg.RateLimitPerIP, cfg.RateLimitPerUser))

	// Security headers
	r.Use(securityHeaders())

	// Health check
	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "version": handlers.AppVersion})
	})

	// Public API
	api := r.Group("/api/v1")
	facebookAuth := handlers.NewFacebookAuthHandler(cfg)
	facebookAccountOAuth := handlers.NewFacebookAccountOAuthHandler(facebookAuth)
	facebookLoginOAuth := handlers.NewFacebookLoginOAuthHandler(facebookAuth, facebookAccountOAuth)
	facebookPageOAuth := handlers.NewFacebookPageOAuthHandler(cfg)
	googleAuth := handlers.NewGoogleAuthHandler(cfg)
	appChat := handlers.NewAppChatAPI(cfg).WithPages(r)
	handlers.SetAppChat(appChat)
	{
		// Version check (public, no auth required)
		api.GET("/version/check", handlers.CheckVersion)

		// Webhooks
		api.POST("/webhooks/zalo", handlers.ZaloWebhookHandler(cfg))
		api.GET("/webhooks/facebook", handlers.FacebookWebhookHandler(cfg))
		api.POST("/webhooks/facebook", handlers.FacebookWebhookHandler(cfg))
		api.POST("/webhooks/cloudify/:tenantId", handlers.CloudifyOrderWebhookHandler(cfg))
		api.POST("/webhooks/sepay/:tenantId", middleware.RateLimit(600), handlers.SePayWebhookHandler(cfg))

		// What members write to the Telegram bots they connected to the in-app chat.
		api.POST("/webhooks/telegram/:hook", appChat.TelegramWebhook)

		// Initial setup (only works when no users exist)
		api.GET("/setup/status", handlers.SetupStatus)
		api.POST("/setup", handlers.Setup)

		auth := api.Group("/auth")
		{
			auth.POST("/login", handlers.Login)
			auth.GET("/facebook/config", facebookAuth.PublicConfig)
			auth.POST("/facebook/start", facebookLoginOAuth.Start)
			auth.POST("/facebook", facebookAuth.Login)
			auth.GET("/google/config", googleAuth.PublicConfig)
			auth.POST("/google/start", googleAuth.StartSignIn)
			auth.GET("/google/callback", googleAuth.Callback)
			auth.POST("/refresh", handlers.RefreshTokenHandler)
			auth.POST("/logout", handlers.Logout)
		}

		// ERP Gateway for AI Agent
		api.GET("/tenants/:tenantId/erp/query", handlers.ERPQuery)
		api.POST("/tenants/:tenantId/erp/query", handlers.ERPQuery)
	}

	// OAuth callbacks (public — platforms redirect here)
	api.GET("/channels/zalo/callback", handlers.ZaloOAuthCallback)
	api.GET("/channels/facebook/callback", handlers.FacebookOAuthCallbackDispatcher(facebookPageOAuth, facebookAccountOAuth, facebookLoginOAuth))

	personalZaloImportAuth := middleware.InternalHMACAuth(
		middleware.PersonalZaloImportSecretResolver(cfg.EncryptionKey, cfg.InternalImportSecret),
		5*time.Minute,
	)
	internal := r.Group("/api/internal")
	internal.Use(personalZaloImportAuth)
	{
		internal.POST("/imports/personal-zalo", handlers.NewPersonalZaloImportHandler(engine.NewIngestService()))
	}
	r.POST("/api/internal/imports/personal-zalo/settings", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
		c.Next()
	}, personalZaloImportAuth, handlers.GetPersonalZaloSyncSettings)

	personalZaloAuth := middleware.InternalHMACAuth(
		middleware.PersonalZaloChatbotSecretResolver(cfg.EncryptionKey, os.Getenv("PERSONAL_ZALO_CHATBOT_SECRET")), 5*time.Minute,
	)
	personalZaloChatbot := r.Group("/api/internal/chatbot/personal-zalo", func(c *gin.Context) {
		// A turn carries the recent thread too (recent_messages, at most
		// 6 KB from the gateway); the rest is headroom. The gateway trims the
		// conversation to 32 KiB, then adds turn_calls.
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
		c.Next()
	}, personalZaloAuth)
	personalZaloChatbot.POST("", handlers.NewPersonalZaloChatbotHandler(cfg))
	personalZaloChatbot.POST("/thread-access", handlers.CheckPersonalZaloGroupThreadAccess)
	personalZaloChatbot.POST("/session-notice", handlers.NewPersonalZaloSessionNoticeCheckHandler(cfg))
	personalZaloChatbot.POST("/internbot/delivery", handlers.NewPersonalZaloInternbotDeliveryHandler(cfg))
	r.POST("/api/internal/imports/personal-zalo/roster", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 12<<20)
		c.Next()
	}, personalZaloAuth, handlers.IngestPersonalZaloRoster)
	r.POST("/api/internal/imports/personal-zalo/roster/friend-added", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<10)
		c.Next()
	}, personalZaloAuth, handlers.IngestPersonalZaloFriendAdded)
	r.POST("/api/internal/imports/personal-zalo/roster/group-joined", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<10)
		c.Next()
	}, personalZaloAuth, handlers.IngestPersonalZaloGroupJoined)
	r.POST("/api/internal/imports/personal-zalo/roster/display-name", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<10)
		c.Next()
	}, personalZaloAuth, handlers.UpdatePersonalZaloApprovalDisplayName)

	abzInternal := r.Group("/api/internal/abz")
	abzInternal.Use(middleware.ABZExportHMACAuth(cfg.ABZExportSecret, cfg.ABZExportTenantID, 5*time.Minute))
	{
		abzInternal.GET("/order-events", handlers.ListABZOrderEvents)
		if cfg.MessengerJourneyEnabled {
			abzInternal.GET("/v2/events", handlers.ListMessengerJourneyEvents(cfg.ABZExportSecret))
			abzInternal.GET("/v2/status", handlers.ListMessengerJourneyStatus)
			abzInternal.GET("/v2/snapshot", handlers.ListMessengerJourneySnapshot(cfg.ABZExportSecret))
		}
	}

	if cfg.MessengerJourneyEnabled {
		relayInternal := r.Group("/api/internal/messenger")
		relayInternal.Use(middleware.MessengerRelayHMACAuth(cfg.MessengerRelaySecret, cfg.ABZExportTenantID, 5*time.Minute))
		relayInternal.POST("/referral-events", handlers.IngestMessengerReferralEvents)
	}

	// Authenticated API
	authed := api.Group("")
	authed.Use(middleware.JWTAuth())
	{
		authed.GET("/profile", handlers.GetProfile)
		authed.PUT("/profile", handlers.UpdateProfile)
		authed.PUT("/profile/password", handlers.ChangeProfilePassword)
		authed.PUT("/profile/guide", handlers.MarkGuideSeen)
		authed.POST("/profile/avatar", handlers.UploadProfileAvatar)
		authed.PUT("/profile/avatar", handlers.PickProfileMascot)
		authed.DELETE("/profile/avatar", handlers.DeleteProfileAvatar)
		authed.GET("/profile/facebook", facebookAuth.LinkStatus)
		authed.POST("/profile/facebook/link/start", facebookAccountOAuth.Start)
		authed.POST("/profile/facebook/link", facebookAuth.Link)
		authed.DELETE("/profile/facebook/link", facebookAuth.Unlink)
		authed.GET("/profile/google", googleAuth.LinkStatus)
		authed.POST("/profile/google/link/start", googleAuth.StartLink)
		authed.DELETE("/profile/google/link", googleAuth.Unlink)

		// Tenants (list + create don't need tenant context)
		authed.GET("/tenants", handlers.ListTenants)
		authed.POST("/tenants", handlers.CreateTenant)

		// Tenant-scoped routes
		tenant := authed.Group("/tenants/:tenantId")
		tenant.Use(middleware.TenantContext())
		var sessionProviders []agentsession.Provider
		var forgetBrowsers *handlers.BrowserTaskAPI
		if len(browser) > 0 && browser[0] != nil {
			forgetBrowsers = browser[0]
			browser[0].Register(tenant)
			sessionProviders = append(sessionProviders, browser[0].SessionProvider())
		}
		sessions := handlers.NewAgentSessionsAPI(sessionProviders...)
		sessions.Ask = agentreview.TenantAsk(cfg)
		sessions.Config = cfg
		sessions.Register(tenant)
		handlers.AgentTasksAPI{Sessions: sessions.Hub}.Register(tenant)
		handlers.RegisterPersonalAssistantRoutes(tenant, cfg)
		handlers.RegisterSecondBrainRoutes(tenant)
		appChat.Register(tenant)
		handlers.RegisterDropshipRoutes(api, tenant, cfg.EncryptionKey)
		{
			tenant.GET("", handlers.GetTenant)
			tenant.GET("/me", handlers.GetTenantMe)
			tenant.PUT("", middleware.RequireRole("owner", "admin"), handlers.UpdateTenant)
			tenant.DELETE("", middleware.RequireRole("owner"), forgetBrowsers.ForgetTenant, handlers.DeleteTenant)

			// Banner photos: every member sees them, settings editors change them
			tenant.GET("/banners/:bannerId/:size", handlers.GetTenantBannerImage)
			tenant.POST("/banners", middleware.RequirePermission(models.PermSettings, "w"), handlers.UploadTenantBanner)
			tenant.PUT("/banners", middleware.RequirePermission(models.PermSettings, "w"), handlers.UpdateTenantBanners)
			tenant.DELETE("/banners/:bannerId", middleware.RequirePermission(models.PermSettings, "w"), handlers.DeleteTenantBanner)

			// Channels
			tenant.GET("/channels", middleware.RequirePermission("channels", "r"), handlers.ListChannels)
			tenant.GET("/facebook/connect/config", middleware.RequirePermission("channels", "w"), facebookPageOAuth.Config)
			tenant.POST("/facebook/connect", middleware.RequirePermission("channels", "w"), facebookPageOAuth.Start)
			tenant.GET("/facebook/connect/:sessionId", middleware.RequirePermission("channels", "w"), facebookPageOAuth.Pages)
			tenant.POST("/facebook/connect/:sessionId/select", middleware.RequirePermission("channels", "w"), facebookPageOAuth.Select)
			tenant.POST("/channels", middleware.RequirePermission("channels", "w"), handlers.CreateChannel)
			tenant.GET("/channels/session-defaults", middleware.RequirePermission("channels", "r"), handlers.GetChannelSessionDefaults(cfg))
			tenant.GET("/channels/:channelId", middleware.RequirePermission("channels", "r"), handlers.GetChannel)
			tenant.PUT("/channels/:channelId", middleware.RequirePermission("channels", "w"), handlers.UpdateChannel)
			tenant.DELETE("/channels/:channelId", middleware.RequirePermission("channels", "d"), handlers.DeleteChannel)
			tenant.GET("/channels/:channelId/account-owners", middleware.RequirePermission("channels", "r"), handlers.GetPersonalZaloAccountOwners)
			tenant.PUT("/channels/:channelId/account-owners", middleware.RequireRole("owner", "admin"), handlers.PutPersonalZaloAccountOwners)
			tenant.GET("/channels/:channelId/sales-assignment-session", middleware.RequirePermission("channels", "r"), middleware.RequireAnyPermission("sales_missions:r", models.PermSalesAgentManagement+":r"), handlers.GetPersonalZaloSalesAssignmentSession)
			tenant.PATCH("/channels/:channelId/sales-assignment-session", middleware.RequirePermission("channels", "w"), middleware.RequireAnyPermission("sales_missions:w", models.PermSalesAgentManagement+":w"), handlers.PatchPersonalZaloSalesAssignmentSession)
			tenant.GET("/channels/:channelId/internal-work-assignees", middleware.RequireRole("owner", "admin"), handlers.GetInternalWorkAssignees)
			tenant.PUT("/channels/:channelId/internal-work-assignees", middleware.RequireRole("owner", "admin"), handlers.PutInternalWorkAssignees)
			tenant.GET("/channels/:channelId/personal-zalo-gateway", middleware.RequirePermission("channels", "r"), handlers.GetPersonalZaloGatewayState)
			tenant.POST("/channels/:channelId/personal-zalo-gateway/connect", middleware.RequirePermission("channels", "w"), handlers.ConnectPersonalZaloGateway)
			tenant.POST("/channels/:channelId/personal-zalo-gateway/reconnect", middleware.RequirePermission("channels", "w"), handlers.ReconnectPersonalZaloGateway)
			tenant.POST("/channels/:channelId/personal-zalo-gateway/sync", middleware.RequirePermission("channels", "w"), handlers.SyncPersonalZaloGateway)
			personalZaloApprovals := tenant.Group("/channels/:channelId/personal-zalo/approvals", middleware.RequireRole("owner", "admin"))
			personalZaloApprovals.GET("", handlers.GetPersonalZaloApprovals)
			personalZaloApprovals.PUT("/:threadType/:threadId", handlers.DecidePersonalZaloApproval)
			tenant.GET("/personal-zalo/approvals/pending", middleware.RequireRole("owner", "admin"), handlers.GetPendingPersonalZaloApprovalChannels)
			tenant.GET("/channels/:channelId/personal-zalo/groups", middleware.RequireRole("owner", "admin"), handlers.GetPersonalZaloInternbotGroups)
			tenant.GET("/channels/:channelId/personal-zalo/alert-groups", middleware.RequirePermission("channels", "w"), handlers.GetPersonalZaloAlertGroups)
			tenant.GET("/channels/:channelId/personal-zalo/internbot-capabilities", middleware.RequireRole("owner", "admin"), handlers.GetPersonalZaloInternbotCapabilities)
			personalZaloIdentity := tenant.Group("/channels/:channelId/personal-zalo/identity-links", middleware.RequireRole("owner", "admin"))
			personalZaloIdentity.GET("", handlers.ListPersonalZaloIdentityLinks)
			personalZaloIdentity.GET("/options", handlers.ListPersonalZaloIdentityOptions)
			personalZaloIdentity.GET("/direct-conversations", handlers.ListPersonalZaloStaffConversations)
			personalZaloIdentity.GET("/group-senders", handlers.ListPersonalZaloGroupSenders)
			personalZaloIdentity.GET("/contacts", handlers.ListPersonalZaloContacts)
			personalZaloIdentity.POST("", handlers.InvitePersonalZaloIdentity)
			personalZaloIdentity.POST("/approve-staff", handlers.ApprovePersonalZaloStaffLink)
			personalZaloIdentity.POST("/approve-customer", handlers.ApprovePersonalZaloCustomerLink)
			personalZaloIdentity.DELETE("/:linkId", handlers.DeletePersonalZaloIdentityLink)
			tenant.POST("/channels/:channelId/test", middleware.RequirePermission("channels", "r"), handlers.TestChannelConnection)
			tenant.POST("/channels/:channelId/sync", middleware.RequirePermission("channels", "w"), handlers.SyncChannelNow)
			tenant.POST("/channels/:channelId/reauth", middleware.RequirePermission("channels", "w"), handlers.ReauthChannel)
			tenant.GET("/channels/:channelId/sync-history", middleware.RequirePermission("channels", "r"), handlers.GetChannelSyncHistory)
			tenant.DELETE("/channels/:channelId/conversations", middleware.RequirePermission("channels", "d"), handlers.PurgeChannelConversations)

			// Conversations & Messages
			tenant.GET("/onboarding-status", handlers.GetOnboardingStatus)
			tenant.GET("/conversations", middleware.RequirePermission("messages", "r"), handlers.ListConversations)
			tenant.GET("/conversations/export", middleware.RequirePermission("messages", "w"), handlers.ExportMessages)
			tenant.GET("/conversations/evaluated", middleware.RequirePermission("messages", "r"), handlers.ListEvaluatedConversations)
			tenant.GET("/conversations/avatars", middleware.RequirePermission("messages", "r"), handlers.GetConversationAvatars(cfg))
			tenant.GET("/conversations/:conversationId/messages", middleware.RequirePermission("messages", "r"), handlers.GetConversationMessages)
			tenant.GET("/conversations/:conversationId/sender-avatars", middleware.RequirePermission("messages", "r"), handlers.GetConversationSenderAvatars(cfg))
			tenant.POST("/conversations/:conversationId/messages", middleware.RequirePermission("messages", "w"), middleware.RateLimit(60), handlers.SendConversationMessage)
			tenant.DELETE("/conversations/:conversationId/outgoing/:outgoingId", middleware.RequirePermission("messages", "w"), handlers.DiscardConversationMessage)
			tenant.GET("/scheduled-messages", middleware.RequirePermission("messages", "r"), handlers.ListScheduledMessages)
			tenant.POST("/conversations/:conversationId/read", middleware.RequirePermission("messages", "r"), handlers.ReadConversation)
			tenant.GET("/conversations/:conversationId/accounts", middleware.RequirePermission("messages", "r"), handlers.ListConversationAccounts)
			tenant.GET("/conversations/:conversationId/threads", middleware.RequirePermission("messages", "r"), handlers.ListConversationThreads)
			tenant.GET("/message-files/*filepath", middleware.RequirePermission("messages", "r"), handlers.GetMessageFile)
			tenant.GET("/conversations/:conversationId/evaluations", middleware.RequirePermission("messages", "r"), handlers.GetConversationEvaluations)
			tenant.GET("/conversations/:conversationId/page", middleware.RequirePermission("messages", "r"), handlers.GetConversationPage)
			if cfg.MessengerJourneyEnabled {
				tenant.GET("/conversations/:conversationId/journey", middleware.RequirePermission("messages", "r"), handlers.GetConversationJourney(cfg.JWTSecret))
			}

			// Service quality and its label reports
			quality := tenant.Group("", middleware.RequirePermission(models.PermServiceQuality, "r"))
			quality.GET("/service-quality", handlers.GetServiceQuality)
			quality.POST("/service-quality/product-groups", handlers.GroupServiceQualityProducts)
			quality.PUT("/service-quality/policy", middleware.RequirePermission("settings", "w"), handlers.SaveServiceQualityPolicy)
			quality.POST("/service-quality/:conversationId/resolve", middleware.RequirePermission(models.PermServiceQuality, "w"), handlers.ResolveServiceConversation)
			quality.POST("/service-quality/:conversationId/reanalyse", middleware.RequirePermission("jobs", "w"), handlers.ReanalyseServiceConversation)
			quality.GET("/label-source", handlers.GetLabelSource)
			quality.GET("/messenger-labels", handlers.GetMessengerLabels)
			quality.POST("/messenger-labels/:channelId/catalog", middleware.RequirePermission("settings", "w"), handlers.RefreshMessengerLabelCatalog)
			quality.PUT("/messenger-labels/:channelId/policy", middleware.RequirePermission("settings", "w"), handlers.SaveMessengerLabelPolicy)
			quality.POST("/messenger-labels/:channelId/sync", middleware.RequirePermission(models.PermServiceQuality, "w"), handlers.SyncMessengerLabels)
			quality.GET("/pancake-labels", handlers.GetPancakeLabels)
			quality.PUT("/pancake-labels/connection", middleware.RequireRole("owner"), handlers.SavePancakeConnection)
			quality.PUT("/pancake-labels/:channelId/token", middleware.RequireRole("owner"), handlers.SavePancakePageToken)
			quality.POST("/pancake-labels/:channelId/catalog", middleware.RequirePermission("settings", "w"), handlers.RefreshPancakeLabelCatalog)
			quality.PUT("/pancake-labels/:channelId/policy", middleware.RequirePermission("settings", "w"), handlers.SavePancakeLabelPolicy)
			quality.POST("/pancake-labels/:channelId/sync", middleware.RequirePermission(models.PermServiceQuality, "w"), handlers.SyncPancakeLabels)

			tenant.GET("/messenger-intake/:channelId", middleware.RequirePermission("messages", "r"), handlers.GetMessengerIntakeAttributions)
			tenant.GET("/dashboard", handlers.GetDashboard)
			tenant.GET("/dashboard/services", handlers.GetServiceStatus)
			tenant.GET("/dashboard/sepay", middleware.RequirePermission("jobs", "r"), handlers.GetSePayDashboard(cfg))
			tenant.GET("/analytics/ai-cost", middleware.RequirePermission("logs", "r"), handlers.GetAICostAnalytics)

			// Jobs
			tenant.POST("/jobs/product-grouping", middleware.RequireRole("owner", "admin"), handlers.CreateProductGroupingJob)
			tenant.PUT("/jobs/:jobId/product-grouping-prompt", middleware.RequireRole("owner", "admin"), handlers.SaveProductGroupingPrompt)
			tenant.GET("/jobs/:jobId/product-grouping-results", middleware.RequirePermission("jobs", "r"), middleware.RequirePermission(models.PermServiceQuality, "r"), handlers.GetProductGroupingResults)
			tenant.GET("/jobs", middleware.RequirePermission("jobs", "r"), handlers.ListJobs)
			tenant.GET("/ops-reports", middleware.RequirePermission("reports", "r"), handlers.ListOpsReports)
			tenant.GET("/ops-reports/sepay/transactions", middleware.RequirePermission("reports", "r"), handlers.ListSePayTransactions)
			tenant.GET("/ops-reports/sepay/customers", middleware.RequirePermission("reports", "r"), middleware.RequirePermission("crm", "r"), middleware.RateLimit(60), handlers.SearchSePayCustomers)
			tenant.PUT("/ops-reports/sepay/transactions/:txId/customer", middleware.RequirePermission("reports", "r"), middleware.RequirePermission("crm", "w"), handlers.SetSePayTransactionCustomer)
			tenant.GET("/ops-reports/:reportId", middleware.RequirePermission("reports", "r"), handlers.GetOpsReport)
			tenant.GET("/ops-reports/:reportId/chart.png", middleware.RequirePermission("reports", "r"), handlers.GetOpsReportChart)
			tenant.POST("/jobs/:jobId/ops-report", middleware.RequirePermission("jobs", "w"), middleware.RequirePermission("messages", "r"), middleware.RateLimit(6), handlers.PreviewOpsReport)
			// "Gửi đối soát định kỳ" jobs: setup helpers, preview and runs.
			tenant.GET("/jobs/reconciliation-send/setup", middleware.RequirePermission("jobs", "r"), middleware.RequirePermission("crm", "r"), handlers.GetReconciliationSendSetup)
			tenant.GET("/jobs/reconciliation-send/customers", middleware.RequirePermission("jobs", "r"), middleware.RequirePermission("crm", "r"), middleware.RateLimit(60), handlers.SearchReconciliationSendCustomers)
			tenant.POST("/jobs/reconciliation-send/check", middleware.RequirePermission("jobs", "r"), middleware.RequirePermission("crm", "r"), middleware.RateLimit(30), handlers.CheckReconciliationSendRecipients)
			tenant.POST("/jobs/reconciliation-send/schedule", middleware.RequirePermission("jobs", "r"), handlers.PlanReconciliationSendSchedule)
			tenant.POST("/jobs/reconciliation-send/preview", middleware.RequirePermission("jobs", "w"), middleware.RequirePermission("crm", "r"), middleware.RateLimit(10), handlers.PreviewReconciliationSend)
			tenant.GET("/jobs/:jobId/reconciliation-send", middleware.RequirePermission("jobs", "r"), handlers.GetReconciliationSendOverview)
			tenant.GET("/jobs/:jobId/reconciliation-send/sends", middleware.RequirePermission("jobs", "r"), middleware.RequirePermission("crm", "r"), handlers.ListReconciliationSends)
			tenant.POST("/jobs/:jobId/reconciliation-send/run", middleware.RequirePermission("jobs", "w"), middleware.RateLimit(10), handlers.RunReconciliationSend)
			tenant.POST("/jobs/:jobId/reconciliation-send/active", middleware.RequirePermission("jobs", "w"), handlers.SetReconciliationSendActive)
			// "Báo tiền chuyển khoản (SePay)" jobs: setup, transactions, test and resend.
			tenant.GET("/jobs/personal-zalo/:channelId/groups", middleware.RequirePermission("jobs", "w"), middleware.RequirePermission("channels", "r"), handlers.ListJobZaloGroups)
			tenant.GET("/jobs/sepay/setup", middleware.RequirePermission("jobs", "r"), handlers.GetSePayJobSetup(cfg))
			tenant.GET("/jobs/:jobId/sepay", middleware.RequirePermission("jobs", "r"), handlers.GetSePayJobOverview(cfg))
			tenant.POST("/jobs/:jobId/sepay/active", middleware.RequirePermission("jobs", "w"), handlers.SetSePayJobActive)
			tenant.POST("/jobs/:jobId/sepay/test", middleware.RequirePermission("jobs", "w"), middleware.RateLimit(6), handlers.TestSePayJob)
			tenant.POST("/jobs/:jobId/sepay/deliveries/:deliveryId/resend", middleware.RequirePermission("jobs", "w"), middleware.RateLimit(20), handlers.ResendSePayDelivery)
			tenant.POST("/jobs/:jobId/sepay/transactions/:txId/notify", middleware.RequirePermission("jobs", "w"), middleware.RateLimit(20), handlers.SendSePayNoticeNow)
			tenant.GET("/jobs/:jobId/customer-debt", middleware.RequirePermission("jobs", "r"), middleware.RequirePermission("crm", "r"), handlers.GetCustomerDebtReport)
			tenant.POST("/jobs/:jobId/customer-debt/run", middleware.RequirePermission("jobs", "w"), middleware.RequirePermission("crm", "r"), middleware.RateLimit(10), handlers.RunCustomerDebtReport)
			tenant.GET("/jobs/:jobId/customer-debt/details", middleware.RequirePermission("jobs", "r"), middleware.RequirePermission("crm", "r"), middleware.RateLimit(10), handlers.GetCustomerDebtDetails)
			tenant.GET("/jobs/:jobId/customer-debt/excel", middleware.RequirePermission("jobs", "r"), middleware.RequirePermission("crm", "r"), middleware.RateLimit(10), handlers.DownloadCustomerDebtExcel)
			tenant.POST("/jobs/:jobId/customer-debt/reminder/preview", middleware.RequirePermission("jobs", "w"), middleware.RequirePermission("crm", "r"), middleware.RateLimit(10), handlers.PreviewCustomerDebtReminder)
			tenant.POST("/jobs/:jobId/customer-debt/reminder/send", middleware.RequirePermission("jobs", "w"), middleware.RequirePermission("crm", "w"), middleware.RateLimit(10), handlers.SendCustomerDebtReminder)
			tenant.POST("/jobs", middleware.RequirePermission("jobs", "w"), handlers.CreateJob)
			tenant.GET("/jobs/:jobId", middleware.RequirePermission("jobs", "r"), handlers.GetJob)
			tenant.PUT("/jobs/:jobId", middleware.RequirePermission("jobs", "w"), handlers.UpdateJob)
			tenant.DELETE("/jobs/:jobId", middleware.RequirePermission("jobs", "d"), handlers.DeleteJob)
			tenant.POST("/jobs/:jobId/trigger", middleware.RequirePermission("jobs", "w"), handlers.TriggerJob)
			tenant.POST("/jobs/:jobId/reanalyse-stale", middleware.RequirePermission("jobs", "w"), handlers.ReanalyseStaleJobConversations)
			tenant.POST("/jobs/:jobId/test-run", middleware.RequirePermission("jobs", "w"), handlers.TestRunJob)
			tenant.POST("/jobs/:jobId/cancel", middleware.RequirePermission("jobs", "w"), handlers.CancelJob)
			tenant.GET("/jobs/:jobId/runs", middleware.RequirePermission("jobs", "r"), handlers.ListJobRuns)
			tenant.GET("/jobs/:jobId/erp-cache", middleware.RequirePermission("jobs", "r"), handlers.GetJobERPCache)
			tenant.DELETE("/jobs/:jobId/erp-cache", middleware.RequirePermission("jobs", "d"), handlers.ClearJobERPCache)
			tenant.GET("/jobs/:jobId/erp-customer-cache", middleware.RequirePermission("jobs", "r"), handlers.GetJobERPCustomerCache)
			tenant.DELETE("/jobs/:jobId/erp-customer-cache", middleware.RequirePermission("jobs", "d"), handlers.ClearJobERPCustomerCache)
			tenant.GET("/notification-routes/options", handlers.ListNotificationRouteOptions)
			tenant.POST("/test-output", middleware.RequirePermission("jobs", "w"), middleware.RateLimit(12), handlers.TestOutput)

			// Activity Logs
			tenant.GET("/activity-logs", middleware.RequirePermission("logs", "r"), handlers.ListActivityLogs)
			tenant.DELETE("/activity-logs", middleware.RequireRole("owner"), handlers.DeleteActivityLogs)

			// Cost Logs
			tenant.GET("/cost-logs", middleware.RequirePermission("logs", "r"), handlers.ListCostLogs)

			// Users (tenant members management)
			tenant.GET("/users", handlers.ListTenantUsers)
			tenant.POST("/users/invite", middleware.RequireRole("owner", "admin"), handlers.InviteUser)
			tenant.PUT("/users/:userId/role", middleware.RequireRole("owner", "admin"), handlers.UpdateUserRole)
			tenant.PUT("/users/:userId/reset-password", middleware.RequireRole("owner", "admin"), handlers.ResetUserPassword)
			tenant.DELETE("/users/:userId", middleware.RequireRole("owner"), handlers.RemoveUserFromTenant)

			// Zalo Whitelist
			tenant.GET("/zalo-whitelist", middleware.RequireAnyPermission("crm:r", "settings:r", "channels:r"), handlers.ListZaloWhitelist)
			tenant.GET("/events", handlers.StreamTenantEvents)
			tenant.POST("/zalo-whitelist", middleware.RequireRole("owner", "admin"), handlers.AddZaloWhitelist)
			tenant.POST("/zalo-whitelist/invite", middleware.RequireRole("owner", "admin"), handlers.InviteZaloWhitelist)
			tenant.PUT("/zalo-whitelist/:id/user", middleware.RequireRole("owner", "admin"), handlers.UpdateZaloWhitelistUser)
			tenant.DELETE("/zalo-whitelist/:id", middleware.RequireRole("owner", "admin"), handlers.DeleteZaloWhitelist)

			// CRM & GMF Routes
			tenant.GET("/crm/order-tracking", middleware.RequirePermission("orders", "r"), handlers.ListCRMOrderTracking)
			tenant.GET("/crm/order-tracking/:id", middleware.RequirePermission("orders", "r"), handlers.GetCRMTrackedOrder(cfg))
			tenant.GET("/crm/order-tracking/:id/evidence", middleware.RequirePermission("orders", "r"), handlers.GetCRMOrderConfirmationEvidence)
			tenant.POST("/crm/order-tracking/:id/evidence", middleware.RequirePermission("orders", "w"), handlers.UploadCRMOrderConfirmationEvidence)
			tenant.GET("/crm/groups", middleware.RequireAnyPermission("crm:r", "channels:r", "jobs:r"), handlers.ListCRMGroups)
			tenant.GET("/crm/groups/personal/member-counts", middleware.RequirePermission("crm", "r"), handlers.ListPersonalZaloCRMMemberCounts(cfg))
			tenant.GET("/crm/groups/personal-zalo-unlinked", middleware.RequireRole("owner", "admin"), handlers.ListUnlinkedPersonalZaloGroups)
			tenant.GET("/crm/groups/personal-zalo-bots", middleware.RequirePermission("crm", "r"), handlers.ListPersonalZaloCRMGroupBots)
			tenant.GET("/crm/groups/personal-zalo-link-suggestions", middleware.RequireRole("owner", "admin"), handlers.ListPersonalZaloLinkSuggestions)
			tenant.POST("/crm/groups/personal-zalo-link-suggestions/ai", middleware.RequireRole("owner", "admin"), handlers.SuggestPersonalZaloLinkCodesAI)
			tenant.POST("/crm/groups/personal-zalo-bulk-link", middleware.RequireRole("owner", "admin"), handlers.BulkLinkPersonalZaloGroups)
			tenant.POST("/crm/groups", middleware.RequirePermission("crm", "w"), handlers.CreateCRMGroup)
			tenant.POST("/crm/groups/management", middleware.RequireRole("owner", "admin"), middleware.RequirePermission("crm", "w"), middleware.RateLimit(12), handlers.SetCRMGroupManagement(cfg))
			tenant.POST("/crm/groups/management/refresh", middleware.RequirePermission("crm", "r"), middleware.RateLimit(24), handlers.RefreshCRMGroupManagement(cfg))
			tenant.PUT("/crm/groups/:id", middleware.RequirePermission("crm", "w"), handlers.UpdateCRMGroup)
			tenant.GET("/crm/groups/:id/bot-change", middleware.RequirePermission("crm", "w"), handlers.PreviewCRMGroupBotChange)
			tenant.PUT("/crm/groups/:id/bot", middleware.RequirePermission("crm", "w"), handlers.ChangeCRMGroupBot(cfg))
			tenant.POST("/crm/groups/:id/archive", middleware.RequirePermission("crm", "w"), handlers.ArchiveCRMGroup)
			tenant.POST("/crm/groups/:id/restore", middleware.RequirePermission("crm", "w"), handlers.RestoreCRMGroup)
			tenant.DELETE("/crm/groups/:id", middleware.RequireRole("owner"), handlers.DeleteCRMGroup)
			tenant.POST("/crm/groups/:id/clear-session", middleware.RequireRole("owner"), handlers.ClearCRMGroupSession)
			tenant.GET("/crm/groups/:id/owners", middleware.RequirePermission("crm", "r"), handlers.GetCRMGroupOwners)
			tenant.PUT("/crm/groups/:id/owners", middleware.RequirePermission("crm", "w"), handlers.SetCRMGroupOwners)
			tenant.GET("/crm/groups/:id/members", middleware.RequirePermission("crm", "r"), handlers.ListGroupMembers)
			tenant.GET("/crm/groups/:id/personal-members", middleware.RequirePermission("crm", "r"), handlers.GetPersonalZaloCRMMembers(cfg))
			tenant.POST("/crm/groups/:id/members", middleware.RequirePermission("crm", "w"), handlers.AddGroupMembers)
			tenant.DELETE("/crm/groups/:id/members", middleware.RequirePermission("crm", "w"), handlers.RemoveGroupMembers)
			tenant.GET("/crm/groups/:id/pending-invites", middleware.RequirePermission("crm", "r"), handlers.ListGroupPendingInvites)
			tenant.POST("/crm/groups/:id/accept-invite", middleware.RequirePermission("crm", "w"), handlers.AcceptGroupPendingInvite)
			tenant.POST("/crm/groups/:id/reject-invite", middleware.RequirePermission("crm", "w"), handlers.RejectGroupPendingInvite)
			tenant.POST("/crm/groups/:id/invite-customer", middleware.RequirePermission("crm", "w"), handlers.InviteGMFGroupCustomer)
			tenant.GET("/crm/groups/:id/erp/endpoints", middleware.RequirePermission("crm", "r"), handlers.ListGroupERPEndpoints)
			tenant.PUT("/crm/groups/:id/erp/endpoints", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveGroupERPEndpoints)
			tenant.POST("/crm/groups/:id/erp/endpoints/toggle", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.ToggleGroupERPEndpoint)

			tenant.GET("/crm/promotions", middleware.RequirePermission("crm", "r"), handlers.ListCRMPromotions)
			tenant.GET("/crm/promotions/config", middleware.RequireRole("owner", "admin"), handlers.GetCRMPromotionConfig)
			tenant.PUT("/crm/promotions/config", middleware.RequireRole("owner", "admin"), middleware.RateLimit(12), handlers.SaveCRMPromotionConfig)
			tenant.POST("/crm/promotions/sync", middleware.RequireRole("owner", "admin"), middleware.RateLimit(6), handlers.RefreshCRMPromotions)
			tenant.GET("/crm/customers", middleware.RequirePermission("crm", "r"), handlers.ListZaloCustomers)
			tenant.GET("/crm/customers/managed-unverified", middleware.RequirePermission("crm", "r"), handlers.ListCRMManagedUnverifiedCustomers(cfg))
			tenant.GET("/crm/kiotviet/branches", middleware.RequireRole("owner", "admin"), middleware.RequirePermission("crm", "w"), middleware.RateLimit(30), kiotViet.ListBranches)
			tenant.PUT("/crm/customers/:id/kiotviet", middleware.RequireRole("owner", "admin"), middleware.RequirePermission("crm", "w"), middleware.RateLimit(30), kiotViet.UpdateCustomer)
			tenant.POST("/crm/customers/invite", middleware.RequirePermission("crm", "w"), handlers.InviteZaloCustomer)
			tenant.POST("/crm/customers/:id/approve", middleware.RequirePermission("crm", "w"), handlers.ApproveZaloCustomer)
			tenant.DELETE("/crm/customers/:id", middleware.RequirePermission("crm", "w"), handlers.DeleteZaloCustomer)
			tenant.POST("/crm/customers/:id/ai-analysis", middleware.RequirePermission("crm", "w"), middleware.RateLimit(6), handlers.AnalyzeZaloCustomerChat)

			tenant.GET("/crm/cloudify-customers", middleware.RequirePermission("crm", "r"), handlers.ListCloudifyCustomers(cfg))
			tenant.POST("/crm/cloudify-customers/assign-phone", middleware.RequirePermission("crm", "w"), handlers.AssignCloudifyCustomerPhone(cfg))

			// CRM Campaigns (Chiến dịch CRM)
			tenant.GET("/crm/campaigns/stats", middleware.RequirePermission("crm", "r"), handlers.GetCampaignStats)
			tenant.GET("/crm/campaigns", middleware.RequirePermission("crm", "r"), handlers.ListCampaigns)
			tenant.GET("/crm/campaigns/internal-delivery-options", middleware.RequirePermission("crm", "r"), handlers.GetCampaignInternalDeliveryOptions)
			tenant.GET("/crm/campaigns/debt/defaults", middleware.RequirePermission("crm", "r"), handlers.GetCampaignDebtDefaults)
			tenant.GET("/crm/campaigns/offer/documents", middleware.RequirePermission("crm", "w"), handlers.ListCampaignOfferDocuments)
			tenant.POST("/crm/campaigns/offer/scrape", middleware.RequirePermission("crm", "w"), middleware.RateLimit(12), handlers.ScrapeCampaignOfferSource)
			tenant.POST("/crm/campaigns/offer/extract", middleware.RequirePermission("crm", "w"), middleware.RateLimit(12), handlers.ExtractCampaignOfferSource)
			tenant.POST("/crm/campaigns/offer/preview", middleware.RequirePermission("crm", "w"), middleware.RateLimit(12), handlers.PreviewCampaignOffer(cfg))
			tenant.POST("/crm/campaigns/upload", middleware.RequirePermission("crm", "w"), handlers.UploadCampaignImages)
			tenant.POST("/crm/campaigns", middleware.RequirePermission("crm", "w"), handlers.CreateCampaign)
			tenant.PUT("/crm/campaigns/:id", middleware.RequirePermission("crm", "w"), handlers.UpdateCampaign)
			tenant.DELETE("/crm/campaigns/:id", middleware.RequirePermission("crm", "w"), handlers.DeleteCampaign)
			tenant.POST("/crm/campaigns/:id/status", middleware.RequirePermission("crm", "w"), handlers.SetCampaignStatus)
			tenant.POST("/crm/campaigns/:id/send-now", middleware.RequirePermission("crm", "w"), handlers.SendNow)

			tenant.GET("/crm/customer-profiles", middleware.RequirePermission("crm", "r"), handlers.ListCustomerCodes(cfg))
			tenant.GET("/crm/gmf-packages", middleware.RequirePermission("crm", "r"), handlers.ListGMFPackages)
			tenant.GET("/crm/list-ten-nhom-vthh", middleware.RequireAnyPermission("crm:r", "settings:r", models.PermAIEngines+":r"), handlers.GetListTenNhomVthh)
			tenant.GET("/crm/list-nhan-hieu", middleware.RequireAnyPermission("crm:r", "settings:r", models.PermAIEngines+":r"), handlers.GetListNhanHieu)

			// Job all results + export
			tenant.GET("/jobs/:jobId/results", middleware.RequirePermission("jobs", "r"), handlers.ListJobResults)
			tenant.GET("/jobs/:jobId/results/export", middleware.RequirePermission("jobs", "r"), handlers.ExportJobResults)
			tenant.DELETE("/jobs/:jobId/results", middleware.RequirePermission("jobs", "d"), handlers.ClearJobResults)
			tenant.DELETE("/jobs/:jobId/runs", middleware.RequirePermission("jobs", "d"), handlers.ClearJobRuns)

			// The operational status endpoints expose only what the channel and job
			// screens need. Provider credentials and runtime setup stay protected.
			tenant.GET("/chatbot/status", middleware.RequireAnyPermission("channels:r", "settings:r", models.PermAIEngines+":r", models.PermAIAgentManagement+":r"), handlers.GetChatbotStatus)
			tenant.GET("/jobs/:jobId/ai-status", middleware.RequirePermission("jobs", "r"), handlers.GetJobAIStatus)

			// Settings
			tenant.GET("/settings", middleware.RequireAnyPermission("settings:r", models.PermAIEngines+":r", models.PermAIConfiguration+":r"), handlers.GetSettings)
			tenant.PUT("/settings", handlers.SaveSetting)
			tenant.GET("/settings/work-calendar", middleware.RequirePermission("settings", "r"), handlers.GetWorkCalendar)
			tenant.PUT("/settings/work-calendar", middleware.RequirePermission("settings", "w"), handlers.SaveWorkCalendar)
			tenant.GET("/settings/work-deadlines", middleware.RequirePermission("settings", "r"), handlers.GetWorkDeadlines)
			tenant.PUT("/settings/work-deadlines", middleware.RequirePermission("settings", "w"), handlers.SaveWorkDeadlines)
			tenant.GET("/settings/delivery-geography", middleware.RequirePermission("settings", "r"), handlers.GetDeliveryGeography)
			tenant.PUT("/settings/delivery-geography", middleware.RequirePermission("settings", "w"), handlers.SaveDeliveryGeography)
			tenant.GET("/settings/sepay", middleware.RequirePermission("settings", "r"), handlers.GetSePaySettings(cfg))
			tenant.GET("/settings/sepay/transactions", middleware.RequireRole("owner"), handlers.ListSePayTransactions)
			tenant.DELETE("/settings/sepay/transactions/:txId", middleware.RequireRole("owner"), handlers.DeleteSePayTransaction)
			tenant.PUT("/settings/sepay", middleware.RequireRole("owner"), handlers.SaveSePaySettings(cfg))
			tenant.POST("/settings/sepay/secret", middleware.RequireRole("owner"), handlers.GenerateSePaySecret(cfg))
			tenant.GET("/settings/notification-routes", middleware.RequirePermission("settings", "r"), handlers.ListNotificationRoutes)
			tenant.POST("/settings/notification-routes", middleware.RequireRole("owner", "admin"), handlers.CreateNotificationRoute)
			tenant.PUT("/settings/notification-routes/:routeId", middleware.RequireRole("owner", "admin"), handlers.UpdateNotificationRoute)
			tenant.PATCH("/settings/notification-routes/:routeId", middleware.RequireRole("owner", "admin"), handlers.SetNotificationRouteEnabled)
			tenant.POST("/settings/notification-routes/:routeId/test", middleware.RequireRole("owner", "admin"), middleware.RateLimit(6), handlers.TestNotificationRoute)
			tenant.PUT("/settings/ai", middleware.RequirePermission(models.PermAIConfiguration, "w"), handlers.SaveAISettings)
			tenant.GET("/settings/ai/status", middleware.RequirePermission(models.PermAIConfiguration, "r"), handlers.GetAIProviderStatus)
			tenant.GET("/settings/ai/tasks", middleware.RequirePermission(models.PermAIConfiguration, "r"), handlers.ListAITaskModels)
			tenant.PUT("/settings/ai/tasks", middleware.RequirePermission(models.PermAIConfiguration, "w"), handlers.SaveAITaskModels)
			tenant.GET("/settings/ai/flows", middleware.RequirePermission(models.PermAIConfiguration, "r"), handlers.ListAIFlowModels)
			tenant.PUT("/settings/ai/flows/:role", middleware.RequirePermission(models.PermAIConfiguration, "w"), handlers.SaveAIFlowModel)
			kiotVietSettings := tenant.Group("/settings/kiotviet", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIEngines, "r"))
			kiotVietSettings.GET("", kiotViet.Get)
			kiotVietSettings.POST("/test", middleware.RequirePermission(models.PermAIEngines, "w"), middleware.RateLimit(12), kiotViet.Test)
			kiotVietSettings.PUT("", middleware.RequirePermission(models.PermAIEngines, "w"), middleware.RateLimit(12), kiotViet.Save)
			kiotVietSettings.DELETE("", middleware.RequirePermission(models.PermAIEngines, "w"), kiotViet.Disconnect)

			tenant.PUT("/settings/ai-engines", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveAIEnginesSettings)
			tenant.PATCH("/settings/ai-engines", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveAIEnginesSettings)
			tenant.POST("/settings/ai-engines/test", middleware.RequireRole("owner"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.TestLangflowConnection)
			// Specialist agents and coordinator teams ("Bộ điều phối"). The
			// switch and the prompt copy move every chat at once: owner/admin.
			tenant.GET("/settings/ai-agents", middleware.RequirePermission(models.PermAIAgentManagement, "r"), handlers.GetAIAgentSettings)
			tenant.PUT("/settings/ai-agents", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIAgentManagement, "w"), middleware.RequirePermission(models.PermAIEngines, "r"), handlers.SaveAIAgentSettings)
			// How every chat channel opens a chat (package intake): same rights.
			tenant.GET("/settings/chat-intake", middleware.RequirePermission(models.PermAIAgentManagement, "r"), handlers.GetChatIntake)
			tenant.PUT("/settings/chat-intake", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIAgentManagement, "w"), middleware.RequirePermission(models.PermAIEngines, "r"), handlers.SaveChatIntake)
			tenant.POST("/settings/ai-agents/migrate", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIAgentManagement, "w"), middleware.RequirePermission(models.PermAIEngines, "r"), handlers.MigrateAIAgents)
			tenant.GET("/ai-agent-tools", middleware.RequireAnyPermission(models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r"), handlers.ListAIAgentTools)
			handlers.RegisterWorkSuggestions(tenant)

			// Product recommendations (package recommend): settings, nightly refresh status, test console.
			tenant.GET("/recommendations/settings", middleware.RequirePermission("ai_agents", "r"), handlers.GetRecommendSettings)
			tenant.PUT("/recommendations/settings", middleware.RequirePermission("ai_agents", "w"), handlers.SaveRecommendSettings)
			tenant.GET("/recommendations/status", middleware.RequirePermission("ai_agents", "r"), handlers.GetRecommendStatus)
			tenant.PUT("/recommendations/sales-source", middleware.RequireRole("owner"), handlers.SaveRecommendSalesSource)
			tenant.PUT("/recommendations/schedule", middleware.RequirePermission("ai_agents", "w"), handlers.SaveRecommendSchedule)
			tenant.POST("/recommendations/refresh", middleware.RequirePermission("ai_agents", "w"), middleware.RateLimit(4), handlers.RefreshRecommendations)
			tenant.POST("/recommendations/job", middleware.RequirePermission("ai_agents", "w"), middleware.RequirePermission("jobs", "r"), handlers.EnsureRecommendJob)
			tenant.GET("/recommendations/customers", middleware.RequireRole("owner", "admin"), middleware.RequirePermission("ai_agents", "r"), middleware.RequirePermission("orders", "r"), handlers.ListRecommendCustomers)
			tenant.GET("/recommendations/customer-insights", middleware.RequireRole("owner", "admin"), middleware.RequirePermission("ai_agents", "r"), middleware.RequirePermission("orders", "r"), handlers.ListRecommendCustomerInsights)
			tenant.GET("/recommendations/cycles", middleware.RequireRole("owner", "admin"), middleware.RequirePermission("ai_agents", "r"), middleware.RequirePermission("orders", "r"), handlers.ListRepurchaseCycles)
			tenant.GET("/recommendations/cobuy", middleware.RequireRole("owner", "admin"), middleware.RequirePermission("ai_agents", "r"), handlers.ListCobuyRules)
			tenant.POST("/recommendations/test", middleware.RequireRole("owner", "admin"), middleware.RequirePermission("ai_agents", "r"), middleware.RequirePermission("orders", "r"), middleware.RateLimit(30), handlers.TestRecommendations)
			tenant.GET("/ai-agents", middleware.RequireAnyPermission(models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r"), handlers.ListAIAgents)
			tenant.POST("/ai-agents", middleware.RequireAnyPermission(models.PermAIAgentManagement+":w", models.PermSalesAgentManagement+":w"), handlers.CreateAIAgent)
			tenant.GET("/ai-agents/:agentId", middleware.RequireAnyPermission(models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r"), handlers.GetAIAgent)
			tenant.PUT("/ai-agents/:agentId", middleware.RequireAnyPermission(models.PermAIAgentManagement+":w", models.PermSalesAgentManagement+":w"), handlers.UpdateAIAgent)
			tenant.DELETE("/ai-agents/:agentId", middleware.RequireAnyPermission(models.PermAIAgentManagement+":w", models.PermSalesAgentManagement+":w"), handlers.DeleteAIAgent)
			tenant.POST("/ai-agents/guide-tools", middleware.RequireAnyPermission(models.PermAIAgentManagement+":w", models.PermSalesAgentManagement+":w"), middleware.RequirePermission(models.PermAIEngines, "r"), middleware.RateLimit(12), handlers.SuggestAIAgentGuideTools)
			tenant.POST("/ai-agents/prompt-preview", middleware.RequireAnyPermission(models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r"), middleware.RequirePermission(models.PermAIEngines, "r"), middleware.RateLimit(30), handlers.AIAgentPromptPreview)
			tenant.POST("/ai-agents/test", middleware.RequirePermission(models.PermAIAgentManagement, "w"), middleware.RateLimit(12), handlers.NewAIAgentTestConsole(cfg))
			tenant.GET("/ai-agents/test-contexts", middleware.RequirePermission(models.PermAIAgentManagement, "w"), middleware.RateLimit(90), handlers.ListAIAgentTestContexts)
			// Agents that still run on a Langflow flow, and their move to native.
			nativeMove := handlers.NewNativeMove(cfg)
			tenant.GET("/ai-agents/native-move", middleware.RequireAnyPermission(models.PermAIAgentManagement+":w", models.PermSalesAgentManagement+":w"), middleware.RateLimit(30), nativeMove.Preview)
			tenant.POST("/ai-agents/native-move", middleware.RequireAnyPermission(models.PermAIAgentManagement+":w", models.PermSalesAgentManagement+":w"), middleware.RateLimit(12), nativeMove.Apply)
			tenant.GET("/ai-agents/:agentId/revisions", middleware.RequireAnyPermission(models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r"), handlers.ListAIAgentRevisions)
			handlers.RegisterSePayMCPAdminRoutes(tenant, cfg)
			tenant.GET("/sales-missions", middleware.RequirePermission("sales_missions", "r"), handlers.ListSalesMissions)
			tenant.GET("/sales-missions/options", middleware.RequireAnyPermission("sales_missions:r", models.PermSalesAgentManagement+":r"), handlers.SalesMissionOptions)
			tenant.GET("/sales-missions/product", middleware.RequireAnyPermission("sales_missions:r", models.PermSalesAgentManagement+":r"), middleware.RateLimit(60), handlers.SalesMissionProduct)
			tenant.POST("/sales-missions/lot-check", middleware.RequireAnyPermission("sales_missions:r", models.PermSalesAgentManagement+":r"), middleware.RateLimit(60), handlers.SalesMissionLotCheck)
			tenant.GET("/sales-templates", middleware.RequireAnyPermission("sales_missions:r", models.PermSalesAgentManagement+":r"), handlers.ListSalesTemplates)
			tenant.GET("/sales-missions/contacts", middleware.RequirePermission("sales_missions", "r"), middleware.RateLimit(60), handlers.SalesMissionContacts)
			tenant.POST("/sales-missions", middleware.RequirePermission("sales_missions", "w"), handlers.CreateSalesMission)
			tenant.POST("/sales-missions/:missionId/opening", middleware.RequirePermission("sales_missions", "w"), middleware.RateLimit(12), handlers.SalesMissionOpening)
			tenant.GET("/sales-missions/:missionId", middleware.RequirePermission("sales_missions", "r"), handlers.GetSalesMission)
			tenant.PUT("/sales-missions/:missionId", middleware.RequirePermission("sales_missions", "w"), handlers.UpdateSalesMission)
			tenant.POST("/sales-missions/:missionId/status", middleware.RequirePermission("sales_missions", "w"), handlers.SetSalesMissionStatus)
			// Sales test console: sandbox missions only, nothing is sent.
			salesConsole := middleware.RequireAnyPermission(models.PermSalesAgentManagement+":w", "sales_missions:w")
			tenant.POST("/sales-console/sessions", salesConsole, handlers.CreateSalesConsoleSession)
			tenant.GET("/sales-console/roles", salesConsole, handlers.SalesConsoleRoles)
			tenant.GET("/sales-console/sessions/:missionId", salesConsole, handlers.GetSalesConsoleSession)
			tenant.DELETE("/sales-console/sessions/:missionId", salesConsole, handlers.DeleteSalesConsoleSession)
			tenant.POST("/sales-console/sessions/:missionId/message", salesConsole, middleware.RateLimit(12), handlers.NewSalesConsoleMessage(cfg))
			tenant.POST("/sales-console/sessions/:missionId/answer", salesConsole, middleware.RateLimit(12), handlers.SalesConsoleAnswer)
			tenant.POST("/sales-console/sessions/:missionId/opening", salesConsole, middleware.RateLimit(12), handlers.SalesConsoleOpening)
			tenant.GET("/ai-teams", middleware.RequireAnyPermission(models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r"), handlers.ListAITeams)
			tenant.POST("/ai-teams", middleware.RequirePermission(models.PermAIAgentManagement, "w"), handlers.CreateAITeam)
			tenant.PUT("/ai-teams/:teamId", middleware.RequireAnyPermission(models.PermAIAgentManagement+":w", models.PermSalesAgentManagement+":w"), handlers.UpdateAITeam)
			tenant.DELETE("/ai-teams/:teamId", middleware.RequireAnyPermission(models.PermAIAgentManagement+":w", models.PermSalesAgentManagement+":w"), handlers.DeleteAITeam)
			tenant.POST("/ai-teams/:teamId/default", middleware.RequirePermission(models.PermAIAgentManagement, "w"), handlers.SetDefaultAITeam)
			tenant.PUT("/channels/:channelId/ai-team", middleware.RequirePermission(models.PermAIAgentManagement, "w"), handlers.SetChannelAITeam)
			// Chatbot knowledge base (documents the bot answers from via search_knowledge)
			tenant.GET("/knowledge", middleware.RequirePermission("knowledge", "r"), handlers.ListKnowledgeDocuments)
			tenant.POST("/knowledge/upload", middleware.RequirePermission("knowledge", "w"), handlers.UploadKnowledgeDocument)
			tenant.POST("/knowledge/text", middleware.RequirePermission("knowledge", "w"), handlers.CreateKnowledgeText)
			tenant.POST("/knowledge/url", middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), handlers.CreateKnowledgeURL)
			tenant.POST("/knowledge/search", middleware.RequirePermission("knowledge", "r"), handlers.SearchKnowledgeTest)
			tenant.GET("/knowledge/tags", middleware.RequireAnyPermission("knowledge:r", models.PermAIAgentManagement+":r"), handlers.ListKnowledgeTags)
			tenant.GET("/knowledge/chat-preview/channels", middleware.RequirePermission("knowledge", "r"), handlers.ListKnowledgePreviewChannels)
			tenant.POST("/knowledge/chat-preview", middleware.RequirePermission("knowledge", "r"), middleware.RateLimit(12), handlers.NewKnowledgeChatPreview(cfg))
			tenant.POST("/knowledge/import-astra", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.ImportKnowledgeFromAstra)
			tenant.GET("/knowledge/parser", middleware.RequirePermission(models.PermAIEngines, "r"), handlers.GetKnowledgeParser)
			tenant.PUT("/knowledge/parser", middleware.RequireRole("owner"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveKnowledgeParser)
			tenant.POST("/knowledge/parser/test", middleware.RequireRole("owner"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.TestKnowledgeParser)
			tenant.GET("/knowledge/firecrawl", middleware.RequireAnyPermission("knowledge:r", models.PermAIEngines+":r"), handlers.GetKnowledgeFirecrawl)
			tenant.PUT("/knowledge/firecrawl", middleware.RequireRole("owner"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveKnowledgeFirecrawl)
			tenant.POST("/knowledge/firecrawl/test", middleware.RequireRole("owner"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.TestKnowledgeFirecrawl)
			// Notes synced from Google Drive, and who may read them
			driveAdmin, driveKnowledge := middleware.RequireRole("owner", "admin"), handlers.NewDriveKnowledge(cfg)
			tenant.GET("/knowledge/drive", driveAdmin, middleware.RequirePermission("knowledge", "r"), driveKnowledge.Get)
			tenant.PUT("/knowledge/drive", driveAdmin, middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), driveKnowledge.Save)
			tenant.DELETE("/knowledge/drive", driveAdmin, middleware.RequirePermission("knowledge", "w"), driveKnowledge.Disconnect)
			tenant.PUT("/knowledge/drive/google-guard", driveAdmin, middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), driveKnowledge.SaveGoogleGuard)
			tenant.GET("/knowledge/drive/training", driveAdmin, middleware.RequirePermission("knowledge", "r"), driveKnowledge.Training)
			tenant.POST("/knowledge/drive/author/start", driveAdmin, middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), googleAuth.StartDriveAuthor)
			tenant.DELETE("/knowledge/drive/author", driveAdmin, middleware.RequirePermission("knowledge", "w"), driveKnowledge.RemoveAuthor)
			tenant.POST("/knowledge/drive/sync", driveAdmin, middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), driveKnowledge.Sync)
			tenant.GET("/knowledge/drive/files", driveAdmin, middleware.RequirePermission("knowledge", "r"), driveKnowledge.Files)
			tenant.POST("/knowledge/drive/search", driveAdmin, middleware.RequirePermission("knowledge", "r"), middleware.RateLimit(30), driveKnowledge.Search)
			tenant.PUT("/knowledge/drive/rights", driveAdmin, middleware.RequirePermission("knowledge", "w"), driveKnowledge.SaveRight)
			tenant.DELETE("/knowledge/drive/rights", driveAdmin, middleware.RequirePermission("knowledge", "w"), driveKnowledge.DeleteRight)
			tenant.GET("/knowledge/:docId", middleware.RequirePermission("knowledge", "r"), handlers.GetKnowledgeDocument)
			tenant.POST("/knowledge/:docId/images", middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), handlers.UploadKnowledgeDocumentImages)
			tenant.PATCH("/knowledge/:docId/images/:imageId", middleware.RequirePermission("knowledge", "w"), handlers.UpdateKnowledgeDocumentImage)
			tenant.DELETE("/knowledge/:docId/images/:imageId", middleware.RequirePermission("knowledge", "w"), handlers.DeleteKnowledgeDocumentImage)
			tenant.GET("/knowledge/:docId/images/:imageId/content", middleware.RequirePermission("knowledge", "r"), handlers.GetKnowledgeDocumentImageContent)
			tenant.POST("/knowledge/:docId/images/:imageId/describe", middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), func(c *gin.Context) {
				handlers.DescribeKnowledgeDocumentImage(c, cfg)
			})
			tenant.POST("/knowledge/:docId/summary", middleware.RequirePermission("knowledge", "w"), func(c *gin.Context) {
				handlers.GenerateKnowledgeSummary(c, cfg)
			})
			tenant.PATCH("/knowledge/:docId", middleware.RequirePermission("knowledge", "w"), handlers.UpdateKnowledgeDocument)
			tenant.POST("/knowledge/:docId/reindex", middleware.RequirePermission("knowledge", "w"), handlers.ReindexKnowledgeDocument)
			tenant.POST("/knowledge/:docId/archive", middleware.RequirePermission("knowledge", "w"), handlers.ArchiveKnowledgeDocument)
			tenant.POST("/knowledge/:docId/restore", middleware.RequirePermission("knowledge", "w"), handlers.RestoreKnowledgeDocument)
			tenant.DELETE("/knowledge/:docId", middleware.RequireRole("owner", "admin"), handlers.PurgeKnowledgeDocument)

			// Product advice attached to parent SKUs in the ERP cache.
			tenant.GET("/product-advisory-imports/template", middleware.RequirePermission("knowledge", "r"), handlers.DownloadProductAdvisoryLinkTemplate)
			tenant.POST("/product-advisory-imports", middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), handlers.ImportProductAdvisoryLinks)
			tenant.GET("/product-advisory-imports/latest", middleware.RequirePermission("knowledge", "r"), handlers.GetLatestProductAdvisoryImportJob)
			tenant.GET("/product-advisory-imports/:jobId", middleware.RequirePermission("knowledge", "r"), handlers.GetProductAdvisoryImportJob)
			tenant.GET("/product-advisory-imports/:jobId/images", middleware.RequirePermission("knowledge", "r"), handlers.GetProductAdvisoryImportImages)
			tenant.POST("/product-advisory-imports/:jobId/images/approve", middleware.RequirePermission("knowledge", "w"), handlers.ApproveProductAdvisoryImportImages)

			tenant.GET("/product-advisory", middleware.RequirePermission("knowledge", "r"), handlers.ListProductAdvisories)
			tenant.GET("/product-advisory/:parentCode", middleware.RequirePermission("knowledge", "r"), handlers.GetProductAdvisory)
			tenant.PUT("/product-advisory/:parentCode", middleware.RequirePermission("knowledge", "w"), handlers.SaveProductAdvisory)
			tenant.POST("/product-advisory/:parentCode/scrape", middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), func(c *gin.Context) {
				handlers.ScrapeProductAdvisory(c, cfg)
			})
			tenant.POST("/product-advisory/:parentCode/images", middleware.RequirePermission("knowledge", "w"), middleware.RateLimit(12), handlers.UploadProductAdvisoryImages)
			tenant.PATCH("/product-advisory/:parentCode/images/:imageId", middleware.RequirePermission("knowledge", "w"), handlers.UpdateProductAdvisoryImage)
			tenant.DELETE("/product-advisory/:parentCode/images/:imageId", middleware.RequirePermission("knowledge", "w"), handlers.DeleteProductAdvisoryImage)
			tenant.GET("/product-advisory/:parentCode/images/:imageId/content", middleware.RequirePermission("knowledge", "r"), handlers.GetProductAdvisoryImageContent)
			tenant.GET("/settings/ai-prompts", middleware.RequirePermission(models.PermAIEngines, "r"), handlers.ListTaskPrompts)
			tenant.GET("/settings/ai-prompts/:key/preview", middleware.RequirePermission(models.PermAIEngines, "r"), handlers.PreviewTaskPrompt)
			tenant.PUT("/settings/ai-prompts/:key", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveTaskPrompt)
			tenant.POST("/settings/ai-prompt-rules", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveTaskPromptRule)
			tenant.PUT("/settings/ai-prompt-rules/:id", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveTaskPromptRule)
			tenant.GET("/settings/ai-prompt-rules/:id/revisions", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.ListTaskPromptRuleRevisions)
			tenant.DELETE("/settings/ai-prompt-rules/:id", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.DeleteTaskPromptRule)

			// Chat memory: customer profiles and summarized chatbot sessions.
			// Long-term memory of the AI (package agentmemory): every member
			// sees company memories and their own; handlers check ownership.
			tenant.GET("/agent-memories", handlers.ListAgentMemories)
			tenant.POST("/agent-memories", handlers.CreateAgentMemory)
			tenant.GET("/agent-memories/topics", handlers.ListAgentMemoryTopics)
			tenant.PUT("/agent-memories/:memoryId", handlers.UpdateAgentMemory)
			tenant.DELETE("/agent-memories/:memoryId", handlers.DeleteAgentMemory)
			tenant.GET("/agent-guard-decisions", middleware.RequirePermission("crm", "r"), handlers.ListAgentGuardDecisions)
			tenant.GET("/chat-memory/profiles", middleware.RequirePermission("messages", "r"), handlers.ListChatProfiles)
			tenant.DELETE("/chat-memory/profiles/:profileId", middleware.RequirePermission("messages", "d"), handlers.DeleteChatProfile)
			tenant.GET("/chat-memory/sessions", middleware.RequirePermission("messages", "r"), handlers.ListChatSessions)
			tenant.DELETE("/chat-memory/sessions/:sessionId", middleware.RequirePermission("messages", "d"), handlers.DeleteChatSession(cfg))
			tenant.GET("/chat-memory/sessions/:sessionId/messages", middleware.RequirePermission("messages", "r"), handlers.GetChatSessionMessages)
			tenant.POST("/chat-memory/sessions/:sessionId/resummarize", middleware.RequirePermission("messages", "w"), handlers.ResummarizeChatSession)
			// Complaint cases (Quản trị → Khiếu nại).
			tenant.GET("/customer-cases", middleware.RequirePermission("cases", "r"), handlers.ListCustomerCases)
			tenant.GET("/customer-cases/:caseId", middleware.RequirePermission("cases", "r"), handlers.GetCustomerCase)
			tenant.GET("/customer-cases/:caseId/images/:imageId", middleware.RequirePermission("cases", "r"), handlers.GetCustomerCaseImage)
			tenant.PATCH("/customer-cases/:caseId", middleware.RequirePermission("cases", "w"), handlers.UpdateCustomerCase)
			tenant.DELETE("/customer-cases/:caseId", middleware.RequirePermission("cases", "d"), middleware.RateLimit(30), handlers.DeleteCustomerCase)
			complaintBoard := tenant.Group("/customer-cases/board")
			complaintBoard.GET("", middleware.RequirePermission("cases", "r"), handlers.ListCustomerCaseBoard)
			complaintBoard.PUT("/cards/:caseId", middleware.RequirePermission("cases", "w"), middleware.RateLimit(120), handlers.MoveCustomerCaseBoardCard)
			complaintBoardLists := complaintBoard.Group("/lists", middleware.RequirePermission("cases", "w"), middleware.RequireRole("owner", "admin"))
			complaintBoardLists.POST("", middleware.RateLimit(30), handlers.CreateCustomerCaseBoardList)
			complaintBoardLists.PUT("/order", middleware.RateLimit(60), handlers.ReorderCustomerCaseBoardLists)
			complaintBoardLists.PATCH("/:listId", middleware.RateLimit(60), handlers.UpdateCustomerCaseBoardList)
			complaintBoardLists.DELETE("/:listId", middleware.RateLimit(30), handlers.DeleteCustomerCaseBoardList)
			tenant.GET("/internal-work", handlers.InternalWorkOnly, handlers.ListCustomerCases)
			tenant.GET("/internal-work/assignee-options", handlers.InternalWorkOnly, middleware.RequireRole("owner", "admin"), handlers.ListInternalWorkAssigneeOptions)
			tenant.GET("/internal-work/:caseId", handlers.InternalWorkOnly, handlers.GetCustomerCase)
			tenant.GET("/internal-work/:caseId/attachments", handlers.InternalWorkOnly, handlers.ListInternalWorkAttachments)
			tenant.GET("/internal-work/:caseId/attachments/:attachmentId", handlers.InternalWorkOnly, handlers.GetInternalWorkAttachment)
			tenant.PATCH("/internal-work/:caseId", handlers.InternalWorkOnly, handlers.UpdateCustomerCase)
			tenant.DELETE("/internal-work/:caseId", handlers.InternalWorkOnly, middleware.RequireRole("owner", "admin"), middleware.RateLimit(30), handlers.DeleteCustomerCase)
			managedWork := tenant.Group("/managed-internal-work", handlers.InternalWorkOnly)
			managedWork.GET("", handlers.ListManagedInternalWork)
			managedWork.GET("/options", handlers.ManagedInternalWorkOptions)
			managedWork.POST("", middleware.RateLimit(20), handlers.CreateManagedInternalWork)
			managedWork.POST("/suggest-due", middleware.RateLimit(20), handlers.SuggestManagedInternalWorkDue)
			managedWork.PATCH("/:caseId", middleware.RateLimit(60), handlers.UpdateManagedInternalWork)
			managedWork.PUT("/:caseId/reminder", middleware.RateLimit(12), handlers.SaveManagedInternalWorkReminder)
			// Kanban board lists and card placement; work status stays the source of truth.
			workBoard := tenant.Group("/internal-work-board", handlers.InternalWorkOnly)
			workBoard.PUT("/cards/:caseId", middleware.RateLimit(120), handlers.MoveInternalWorkBoardCard)
			workBoardLists := workBoard.Group("/lists", middleware.RequireRole("owner", "admin"))
			workBoardLists.POST("", middleware.RateLimit(30), handlers.CreateInternalWorkBoardList)
			workBoardLists.PUT("/order", middleware.RateLimit(60), handlers.ReorderInternalWorkBoardLists)
			workBoardLists.PATCH("/:listId", middleware.RateLimit(60), handlers.UpdateInternalWorkBoardList)
			workBoardLists.DELETE("/:listId", middleware.RateLimit(30), handlers.DeleteInternalWorkBoardList)
			managedWork.GET("/staff", middleware.RequireRole("owner", "admin"), handlers.ListManagedInternalWorkStaff)
			managedWork.GET("/staff/:userId", middleware.RequireRole("owner", "admin"), handlers.GetManagedInternalWorkStaff)
			managedWork.PUT("/staff/:userId", middleware.RequireRole("owner", "admin"), handlers.SaveManagedInternalWorkStaff)
			tenant.GET("/chatbot/health", middleware.RequirePermission(models.PermAIEngines, "r"), handlers.GetChatbotHealth)
			tenant.PUT("/settings/analysis", middleware.RequirePermission(models.PermAIConfiguration, "w"), handlers.SaveAnalysisSettings)
			tenant.POST("/settings/ai/test", middleware.RequireRole("owner"), middleware.RequirePermission(models.PermAIConfiguration, "w"), handlers.TestAIKey)
			tenant.GET("/settings/ai/openrouter-models", middleware.RequireAnyPermission(models.PermAIConfiguration+":r", models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r", models.PermPersonalAssistants+":w"), handlers.ListOpenRouterFreeModels)
			tenant.GET("/settings/ai/9router-models", middleware.RequireAnyPermission(models.PermAIConfiguration+":r", models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r", models.PermPersonalAssistants+":w"), handlers.ListNineRouterModels)
			// Live model list of a provider (claude, gemini, openai) for the saved key; the key stays on the server.
			tenant.GET("/settings/ai/models", middleware.RequireAnyPermission(models.PermAIConfiguration+":r", models.PermAIAgentManagement+":r", models.PermSalesAgentManagement+":r", models.PermPersonalAssistants+":w"), handlers.ListProviderModels)
			tenant.PUT("/settings/general", middleware.RequirePermission("settings", "w"), handlers.SaveGeneralSettings)
			tenant.PUT("/settings/password", handlers.ChangePassword)

			// ERP Settings, Test Connect & Endpoint Permission Management
			tenant.PUT("/settings/erp", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveERPSettings)
			tenant.GET("/cloudify-orders", middleware.RequirePermission(models.PermAIEngines, "r"), handlers.GetCloudifyOrderWatch)
			tenant.PUT("/cloudify-orders", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveCloudifyOrderWatch)
			orderDebtHold := tenant.Group("/cloudify-orders/debt-hold", middleware.RequireRole("owner", "admin"), middleware.RequirePermission(models.PermAIEngines, "r"))
			orderDebtHold.GET("", handlers.GetCloudifyOrderDebtHold)
			orderDebtHold.PUT("", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.SaveCloudifyOrderDebtHold)
			orderDebtHold.POST("/test", middleware.RequirePermission(models.PermAIEngines, "w"), middleware.RateLimit(12), handlers.TestCloudifyOrderDebtHold)
			tenant.POST("/cloudify-orders/vietqr-preview", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.PreviewCloudifyVietQR)
			tenant.POST("/cloudify-orders/webhook-secret", middleware.RequireRole("owner"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.RotateCloudifyOrderWebhookSecret)
			tenant.POST("/cloudify-orders/poll", middleware.RequirePermission(models.PermAIEngines, "w"), handlers.PollCloudifyOrdersNow)
			tenant.POST("/settings/erp/test", middleware.RequireRole("owner"), middleware.RequirePermission(models.PermAIEngines, "w"), handlers.TestERPConnection)

			// ERP Parent-SKU exclusion list (filters AI-facing product cache)
			tenant.GET("/erp/parent-skus", middleware.RequirePermission("settings", "r"), handlers.ListParentSKUs)
			tenant.GET("/erp/parent-skus/template", middleware.RequirePermission("settings", "r"), handlers.DownloadParentSKUTemplate)
			tenant.POST("/erp/parent-skus/import", middleware.RequirePermission("settings", "w"), handlers.ImportParentSKUExclusions)
			tenant.PUT("/erp/parent-skus/exclusions", middleware.RequirePermission("settings", "w"), handlers.PutParentSKUExclusions)

			// ERP customer-code exclusion list (filters cached_customers); guarded
			// against excluding codes already linked to a GMF group.
			tenant.GET("/erp/customer-codes", middleware.RequirePermission("settings", "r"), handlers.ListExcludableCustomerCodes)
			tenant.GET("/erp/customer-codes/template", middleware.RequirePermission("settings", "r"), handlers.DownloadCustomerCodeTemplate)
			tenant.POST("/erp/customer-codes/import", middleware.RequirePermission("settings", "w"), handlers.ImportCustomerCodeExclusions)
			tenant.PUT("/erp/customer-codes/exclusions", middleware.RequirePermission("settings", "w"), handlers.PutCustomerCodeExclusions)

			// Notification logs
			tenant.GET("/notification-logs", middleware.RequireAnyPermission("jobs:r", "logs:r"), handlers.ListNotificationLogs)
			tenant.DELETE("/notification-logs", middleware.RequireRole("owner", "admin"), handlers.DeleteNotificationLogs)

			// Demo data
			tenant.GET("/demo/status", handlers.GetDemoStatus)
			tenant.DELETE("/demo/reset", middleware.RequireRole("owner"), handlers.ResetDemoData)
		}
	}

	// Agent API (for Company OS integration, requires auth)
	agentAPI := api.Group("/agents", middleware.JWTAuth())
	{
		agentAPI.GET("", handlers.ListAgents)
		agentAPI.GET("/capabilities", handlers.ListAgents)
		agentAPI.POST("/:agentName/run", handlers.AgentRun)
		agentAPI.GET("/:agentName/query", handlers.AgentQuery)
		agentAPI.GET("/:agentName/health", handlers.AgentHealth)
	}

	// MCP Server (Streamable HTTP transport)
	mcp.SetupMCPRoutes(r)
	r.POST("/mcp/erp/:tenantId", handlers.ERPMCP)
	r.GET("/mcp/erp/:tenantId", handlers.ERPMCP)

	// OAuth 2.0 (for Claude Web MCP authentication)
	mcp.SetupOAuthRoutes(r)

	// MCP Client management (requires JWT auth)
	mcpAPI := api.Group("/mcp/clients", middleware.JWTAuth())
	{
		mcpAPI.GET("", mcp.ListMCPClients)
		mcpAPI.POST("", mcp.CreateMCPClient)
		mcpAPI.DELETE("/:id", mcp.DeleteMCPClient)
	}

	return r
}

func corsMiddleware(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		requestOrigin := c.GetHeader("Origin")
		allowedOrigin := requestOrigin

		if cfg.IsProduction() && requestOrigin != "" {
			// In production, only allow same-origin or configured origins
			host := c.Request.Host
			if !strings.Contains(requestOrigin, host) {
				allowedOrigin = ""
			}
		}

		if allowedOrigin != "" {
			c.Header("Access-Control-Allow-Origin", allowedOrigin)
		}
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type")
		c.Header("Access-Control-Allow-Credentials", "true")
		c.Header("Access-Control-Max-Age", "86400")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

const frontendOriginPlaceholder = "__BBI_APP_ORIGIN__"

func frontendIndexHandler(indexPath string) gin.HandlerFunc {
	indexTemplate, err := os.ReadFile(indexPath)
	if err != nil {
		log.Printf("[frontend] failed to preload %s: %v", indexPath, err)
	}

	return func(c *gin.Context) {
		if len(indexTemplate) == 0 {
			c.File(indexPath)
			return
		}

		content := renderFrontendIndex(indexTemplate, requestOrigin(c))
		c.Data(http.StatusOK, "text/html; charset=utf-8", content)
	}
}

func renderFrontendIndex(indexTemplate []byte, origin string) []byte {
	escapedOrigin := stdhtml.EscapeString(strings.TrimRight(origin, "/"))
	return bytes.ReplaceAll(
		indexTemplate,
		[]byte(frontendOriginPlaceholder),
		[]byte(escapedOrigin),
	)
}

func registerPrivacyPolicyRoute(router *gin.Engine, policyPath string) {
	router.StaticFile("/privacy-policy", policyPath)
}

func requestOrigin(c *gin.Context) string {
	scheme := "http"
	forwardedProto := strings.TrimSpace(strings.Split(c.GetHeader("X-Forwarded-Proto"), ",")[0])
	if c.Request.TLS != nil || strings.EqualFold(forwardedProto, "https") {
		scheme = "https"
	}

	return scheme + "://" + c.Request.Host
}

func securityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-XSS-Protection", "1; mode=block")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Header("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' 'unsafe-eval' https://connect.facebook.net; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; media-src 'self' blob: https:; connect-src 'self' https:; font-src 'self' data:; frame-src https://www.facebook.com https://web.facebook.com; frame-ancestors 'none'")
		// The microphone is for speaking to the in-app chat. nginx sends the same
		// line (docker/nginx.conf, nginx-ssl.conf): the stricter of two counts.
		c.Header("Permissions-Policy", "camera=(), microphone=(self), geolocation=()")
		c.Next()
	}
}

func staticCacheHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path

		// Fingerprinted build assets can be cached aggressively.
		if strings.HasPrefix(path, "/assets/") {
			c.Header("Cache-Control", "public, max-age=31536000, immutable")
			c.Next()
			return
		}

		// SPA shell must never be cached to avoid serving stale UI after deploy.
		isNonAPIAppRoute := !strings.HasPrefix(path, "/api") &&
			!strings.HasPrefix(path, "/guides/") &&
			!strings.Contains(path, ".")
		if path == "/" || isNonAPIAppRoute {
			c.Header("Cache-Control", "no-store, no-cache, must-revalidate")
			c.Header("Pragma", "no-cache")
			c.Header("Expires", "0")
		}

		c.Next()
	}
}
