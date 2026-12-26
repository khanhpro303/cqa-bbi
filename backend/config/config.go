package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	// Server
	ServerPort         string
	ServerHost         string
	AppInternalBaseURL string

	// Database
	DBHost     string
	DBPort     string
	DBUser     string
	DBPassword string
	DBName     string

	// Security
	JWTSecret            string
	EncryptionKey        string // 32 bytes for AES-256-GCM
	InternalImportSecret string
	ABZExportSecret      string
	ABZExportTenantID    string
	MessengerRelaySecret string
	// ZaloOAWebhookSecret is the "OA Secret Key" from the Zalo app's Webhook
	// page. ZaloWebhookSignature is off, log or enforce: log checks every
	// X-ZEvent-Signature and logs mismatches, enforce drops them. Anything but
	// exactly log or off means enforce (with no secret, every webhook drops).
	ZaloOAWebhookSecret     string
	ZaloWebhookSignature    string
	MessengerJourneyEnabled bool
	// Pancake realtime listener (headless websocket replacing Pancake webhooks).
	PancakeSocketEnabled bool
	PancakeSocketURL     string
	// Cloudify order watcher (polls saorders/search and diffs snapshots; each
	// tenant still opts in via the cloudify_order_watch_enabled setting).
	CloudifyOrderWatchEnabled bool
	FacebookAppID             string
	FacebookAppSecret         string
	FacebookAPIVersion        string
	FacebookPageLoginConfigID string
	GoogleOAuthClientID       string
	GoogleOAuthClientSecret   string

	// Rate limiting
	RateLimitPerIP   int // requests per minute
	RateLimitPerUser int

	// AI
	AIMaxTokens int // max tokens for AI responses

	// Environment
	Env string // "development" | "production"

	// Sidecars
	PersonalZaloGatewayBaseURL string

	// Langflow Integration
	LangflowAPIURL       string
	LangflowAPIKey       string
	LangflowFlowID       string
	LangflowPublicFlowID string

	// Embeddings for AstraDB chat-history persistence from Go.
	// Must match the EmbeddingModel node configured inside the Langflow flow
	// so Go-written rows share an embedding space with Langflow-written rows.
	// Falls back to OPENAI_API_KEY if LANGFLOW_EMBEDDING_API_KEY is unset.
	LangflowEmbeddingAPIKey  string
	LangflowEmbeddingModel   string
	LangflowEmbeddingBaseURL string

	// Redis Task Queue
	RedisURL string

	// Postgres Connection URL of the company sales warehouse. It carries a
	// password, so it comes only from POSTGRES_URL and has no default.
	PostgresURL string
	// RecommendSalesTenants lists the sales-warehouse tenant_code values a
	// tenant owner may link on the recommendations page (comma separated).
	RecommendSalesTenants string

	// Astra DB Integration
	AstraDBAPIEndpoint       string
	AstraDBToken             string
	AstraDBKeyspace          string
	AstraDBCollection        string
	AstraDBProductCollection string
	// Catalog image lookup runs only for the configured tenant and collection.
	AstraDBCatalogImageCollection string
	CatalogImageEncoderURL        string
	CatalogImageTenantID          string

	// AstraRawChatHistoryWrite keeps the legacy per-message write of every
	// chat turn into AstraDBCollection from Go. The Langflow flow's own
	// HistoryStore node writes the same turns, so this only doubled writes and
	// embedding calls. Default OFF; MySQL is now the source of truth.
	AstraRawChatHistoryWrite bool

	// Chat memory: per-session summaries + customer profiles built from the
	// MySQL transcript, with a swappable vector index over the summaries.
	ChatMemory ChatMemoryConfig

	// ERPEmbeddingFuzzyEnabled gates the Astra hybrid (label) search used to
	// resolve product variants. Defaults ON; set ERP_EMBEDDING_FUZZY_ENABLED
	// to "false" to disable.
	ERPEmbeddingFuzzyEnabled bool

	// Session Gateway Defaults
	ChatbotSessionKeyword        string
	ChatbotSessionEndKeyword     string
	ChatbotSessionWelcomeMessage string
	ChatbotSessionGoodbyeMessage string
	ChatbotSessionTimeout        int
	ChatbotSessionTimeoutMessage string
	ChatbotHistoryRetentionDays  int

	// GroupPerSenderSessions scopes group-chat flow-state (the processing lock,
	// pending_options, and the awaiting_* sidecars) plus the Langflow session_id
	// to the individual sender, so two employees in the same group never share a
	// pending menu/picker, never block each other, and keep separate AI memory.
	// The group activation gate (one trigger word activates the bot for the whole
	// group) is unchanged. Default false → keys and behaviour identical to before;
	// flip per deployment via CHATBOT_GROUP_PER_SENDER_SESSIONS=true.
	GroupPerSenderSessions bool
}

func Load() (*Config, error) {
	cfg := &Config{
		ServerPort:                   getEnv("SERVER_PORT", "8080"),
		ServerHost:                   getEnv("SERVER_HOST", "127.0.0.1"),
		AppInternalBaseURL:           getEnv("APP_INTERNAL_BASE_URL", ""),
		DBHost:                       getEnv("DB_HOST", "localhost"),
		DBPort:                       getEnv("DB_PORT", "3306"),
		DBUser:                       getEnv("DB_USER", "cqa"),
		DBPassword:                   getEnv("DB_PASSWORD", ""),
		DBName:                       getEnv("DB_NAME", "cqa"),
		JWTSecret:                    getEnv("JWT_SECRET", ""),
		EncryptionKey:                getEnv("ENCRYPTION_KEY", ""),
		InternalImportSecret:         getEnv("INTERNAL_IMPORT_SECRET", ""),
		ABZExportSecret:              getEnv("CQA_ABZ_EXPORT_SECRET", ""),
		ABZExportTenantID:            getEnv("CQA_ABZ_EXPORT_TENANT_ID", ""),
		MessengerRelaySecret:         getEnv("CQA_MESSENGER_RELAY_SECRET", ""),
		ZaloOAWebhookSecret:          getEnv("ZALO_OA_SECRET_KEY", ""),
		ZaloWebhookSignature:         strings.ToLower(strings.TrimSpace(getEnv("ZALO_WEBHOOK_SIGNATURE", ""))),
		MessengerJourneyEnabled:      strings.EqualFold(getEnv("CQA_MESSENGER_JOURNEY_ENABLED", "false"), "true"),
		PancakeSocketEnabled:         strings.EqualFold(getEnv("CQA_PANCAKE_SOCKET_ENABLED", "false"), "true"),
		PancakeSocketURL:             getEnv("CQA_PANCAKE_SOCKET_URL", ""),
		CloudifyOrderWatchEnabled:    strings.EqualFold(getEnv("CQA_CLOUDIFY_ORDER_WATCH_ENABLED", "true"), "true"),
		FacebookAppID:                getEnv("FACEBOOK_APP_ID", ""),
		FacebookAppSecret:            getEnv("FACEBOOK_APP_SECRET", ""),
		FacebookAPIVersion:           getEnv("FACEBOOK_API_VERSION", "v26.0"),
		FacebookPageLoginConfigID:    getEnv("FACEBOOK_PAGE_LOGIN_CONFIG_ID", ""),
		GoogleOAuthClientID:          getEnv("GOOGLE_OAUTH_CLIENT_ID", ""),
		GoogleOAuthClientSecret:      getEnv("GOOGLE_OAUTH_CLIENT_SECRET", ""),
		RateLimitPerIP:               getEnvInt("RATE_LIMIT_PER_IP", 500),
		RateLimitPerUser:             getEnvInt("RATE_LIMIT_PER_USER", 1000),
		AIMaxTokens:                  getEnvInt("AI_MAX_TOKENS", 16384),
		Env:                          getEnv("APP_ENV", "development"),
		PersonalZaloGatewayBaseURL:   strings.TrimRight(getEnv("PERSONAL_ZALO_GATEWAY_BASE_URL", ""), "/"),
		LangflowAPIURL:               strings.TrimRight(getEnv("LANGFLOW_API_URL", ""), "/"),
		LangflowAPIKey:               getEnv("LANGFLOW_API_KEY", ""),
		LangflowFlowID:               getEnv("LANGFLOW_FLOW_ID", ""),
		LangflowPublicFlowID:         getEnv("LANGFLOW_PUBLIC_FLOW_ID", ""),
		LangflowEmbeddingAPIKey:      getEnv("LANGFLOW_EMBEDDING_API_KEY", getEnv("OPENAI_API_KEY", "")),
		LangflowEmbeddingModel:       getEnv("LANGFLOW_EMBEDDING_MODEL", "text-embedding-ada-002"),
		LangflowEmbeddingBaseURL:     strings.TrimRight(getEnv("LANGFLOW_EMBEDDING_BASE_URL", ""), "/"),
		RedisURL:                     getEnv("REDIS_URL", "redis://localhost:6379/0"),
		PostgresURL:                  getEnv("POSTGRES_URL", ""),
		RecommendSalesTenants:        getEnv("RECOMMEND_SALES_TENANTS", "bbi"),
		AstraDBAPIEndpoint:           strings.TrimRight(getEnv("ASTRA_DB_API_ENDPOINT", ""), "/"),
		AstraDBToken:                 getEnv("ASTRA_DB_TOKEN", ""),
		AstraDBKeyspace:              getEnv("ASTRA_DB_KEYSPACE", ""),
		AstraDBCollection:            getEnv("ASTRA_DB_COLLECTION", "zalo_chat_history"),
		AstraDBProductCollection:     getEnv("ASTRA_DB_PRODUCT_COLLECTION", "erp_product_bbi"),
		ERPEmbeddingFuzzyEnabled:     !strings.EqualFold(getEnv("ERP_EMBEDDING_FUZZY_ENABLED", "true"), "false"),
		AstraRawChatHistoryWrite:     strings.EqualFold(getEnv("ASTRA_RAW_CHAT_HISTORY_WRITE", "false"), "true"),
		ChatMemory:                   loadChatMemoryConfig(),
		ChatbotSessionKeyword:        getEnv("CHATBOT_SESSION_KEYWORD", "chào bull"),
		ChatbotSessionEndKeyword:     getEnv("CHATBOT_SESSION_END_KEYWORD", "tạm biệt"),
		ChatbotSessionWelcomeMessage: getEnv("CHATBOT_SESSION_WELCOME_MESSAGE", "Chào bạn, tôi đã sẵn sàng!"),
		ChatbotSessionGoodbyeMessage: getEnv("CHATBOT_SESSION_GOODBYE_MESSAGE", "Phiên hỗ trợ đã kết thúc. Hẹn gặp lại bạn!"),
		ChatbotSessionTimeout:        getEnvInt("CHATBOT_SESSION_TIMEOUT", 30),
		ChatbotSessionTimeoutMessage: getEnv("CHATBOT_SESSION_TIMEOUT_MESSAGE", "Nếu bạn không cần mình hỗ trợ gì thêm, mình xin phép dừng cuộc trò chuyện tại đây, nếu cần thì bạn biết kiếm mình sao rồi đó ;)"),
		ChatbotHistoryRetentionDays:  getEnvInt("CHATBOT_HISTORY_RETENTION_DAYS", 30),
		GroupPerSenderSessions:       strings.EqualFold(getEnv("CHATBOT_GROUP_PER_SENDER_SESSIONS", "false"), "true"),

		AstraDBCatalogImageCollection: getEnv("ASTRA_DB_CATALOG_IMAGE_COLLECTION", ""),
		CatalogImageEncoderURL:        getEnv("CATALOG_IMAGE_ENCODER_URL", ""),
		CatalogImageTenantID:          getEnv("CATALOG_IMAGE_TENANT_ID", ""),
	}

	if cfg.JWTSecret == "" {
		return nil, fmt.Errorf("JWT_SECRET is required")
	}
	if len(cfg.JWTSecret) < 32 {
		return nil, fmt.Errorf("JWT_SECRET must be at least 32 characters for HS256 security")
	}
	if cfg.EncryptionKey == "" {
		return nil, fmt.Errorf("ENCRYPTION_KEY is required")
	}
	if len(cfg.EncryptionKey) != 32 {
		return nil, fmt.Errorf("ENCRYPTION_KEY must be exactly 32 bytes for AES-256-GCM")
	}
	if cfg.DBPassword == "" {
		return nil, fmt.Errorf("DB_PASSWORD is required")
	}
	if cfg.InternalImportSecret == "" {
		// Phase 1 fallback to keep existing deployments bootable while allowing a narrower secret.
		cfg.InternalImportSecret = cfg.JWTSecret
	}
	if cfg.MessengerJourneyEnabled {
		if cfg.ABZExportTenantID == "" || cfg.ABZExportSecret == "" || cfg.MessengerRelaySecret == "" {
			return nil, fmt.Errorf("CQA messenger journey requires CQA_ABZ_EXPORT_TENANT_ID, CQA_ABZ_EXPORT_SECRET, and CQA_MESSENGER_RELAY_SECRET")
		}
		if cfg.MessengerRelaySecret == cfg.ABZExportSecret {
			return nil, fmt.Errorf("CQA_MESSENGER_RELAY_SECRET must differ from CQA_ABZ_EXPORT_SECRET")
		}
	}

	return cfg, nil
}

func (c *Config) DSN() string {
	return fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		c.DBUser, c.DBPassword, c.DBHost, c.DBPort, c.DBName)
}

func (c *Config) ListenAddr() string {
	return fmt.Sprintf("%s:%s", c.ServerHost, c.ServerPort)
}

func (c *Config) IsProduction() bool {
	return c.Env == "production"
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}
