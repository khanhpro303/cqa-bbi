package main

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/vietbui/chat-quality-agent/agentmemory"
	"github.com/vietbui/chat-quality-agent/agents"
	"github.com/vietbui/chat-quality-agent/agents/native"
	"github.com/vietbui/chat-quality-agent/agentsession"
	"github.com/vietbui/chat-quality-agent/api"
	"github.com/vietbui/chat-quality-agent/api/handlers"
	"github.com/vietbui/chat-quality-agent/api/middleware"
	"github.com/vietbui/chat-quality-agent/browseragent"
	"github.com/vietbui/chat-quality-agent/casework"
	"github.com/vietbui/chat-quality-agent/channels/zalotoken"
	"github.com/vietbui/chat-quality-agent/chatmemory"
	"github.com/vietbui/chat-quality-agent/cloudifyorders"
	"github.com/vietbui/chat-quality-agent/config"
	"github.com/vietbui/chat-quality-agent/customercases"
	"github.com/vietbui/chat-quality-agent/db"
	"github.com/vietbui/chat-quality-agent/db/models"
	"github.com/vietbui/chat-quality-agent/drivekb"
	"github.com/vietbui/chat-quality-agent/dropship"
	"github.com/vietbui/chat-quality-agent/engine"
	"github.com/vietbui/chat-quality-agent/jobevents"
	"github.com/vietbui/chat-quality-agent/knowledge"
	"github.com/vietbui/chat-quality-agent/opsreport"
	"github.com/vietbui/chat-quality-agent/orderactions"
	"github.com/vietbui/chat-quality-agent/pancakelabels"
	"github.com/vietbui/chat-quality-agent/promotions"
	"github.com/vietbui/chat-quality-agent/recommend"
	"github.com/vietbui/chat-quality-agent/reconciliationjob"
	"github.com/vietbui/chat-quality-agent/salesmissions"
	"github.com/vietbui/chat-quality-agent/sandbox"
	"github.com/vietbui/chat-quality-agent/sepay"
	"github.com/vietbui/chat-quality-agent/workers"
	"github.com/vietbui/chat-quality-agent/worksuggest"
	"gorm.io/gorm"
)

var version = "v1"

func main() {
	sandbox.Serve()
	log.Printf("Chat Quality Agent %s", version)
	handlers.AppVersion = version

	// Load config
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}
	// The app starts without the sales warehouse, as it does when that server is down.
	if strings.TrimSpace(cfg.PostgresURL) == "" {
		log.Printf("[config] ERROR: POSTGRES_URL is not set: product recommendations, campaign offers and customer lookups that miss the cache cannot read the sales warehouse. Set it in .env and recreate the app")
	}

	// Initialize JWT
	middleware.SetJWTSecret(cfg.JWTSecret)

	// Wire the per-sender group-session feature flag into the session key builder
	// before any worker or ERP request runs (write-once, read-only thereafter).
	engine.SetPerSenderGroupSessions(cfg.GroupPerSenderSessions)

	// Connect database
	if err := db.Connect(cfg.DSN(), cfg.IsProduction()); err != nil {
		log.Fatalf("Failed to connect database: %v", err)
	}
	defer db.Close()

	// Connect Redis
	if cfg.RedisURL != "" {
		if err := db.ConnectRedis(cfg.RedisURL); err != nil {
			log.Fatalf("Failed to connect Redis: %v", err)
		}
		defer db.CloseRedis()
	}

	// Run migrations
	if err := db.AutoMigrate(); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}
	if err := agents.MigrateSingleSwitch(context.Background()); err != nil {
		log.Fatalf("Failed to move tenants to the AI Agents switch: %v", err)
	}
	// Nothing depends on it yet: an OA without a keyword still uses the default.
	if err := engine.FillZaloOAOpeningKeywords(context.Background(), cfg.ChatbotSessionKeyword); err != nil {
		log.Printf("[migration] opening keywords of Zalo OA channels not filled, will try again at the next start: %v", err)
	}
	if err := engine.MigrateNamingModel(context.Background()); err != nil {
		log.Fatalf("Failed to give naming its own AI model: %v", err)
	}
	// Only what the AI Engine page compares: a failure is retried on the next start.
	if err := engine.NoteTaskPromptBases(context.Background()); err != nil {
		log.Printf("Failed to note the defaults of edited prompts: %v", err)
	}
	// Only photos: a failure is retried on the next start.
	if err := handlers.AdoptBundledBanners(context.Background()); err != nil {
		log.Printf("Failed to store the bundled banner photos: %v", err)
	}
	// Messages the system starts by itself to a customer ask the AI first: what
	// staff taught it (long-term memory) can hold them back. Registered before
	// anything that sends one starts.
	engine.RegisterActionGuard(agentmemory.Guard(cfg))
	imageRetentionCtx, stopImageRetention := context.WithCancel(context.Background())
	defer stopImageRetention()
	go customercases.RunImageRetention(imageRetentionCtx)

	// Agent sessions: every agent run (native or Langflow, with its MCP tool
	// calls and the work it records) for the AI Agent page.
	agentSessionCtx, stopAgentSessions := context.WithCancel(context.Background())
	defer stopAgentSessions()
	agentsession.InstallLinks(db.DB)
	// Browser tasks keep their own tables: the same per-tenant retention
	// prunes them, whether or not the browser runner is configured.
	agentsession.RegisterPruner("browser", browseragent.Store{DB: db.DB})
	// Agent task trees (the "Điều phối" page) follow the same retention.
	agentsession.RegisterPruner("task", handlers.AgentTaskStore())
	// Each run is named after its topic by the model that names chats and work.
	agentsession.EnableNaming(engine.NameAgentSession)
	agentsession.Enable(agentSessionCtx, db.DB)

	// Chat memory: record every Zalo OA chatbot turn in MySQL, then summarize
	// idle sessions into customer profiles, issue alerts and a summary index.
	chatmemory.SetEnabled(cfg.ChatMemory.Enabled)
	if cfg.ChatMemory.Enabled {
		zalotoken.SentObserver = chatmemory.RecordOutbound
	}
	memoryCtx, stopMemory := context.WithCancel(context.Background())
	defer stopMemory()
	chatmemory.NewService(cfg).Start(memoryCtx)

	// Chatbot knowledge base: finish indexing that a restart interrupted.
	knowledge.SetEnvDefaults(cfg.ChatMemory.UnstructuredAPIURL, cfg.ChatMemory.UnstructuredAPIKey)
	knowledgeService := knowledge.Default()
	knowledgeService.ResumePending()
	go knowledgeService.RunIndexRetries(memoryCtx)
	go knowledge.RunDocumentSummaries(memoryCtx, cfg)
	// Notes from Google Drive, kept apart from the documents above.
	go drivekb.New(cfg).Run(memoryCtx)

	importCtx, stopImports := context.WithCancel(context.Background())
	defer stopImports()
	handlers.RegisterDropshipSurfaces(cfg)
	dropshipService := dropship.New(db.DB, cfg.EncryptionKey)
	go dropshipService.RunNotices(importCtx)
	go dropshipService.RunAccounting(importCtx)
	go dropshipService.RunCarrierSync(importCtx)
	go handlers.RunProductAdvisoryImportWorker(importCtx, cfg)
	go handlers.RunZaloWhitelistAvatarSync(importCtx, cfg.EncryptionKey)
	go engine.RunPersonalZaloAttachmentArchive(importCtx)
	go casework.RunAttachmentArchive(importCtx)
	go engine.RunInternalWorkRefinement(importCtx)
	// Sales missions: start scheduled missions and send waiting openings.
	go salesmissions.RunScheduler(importCtx)
	// Order drafts an interrupted commit left "executing" become "unknown".
	go orderactions.RunStaleCommitSweeper(importCtx)

	// A separate, opt-in read-only CDP connection supplies CRM promotions.
	var cdpPromotions promotions.Source
	promotionTenant := strings.TrimSpace(os.Getenv("CDP_PROMOTIONS_TENANT_ID"))
	if promotionTenant != "" {
		cdpPromotions = promotions.NewCDPSource(os.Getenv("CDP_PROMOTIONS_READONLY_URL"))
	}
	handlers.SetPromotionService(promotions.New(db.DB, cdpPromotions).ForTenant(promotionTenant))
	var webDealerSource promotions.Source
	webDealerTenant := strings.TrimSpace(os.Getenv("WP_DEALER_PROMOTIONS_TENANT_ID"))
	if webDealerTenant != "" {
		prefix := strings.TrimSpace(os.Getenv("WP_DEALER_TABLE_PREFIX"))
		if prefix == "" {
			prefix = "dealers_"
		}
		var configErr error
		webDealerSource, configErr = promotions.NewWebDealerSource(os.Getenv("WP_DEALER_DB_DSN"), prefix)
		if configErr != nil {
			log.Print("[promotions] invalid Web Dealer connection configuration")
		}
	}
	handlers.SetWebDealerPromotionService(promotions.NewWebDealer(db.DB, webDealerSource, webDealerTenant))
	engine.RegisterJobRunner(handlers.PromotionJobType, handlers.RunPromotionJob)
	engine.RegisterJobRunner(handlers.WebDealerPromotionJobType, handlers.RunPromotionJob)
	promotionJobCtx, cancelPromotionJob := context.WithTimeout(context.Background(), 5*time.Second)
	if err := handlers.EnsureCRMPromotionJob(promotionJobCtx, promotionTenant); err != nil {
		log.Printf("[promotions] could not initialize the discovery schedule: %v", err)
	}
	cancelPromotionJob()
	webDealerJobCtx, cancelWebDealerJob := context.WithTimeout(context.Background(), 5*time.Second)
	if err := handlers.EnsureCRMWebDealerPromotionJob(webDealerJobCtx, webDealerTenant); err != nil {
		log.Printf("[promotions] could not initialize the Web Dealer schedule: %v", err)
	}
	cancelWebDealerJob()

	// Customer debt snapshots share the existing AI Tasks scheduler.
	engine.RegisterJobRunner(handlers.CustomerDebtJobType, handlers.NewCustomerDebtJobRunner(cfg.EncryptionKey))

	// Start scheduler
	engine.RegisterCampaignOfferSources(recommend.MatchSalesOffer, handlers.LoadCampaignOfferDocumentText)
	handlers.RegisterCampaignDebtSender(cfg)
	handlers.RegisterCampaignOfferSender(cfg)
	scheduler, err := engine.NewScheduler(cfg)
	if err != nil {
		log.Fatalf("Failed to create scheduler: %v", err)
	}
	engine.SetDefaultScheduler(scheduler)
	scheduler.Start()
	defer scheduler.Stop()

	// New Messenger messages of Pages with a Pancake token, within seconds.
	intakeCtx, stopIntake := context.WithCancel(context.Background())
	defer stopIntake()
	intake := engine.NewPancakeIntake(db.DB, cfg)
	go intake.Run(intakeCtx)

	// Pancake realtime tags: one headless websocket per tenant (opt-in).
	if cfg.PancakeSocketEnabled {
		listenerCtx, stopListener := context.WithCancel(context.Background())
		defer stopListener()
		listener := pancakelabels.NewListener(db.DB, cfg.EncryptionKey, cfg.PancakeSocketURL)
		listener.OnActivity = intake.Kick
		go listener.Run(listenerCtx)
		log.Println("[pancake-socket] realtime tag listener enabled")
	}

	// Cloudify order watcher: detects new/changed ERP orders and messages the
	// customer's Zalo group. Each tenant opts in from Settings.
	if cfg.CloudifyOrderWatchEnabled {
		watcherCtx, stopWatcher := context.WithCancel(context.Background())
		defer stopWatcher()
		watcher := cloudifyorders.NewWatcher(db.DB, cfg.EncryptionKey)
		watcher.CarrierPickupEligible = dropship.CarrierPickupEligible
		watcher.InternbotDraftSender = handlers.NewPersonalZaloOrderDraftSender(cfg)
		// Groups with an owner: the priced order and the payment QR go to
		// the owner privately.
		watcher.OwnerSender = handlers.NewOwnerNoticeSender(cfg)
		followUp := cloudifyorders.NewFollowUpRunner(db.DB, cfg.EncryptionKey, watcher.InternbotDraftSender)
		followUp.SendInternalDelivery = handlers.NewCampaignInternalDeliverySender(cfg)
		watcher.OnDeliveryListCreated = followUp.Wake
		go watcher.Run(watcherCtx)
		go followUp.Run(watcherCtx)
		log.Println("[cloudify-orders] order watcher enabled")
	}

	// Specialist agents on runtime "native" call their model and their MCP
	// tools directly (no Langflow). Registered before the worker starts so
	// no turn of a native agent falls back to Langflow at boot.
	erpMCP := native.MCPClient{Handler: handlers.ERPMCPHandler()}
	workers.RegisterArrivalMCP(erpMCP)
	agents.RegisterRuntime(agents.RuntimeNative, native.New(cfg, erpMCP, handlers.SePayMCPStaffAllowed))
	// Guide topics and section rules are attached to their tools by the
	// tenant's AI (AI Engine task agent_guide_tool_mapper).
	agents.RegisterGuideMapper(func(tenantID string) agents.AskFunc { return agents.GuideMapperAsk(cfg, tenantID) })
	// Daily operations report job (Jobs page type ops_daily_report).
	opsRunner := opsreport.NewRunner(cfg)
	engine.RegisterJobRunner(opsreport.JobType, func(ctx context.Context, job models.Job) (*models.JobRun, error) {
		run, _, err := opsRunner.Run(ctx, job, "", true)
		return run, err
	})

	// "Gửi đối soát định kỳ": scheduled reconciliation files to customers
	// (Jobs page type reconciliation_send).
	recSendRunner := reconciliationjob.NewRunner(cfg, handlers.NewPersonalZaloReconciliationSender(cfg))
	engine.RegisterJobRunner(reconciliationjob.JobType, recSendRunner.RunScheduled)
	handlers.SetReconciliationSendRunner(recSendRunner)

	// "Báo tiền chuyển khoản (SePay)": jobs whose schedule is an event. SePay
	// webhooks store each bank transaction and fire it at these jobs; the
	// re-drive loop finishes transactions a restart interrupted.
	jobevents.Register(sepay.Spec(func() *gorm.DB { return db.DB }))
	sepayCtx, stopSePay := context.WithCancel(context.Background())
	defer stopSePay()
	go sepay.NewProcessor(db.DB).RunRedrive(sepayCtx, cfg)

	// Product recommendations: nightly refresh of taste vectors (Jobs page
	// type product_recommendations) and the page's manual refresh.
	recRunner := recommend.NewRunner(cfg)
	engine.RegisterJobRunner(recommend.JobType, recRunner.Run)
	handlers.SetRecommendRunner(recRunner)

	// "Đề xuất hôm nay": the AI reads the internal groups and suggests work.
	engine.RegisterJobRunner(worksuggest.JobType, handlers.NewWorkSuggestionRunner(cfg).Run)

	// Start worker pool (Asynq server)
	workerPool := workers.NewWorkerPoolWithHandoverOrder(cfg, handlers.HandleZaloHandoverOrderAction,
		handlers.HandleZaloOADongNghiep, handlers.HandleZaloOAGroupWork(cfg),
		handlers.HandlePersonalZaloSessionTimeoutTask(cfg),
		handlers.HandlePersonalZaloScopeWaitTask(cfg), handlers.PromotionPromptForTurn)
	if workerPool != nil {
		go func() {
			if err := workerPool.Start(); err != nil {
				log.Printf("Worker pool error: %v", err)
			}
		}()
		defer workerPool.Stop()
	}

	// Setup router
	browserCtx, stopBrowser := context.WithCancel(context.Background())
	browserAPI, browserQueue, browserErr := startBrowserTasks(browserCtx, cfg)
	if browserErr != nil {
		log.Printf("Browser Tasks unavailable: %v", browserErr)
	}
	defer func() {
		stopBrowser()
		if browserQueue != nil {
			browserQueue.Close()
		}
	}()
	taskCtx, stopTasks := context.WithCancel(context.Background())
	taskQueue, taskErr := startAgentTasks(taskCtx, cfg)
	if taskErr != nil {
		log.Printf("Agent tasks cannot run: %v", taskErr)
	}
	defer func() {
		stopTasks()
		if taskQueue != nil {
			taskQueue.Close()
		}
	}()
	replies := handlers.NewInbox(cfg)
	handlers.SetInbox(replies)
	go replies.Run(importCtx)
	router := api.SetupRouter(cfg, browserAPI)
	telegramCtx, stopTelegram := context.WithCancel(context.Background())
	defer stopTelegram()
	go handlers.RunAppChatTelegram(telegramCtx)

	// Start server
	log.Printf("CQA server starting on %s (env: %s)", cfg.ListenAddr(), cfg.Env)
	if err := router.Run(cfg.ListenAddr()); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}
