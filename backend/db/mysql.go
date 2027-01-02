package db

import (
	"fmt"
	"log"
	"time"

	"github.com/vietbui/chat-quality-agent/ai"
	"github.com/vietbui/chat-quality-agent/db/models"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var DB *gorm.DB

func Connect(dsn string, isProduction bool) error {
	logLevel := logger.Info
	if isProduction {
		logLevel = logger.Warn
	}

	// Keep DB unchanged until the connection works: a failed gorm.Open
	// returns a half-built *gorm.DB that is not nil but panics on use.
	conn, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}

	sqlDB, err := conn.DB()
	if err != nil {
		return fmt.Errorf("get sql.DB: %w", err)
	}

	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetMaxOpenConns(100)
	DB = conn

	log.Println("Database connected successfully")
	return nil
}

func AutoMigrate() error {
	// Drop old crm_group_employees table if it still has the deprecated 'user_id' column
	if DB.Migrator().HasTable("crm_group_employees") && DB.Migrator().HasColumn("crm_group_employees", "user_id") {
		log.Println("[db] dropping deprecated table crm_group_employees to rebuild with zalo_whitelist_id")
		if err := DB.Migrator().DropTable("crm_group_employees"); err != nil {
			log.Printf("[db] failed to drop table crm_group_employees: %v", err)
		}
	}

	err := DB.AutoMigrate(
		&models.User{},
		&models.DropshipConnection{},
		&models.DropshipShipment{},
		&models.DropshipShipmentEvent{},
		&models.DropshipDocument{},
		&models.DropshipNotice{},
		&models.DropshipVoucherJob{},
		&models.FacebookIdentity{},
		&models.GoogleIdentity{},
		&models.FacebookAccountOAuthSession{},
		&models.FacebookLoginOAuthSession{},
		&models.FacebookOAuthSession{},
		&models.Tenant{},
		&models.UserTenant{},
		&models.Channel{},
		&models.PersonalZaloThreadApproval{},
		&models.PersonalZaloRosterState{},
		&models.PersonalZaloInternbotRoster{},
		&models.Conversation{},
		&models.Message{},
		&models.ChatSession{},
		&models.ChatCustomerProfile{},
		&models.ChatSessionDeletion{},
		&models.ChatMemoryRevision{},
		&models.KnowledgeDocument{},
		&models.KnowledgeChunk{},
		&models.KnowledgeDocumentImage{},
		&models.KnowledgeAccessTag{},
		&models.KnowledgeRightsCopy{},
		&models.DriveKnowledgeSource{},
		&models.DriveKnowledgeFile{},
		&models.DriveKnowledgeChunk{},
		&models.DriveNoteDraft{},
		&models.DriveNoteAuthor{},
		&models.ServiceResolution{},
		&models.MessengerLabelState{},
		&models.MessengerLabelSnapshot{},
		&models.PancakeConnection{},
		&models.PancakeLabelState{},
		&models.PancakeLabelSnapshot{},
		&models.CloudifyOrderWatch{},
		&models.CloudifyOrderSnapshot{},
		&models.CloudifyOrderExportSnapshot{},
		&models.CloudifyDeliverySnapshot{},
		&models.CloudifyDeliveryListSnapshot{},
		&models.CloudifyOrderEvent{},
		&models.DeliveryAddressProvince{},
		&models.CloudifyOrderConfirmation{},
		&models.MessengerIntakeAttribution{},
		&models.MessengerJourneySequence{},
		&models.MessengerJourneyReceipt{},
		&models.MessengerJourneyEvent{},
		&models.MessengerJourneyCustomer{},
		&models.MessengerJourneyOrder{},
		&models.MessengerJourneyCoverage{},
		&models.MessengerJourneyErasure{},
		&models.Job{},
		&models.JobRun{},
		&models.JobResult{},
		&models.BrowserTask{},
		&models.BrowserTaskStep{},
		&models.BrowserTaskLog{},
		&models.BrowserLogin{},
		&models.AgentSession{},
		&models.AgentSessionEvent{},
		&models.AgentSessionLink{},
		&models.AgentSetup{},
		&models.AgentTask{},
		&models.AgentTaskEvent{},
		&models.AgentTaskFile{},
		&models.AgentTaskFileReading{},
		&models.WorkSuggestion{},
		&models.WorkSuggestionMark{},
		&models.WorkSuggestionGroup{},
		&models.WorkSuggestionReader{},
		&models.WorkSuggestionLook{},
		&models.AppSetting{},
		&models.PromotionSync{},
		&models.WebDealerPromotionSync{},
		&models.DataMigration{},
		&models.CachedProduct{},
		&models.ProductAdvisory{},
		&models.ProductAdvisoryImage{},
		&models.ProductAdvisoryImportJob{},
		&models.ProductAdvisoryImportItem{},
		&models.ProductAdvisoryImportImage{},
		&models.ERPRawProduct{},
		&models.CachedCustomer{},
		&models.ERPParentSKUExclusion{},
		&models.ERPCustomerCodeExclusion{},
		&models.NotificationLog{},
		&models.AIUsageLog{},
		&models.AIProviderStatus{},
		&models.OAuthClient{},
		&models.OAuthAuthorizationCode{},
		&models.OAuthToken{},
		&models.ActivityLog{},
		&models.ZaloWhitelist{},
		&models.PersonalZaloIdentityLink{},
		&models.ERPEndpoint{},
		&models.KiotVietConnection{},
		&models.SePayMCPConnection{},
		&models.ZaloCustomer{},
		&models.ZaloCustomerCode{},
		&models.CRMGroup{},
		&models.CRMGroupEmployee{},
		&models.CRMGroupCustomer{},
		&models.CRMGroupZaloMember{},
		&models.CRMGroupCustomerCode{},
		&models.CRMGroupOwner{},
		&models.ERPAuditLog{},
		&models.ERPGroupRateLimit{},
		&models.Campaign{},
		&models.CampaignSegment{},
		&models.CampaignRun{},
		&models.CampaignOfferDelivery{},
		&models.CampaignDebtDelivery{},
		&models.CampaignFollowUpEvent{},
		&models.CampaignFollowUpDelivery{},
		&models.OrderAction{},
		&models.OrderCart{},
		&models.ChatOrderFamily{},
		&models.ChatOrderNumber{},
		&models.CustomerCase{},
		&models.ManagedInternalWork{},
		&models.InternalWorkDeadline{},
		&models.InternalWorkBoardList{},
		&models.InternalWorkBoardRank{},
		&models.InternalWorkBatch{},
		&models.InternalWorkStaffProfile{},
		&models.InternalWorkAssignmentGrant{},
		&models.InternalWorkReminderSchedule{},
		&models.InternalWorkReminderDelivery{},
		&models.InternalWorkManagerReport{},
		&models.DongNghiepSession{},
		&models.InternalWorkNotice{},
		&models.CustomerEmail{},
		&models.CustomerEmailFile{},
		&models.InternalWorkAttachment{},
		&models.InternalWorkAttachmentDeletion{},
		&models.InternalWorkMessageLink{},
		&models.InternalWorkAlertMessage{},
		&models.CaseMessageLink{},
		&models.OpsReport{},
		&models.ReconciliationSend{},
		&models.SePayTransaction{},
		&models.SePayTransactionDeletion{},
		&models.SePayNoticeMessage{},
		&models.JobEventDelivery{},
		&models.CustomerCaseEvent{},
		&models.CustomerCaseAlert{},
		&models.SalesMission{},
		&models.SalesMissionEvent{},
		&models.SalesMissionQuestion{},
		&models.SalesAssignmentSession{},
		&models.CustomerImageFile{},
		&models.CustomerCaseImageLink{},
		&models.AIAgent{},
		&models.AIAgentRevision{},
		&models.AssistantChat{},
		&models.AssistantSchedule{},
		&models.AgentTaskChat{},
		&models.AgentTaskNotice{},
		&models.AppChat{},
		&models.AppChatMessage{},
		&models.AppChatAction{},
		&models.AppChatFile{},
		&models.AppChatFileReading{},
		&models.AppChatTask{},
		&models.AppChatTelegram{},
		&models.AppChatTelegramItem{},
		&models.InboxOutgoing{},
		&models.InboxRead{},
		&models.AgentMemory{},
		&models.AgentGuardDecision{},
		&models.TaskPromptRuleRevision{},
		&models.AITeam{},
		&models.AITeamMember{},
		&models.RecSKUVector{},
		&models.CustomerPurchase{},
		&models.CustomerTasteProfile{},
		&models.CustomerRepurchase{},
		&models.RecCobuy{},
		&models.RecLineStat{},
		&models.CustomerAISummary{},
	)
	if err != nil {
		return fmt.Errorf("auto-migrate: %w", err)
	}
	if err := MigrateProductAdvisoryGroups(DB); err != nil {
		return fmt.Errorf("migrate product advisory groups: %w", err)
	}

	// Backfill: pre-existing channels should auto-reply (preserve legacy behavior
	// where the global chatbot_active flag alone gated auto-reply). Idempotent.
	if err := DB.Model(&models.Channel{}).Where("auto_reply_enabled IS NULL").Update("auto_reply_enabled", true).Error; err != nil {
		log.Printf("[db] failed to backfill channels.auto_reply_enabled: %v", err)
	}

	// Backfill: NotificationLog.Source defaults to 'job', but historical campaign
	// failure alerts (the GMF group destination) were written with channel_type
	// "zalo_oa". Relabel those as 'campaign' so the logs view filter is accurate.
	// Idempotent: re-runs only touch rows still defaulted to 'job'.
	if err := DB.Model(&models.NotificationLog{}).
		Where("channel_type = ? AND source = ? AND COALESCE(job_run_id,'')=''", "zalo_oa", "job").
		Where("COALESCE(job_id, '')='' OR EXISTS (SELECT 1 FROM campaigns c WHERE c.tenant_id=notification_logs.tenant_id AND c.id=notification_logs.job_id)").
		Update("source", "campaign").Error; err != nil {
		log.Printf("[db] failed to backfill notification_logs.source: %v", err)
	}

	if err := migrateMessengerOrderOutcomePrompts(); err != nil {
		return fmt.Errorf("migrate Messenger Insights order-outcome prompts: %w", err)
	}
	if err := migrateMemberPermissionGroups(memberPermissionGroupsMigrationKey, models.ExpandLegacyMemberPermissions); err != nil {
		return fmt.Errorf("migrate member permission groups: %w", err)
	}
	if err := migrateMemberPermissionGroups(serviceQualityPermissionMigrationKey, models.ExpandServiceQualityPermission); err != nil {
		return fmt.Errorf("migrate service quality permissions: %w", err)
	}
	if err := migrateMemberPermissionGroups(companyZaloPermissionMigrationKey, models.ExpandCompanyZaloPermission, "owner", "admin"); err != nil {
		return fmt.Errorf("migrate company Zalo permissions: %w", err)
	}
	if err := migrateMemberPermissionGroups(dropshipPermissionMigrationKey, models.ExpandDropshipPermission, "owner", "admin"); err != nil {
		return fmt.Errorf("migrate dropship permissions: %w", err)
	}
	if err := markGuideSeenByCurrentUsers(); err != nil {
		return fmt.Errorf("mark the app guide as seen by current users: %w", err)
	}

	// Clean up deprecated database schema from older versions
	cleanupDeprecatedSchema()
	if err := retireComplaintGroupCustomerFallback(); err != nil {
		return fmt.Errorf("retire the old complaint group customer map: %w", err)
	}

	// Seed the multi-code join tables from the legacy single CustomerCode field
	// so customers/groups approved before the feature resolve identically.
	backfillCustomerCodes()

	// Add unique constraints that GORM can't express directly
	addUniqueConstraints()

	log.Println("Database migration completed")
	return nil
}

const (
	memberPermissionGroupsMigrationKey   = "migration_member_permission_groups_v1"
	serviceQualityPermissionMigrationKey = "migration_service_quality_permission_v1"
	companyZaloPermissionMigrationKey    = "migration_company_zalo_permission_v1"
	dropshipPermissionMigrationKey       = "migration_dropship_permission_v1"
)

// migrateMemberPermissionGroups applies a permission backfill once across app
// instances, to the members and to whoever else has one of the roles in also:
// theirs waits for the day they are a member again.
func migrateMemberPermissionGroups(key string, expand func(string) (string, bool), also ...string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		claim := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DataMigration{
			Key: key,
		})
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			return nil
		}
		var members []models.UserTenant
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("role IN ?", append(also, "member")).Find(&members).Error; err != nil {
			return err
		}
		for _, ut := range members {
			expanded, changed := expand(ut.Permissions)
			if !changed {
				continue
			}
			if err := tx.Model(&models.UserTenant{}).
				Where("user_id = ? AND tenant_id = ?", ut.UserID, ut.TenantID).
				Update("permissions", expanded).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

const messengerOrderOutcomePromptMigrationKey = "migration_messenger_order_outcome_prompt_v1"

// migrateMessengerOrderOutcomePrompts makes the new order-outcome section
// visible and editable in existing tenant overrides. The global migration marker
// makes this run exactly once across all app instances, so prompts created or
// edited later are never silently rewritten on startup.
func migrateMessengerOrderOutcomePrompts() error {
	if err := DB.Transaction(func(tx *gorm.DB) error {
		claim := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.DataMigration{
			Key: messengerOrderOutcomePromptMigrationKey,
		})
		if claim.Error != nil {
			return claim.Error
		}
		if claim.RowsAffected == 0 {
			return nil
		}

		var prompts []models.AppSetting
		if err := tx.Where("setting_key = ?", ai.MessengerInsightsPromptSettingKey).Find(&prompts).Error; err != nil {
			return err
		}
		for _, prompt := range prompts {
			upgraded, changed := ai.UpgradeMessengerInsightsPromptWithOrderOutcomes(prompt.ValuePlain)
			if !changed {
				continue
			}
			if err := tx.Model(&models.AppSetting{}).
				Where("id = ?", prompt.ID).
				Updates(map[string]interface{}{"value_plain": upgraded, "updated_at": time.Now()}).Error; err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return nil
}

func cleanupDeprecatedSchema() {
	// Drop old unique index if exists
	if DB.Migrator().HasIndex(&models.ERPEndpoint{}, "idx_erp_ep_tenant_agent_res") {
		if err := DB.Migrator().DropIndex(&models.ERPEndpoint{}, "idx_erp_ep_tenant_agent_res"); err != nil {
			log.Printf("[db] failed to drop deprecated index idx_erp_ep_tenant_agent_res: %v", err)
		} else {
			log.Println("[db] successfully dropped deprecated index idx_erp_ep_tenant_agent_res from erp_endpoints")
		}
	}

	// Drop deprecated column 'agent_type' if exists
	if DB.Migrator().HasColumn(&models.ERPEndpoint{}, "agent_type") {
		if err := DB.Migrator().DropColumn(&models.ERPEndpoint{}, "agent_type"); err != nil {
			log.Printf("[db] failed to drop deprecated column agent_type: %v", err)
		} else {
			log.Println("[db] successfully dropped deprecated column agent_type from erp_endpoints")
		}
	}

	backfillCampaignImages()
}

// complaintGroupCustomerFallbackRows lists, per personal Zalo channel, the
// groups its old "Mã khách dự phòng" map named and the code it gave each.
// A JSON_TABLE column takes the connection's collation, which need not be the
// tables' (production tables are utf8mb4_unicode_ci), so the ids compare as
// bytes, like every other JSON_TABLE join here.
const complaintGroupCustomerFallbackRows = `
	FROM channels AS binding
	JOIN JSON_TABLE(JSON_KEYS(CASE WHEN JSON_VALID(binding.metadata) THEN binding.metadata END, '$.complaint_group_customers'), '$[*]'
		COLUMNS (conversation_id VARCHAR(64) PATH '$')) AS mapping
	LEFT JOIN conversations AS mapped ON mapped.id = CAST(mapping.conversation_id AS BINARY)
		AND mapped.tenant_id = binding.tenant_id AND mapped.channel_id = binding.id
		AND mapped.external_conversation_id LIKE 'group:%'
	WHERE binding.channel_type = 'personal_zalo_import'
		AND COALESCE(TRIM(JSON_UNQUOTE(JSON_EXTRACT(binding.metadata,
			CONCAT('$.complaint_group_customers.', JSON_QUOTE(mapping.conversation_id))))), '') <> ''`

// retireComplaintGroupCustomerFallback removes the old per-channel "Mã khách
// dự phòng" map: a group's customer now comes only from CRM › Nhóm Zalo. The
// map also marked each group it named as a customer's chat, which kept that
// group from ever being a staff-only alert destination. That mark moves to
// CRM first, as one archived group per Zalo group under the code of its most
// recently active chat: the bot does not serve archived groups, every staff
// destination check already refuses a group with an archived customer row,
// and staff can restore it from the CRM archive. Nothing reads the map any
// more, so a failed move stops the boot instead of losing the mark; only
// once the marks are in CRM is the key dropped. Idempotent.
func retireComplaintGroupCustomerFallback() error {
	var unresolved int64
	if err := DB.Raw(`SELECT COUNT(*)` + complaintGroupCustomerFallbackRows + ` AND mapped.id IS NULL`).Scan(&unresolved).Error; err != nil {
		return fmt.Errorf("read the map: %w", err)
	}
	res := DB.Exec(`
		INSERT INTO crm_groups (id, tenant_id, name, description, zalo_group_id, channel_id, customer_code,
			bot_internal, needs_management, created_at, updated_at, archived_at)
		SELECT UUID(), picked.tenant_id, picked.name, 'Mã khách dự phòng cũ của kênh Zalo cá nhân',
			picked.zalo_group_id, picked.channel_id, picked.customer_code, 0, 0, NOW(3), NOW(3), NOW(3)
		FROM (
			SELECT binding.tenant_id, binding.id AS channel_id,
				SUBSTRING(mapped.external_conversation_id, 7) AS zalo_group_id,
				LEFT(COALESCE(NULLIF(TRIM(mapped.customer_name), ''), SUBSTRING(mapped.external_conversation_id, 7)), 255) AS name,
				LEFT(TRIM(JSON_UNQUOTE(JSON_EXTRACT(binding.metadata,
					CONCAT('$.complaint_group_customers.', JSON_QUOTE(mapping.conversation_id))))), 50) AS customer_code,
				ROW_NUMBER() OVER (PARTITION BY binding.tenant_id, SUBSTRING(mapped.external_conversation_id, 7)
					ORDER BY mapped.last_message_at IS NULL, mapped.last_message_at DESC, mapped.updated_at DESC, binding.id) AS pick` +
		complaintGroupCustomerFallbackRows + `
				AND mapped.id IS NOT NULL
		) AS picked
		WHERE picked.pick = 1 AND NOT EXISTS (
			SELECT 1 FROM crm_groups AS crm_group
			WHERE crm_group.tenant_id = picked.tenant_id AND TRIM(crm_group.zalo_group_id) = picked.zalo_group_id
				AND (crm_group.archived_at IS NOT NULL OR COALESCE(TRIM(crm_group.customer_code), '') <> ''
					OR EXISTS (SELECT 1 FROM crm_group_customer_codes WHERE group_id = crm_group.id)
					OR EXISTS (SELECT 1 FROM crm_group_customers WHERE group_id = crm_group.id)
					OR EXISTS (SELECT 1 FROM crm_group_owners WHERE group_id = crm_group.id AND tenant_id = crm_group.tenant_id)))
	`)
	if res.Error != nil {
		return fmt.Errorf("mark its groups in CRM: %w", res.Error)
	}
	if res.RowsAffected > 0 || unresolved > 0 {
		log.Printf("[db] old complaint group customer map: %d group(s) kept as archived CRM customer groups, %d entr(ies) without a known group", res.RowsAffected, unresolved)
	}
	res = DB.Exec(`
		UPDATE channels
		SET metadata = JSON_REMOVE(metadata, '$.complaint_group_customers')
		WHERE JSON_VALID(metadata) AND JSON_CONTAINS_PATH(metadata, 'one', '$.complaint_group_customers')
	`)
	if res.Error != nil {
		// The marks are already in CRM; the next boot drops the key.
		log.Printf("[db] failed to drop channels.metadata complaint_group_customers: %v", res.Error)
	} else if res.RowsAffected > 0 {
		log.Printf("[db] dropped the old complaint group customer map from %d channel(s)", res.RowsAffected)
	}
	return nil
}

// backfillCampaignImages copies the legacy single-image column into the new
// message_images JSON array for rows that haven't been migrated yet. Idempotent:
// it only touches rows where message_image_name is set and message_images is
// empty/NULL, so running it on every boot is harmless.
func backfillCampaignImages() {
	if !DB.Migrator().HasColumn(&models.Campaign{}, "message_images") ||
		!DB.Migrator().HasColumn(&models.Campaign{}, "message_image_name") {
		return
	}
	res := DB.Exec(`
		UPDATE campaigns
		SET message_images = JSON_ARRAY(message_image_name)
		WHERE message_image_name IS NOT NULL AND message_image_name <> ''
		  AND (message_images IS NULL
		       OR JSON_LENGTH(message_images) = 0
		       OR message_images = '')
	`)
	if res.Error != nil {
		log.Printf("[db] failed to backfill campaign message_images: %v", res.Error)
	} else if res.RowsAffected > 0 {
		log.Printf("[db] backfilled message_images for %d campaign(s)", res.RowsAffected)
	}
}

// backfillCustomerCodes seeds zalo_customer_codes / crm_group_customer_codes
// from the legacy single CustomerCode column for rows that have a code but no
// join row yet. Idempotent (the NOT EXISTS guard skips already-seeded rows), so
// running it on every boot is harmless. UUIDs come from MySQL UUID().
func backfillCustomerCodes() {
	if DB.Migrator().HasTable(&models.ZaloCustomerCode{}) {
		res := DB.Exec(`
			INSERT INTO zalo_customer_codes (id, tenant_id, zalo_customer_id, customer_code, is_primary, created_at, updated_at)
			SELECT UUID(), zc.tenant_id, zc.id, zc.customer_code, 1, NOW(), NOW()
			FROM zalo_customers zc
			WHERE zc.customer_code IS NOT NULL AND zc.customer_code <> ''
			  AND NOT EXISTS (
			      SELECT 1 FROM zalo_customer_codes zcc WHERE zcc.zalo_customer_id = zc.id
			  )
		`)
		if res.Error != nil {
			log.Printf("[db] failed to backfill zalo_customer_codes: %v", res.Error)
		} else if res.RowsAffected > 0 {
			log.Printf("[db] backfilled zalo_customer_codes for %d customer(s)", res.RowsAffected)
		}
	}

	if DB.Migrator().HasTable(&models.CRMGroupCustomerCode{}) {
		res := DB.Exec(`
			INSERT INTO crm_group_customer_codes (id, tenant_id, group_id, customer_code, is_primary, created_at, updated_at)
			SELECT UUID(), g.tenant_id, g.id, g.customer_code, 1, NOW(), NOW()
			FROM crm_groups g
			WHERE g.customer_code IS NOT NULL AND g.customer_code <> ''
			  AND NOT EXISTS (
			      SELECT 1 FROM crm_group_customer_codes gcc WHERE gcc.group_id = g.id
			  )
		`)
		if res.Error != nil {
			log.Printf("[db] failed to backfill crm_group_customer_codes: %v", res.Error)
		} else if res.RowsAffected > 0 {
			log.Printf("[db] backfilled crm_group_customer_codes for %d group(s)", res.RowsAffected)
		}
	}
}

func addUniqueConstraints() {
	constraints := []struct {
		table   string
		name    string
		columns string
	}{
		{"channels", "uq_channel_tenant_type_ext", "tenant_id, channel_type, external_id"},
		{"conversations", "uq_conv_tenant_channel_ext", "tenant_id, channel_id, external_conversation_id"},
		{"messages", "uq_msg_tenant_conv_ext", "tenant_id, conversation_id, external_message_id"},
	}

	for _, c := range constraints {
		exists, err := uniqueIndexExists(c.table, c.name)
		if err != nil {
			log.Printf("[db] failed to check index %s on %s: %v", c.name, c.table, err)
			continue
		}
		if exists {
			continue
		}

		sql := fmt.Sprintf(
			"ALTER TABLE `%s` ADD UNIQUE INDEX `%s` (%s)",
			c.table, c.name, c.columns,
		)
		if err := DB.Exec(sql).Error; err != nil {
			log.Printf("[db] failed to create unique index %s on %s: %v", c.name, c.table, err)
		}
	}
}

func uniqueIndexExists(tableName, indexName string) (bool, error) {
	var count int64
	err := DB.Raw(`
		SELECT COUNT(1)
		FROM information_schema.statistics
		WHERE table_schema = DATABASE()
		  AND table_name = ?
		  AND index_name = ?
	`, tableName, indexName).Scan(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func Close() {
	if DB != nil {
		sqlDB, _ := DB.DB()
		if sqlDB != nil {
			sqlDB.Close()
		}
	}
}
