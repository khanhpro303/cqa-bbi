package handlers

import "gorm.io/gorm"

// crmOrderTrackingSource keeps delivered OA confirmations and includes orders
// sent through personal Zalo or created directly by either Zalo chatbot.
func crmOrderTrackingSource(database *gorm.DB, tenantID string) *gorm.DB {
	notices := database.Table("cloudify_order_confirmations AS notice").
		Select(`notice.id, notice.tenant_id, notice.event_id, notice.order_id, notice.order_code,
			notice.customer_code, notice.customer_ma, notice.customer_erp_id, notice.customer_name, notice.group_name,
			notice.delivered_at, notice.delivered_at AS sort_at, notice.confirmed_at, notice.sender_id, notice.sender_name,
			notice.text, notice.message_id, notice.quote_message_id, notice.evidence_content_type,
			notice.customer_ma AS debt_customer_ma`).
		Where("notice.tenant_id = ? AND notice.delivered_at IS NOT NULL", tenantID)

	// Existing direct creates may have an ERP ID in the response before the
	// watcher takes its first snapshot. Accept the locally sent ID if present.
	direct := database.Table("order_actions AS action").
		Select(`action.id, action.tenant_id, '' AS event_id,
			COALESCE(NULLIF(action.order_id, 0), snapshot.order_id,
				JSON_VALUE(IF(JSON_VALID(action.result), action.result, '{}'), '$.data.id' RETURNING UNSIGNED),
				JSON_VALUE(IF(JSON_VALID(action.result), action.result, '{}'), '$.data[0].id' RETURNING UNSIGNED),
				JSON_VALUE(IF(JSON_VALID(action.result), action.result, '{}'), '$.result.id' RETURNING UNSIGNED),
				JSON_VALUE(IF(JSON_VALID(action.result), action.result, '{}'), '$.id' RETURNING UNSIGNED), 0) AS order_id,
			action.order_code, action.customer_code, COALESCE(snapshot.customer_erp_label, '') AS customer_ma,
			COALESCE(snapshot.customer_erp_id, 0) AS customer_erp_id, action.customer_name,
			COALESCE(chat.name, '') AS group_name, NULL AS delivered_at, action.confirmed_at AS sort_at,
			action.confirmed_at, action.zalo_user_id AS sender_id, action.customer_name AS sender_name,
			'' AS text, '' AS message_id, '' AS quote_message_id, '' AS evidence_content_type,
			action.customer_erp_ma AS debt_customer_ma`).
		Joins("JOIN channels AS channel ON channel.tenant_id = action.tenant_id AND channel.id = action.channel_id").
		Joins(`LEFT JOIN crm_groups AS chat ON chat.tenant_id = action.tenant_id
			AND chat.channel_id = action.channel_id AND CAST(chat.zalo_group_id AS BINARY) = CAST(action.zalo_group_id AS BINARY)
			AND action.zalo_group_id <> ''`).
		Joins(`LEFT JOIN cloudify_order_snapshots AS snapshot ON snapshot.tenant_id = action.tenant_id
			AND BINARY snapshot.order_code = BINARY action.order_code AND BINARY snapshot.customer_code = BINARY action.customer_code`).
		Where(`action.tenant_id = ? AND action.kind = 'create' AND action.agent_type = 'public' AND action.status = 'done' AND action.confirmed_at IS NOT NULL
			AND action.order_code <> '' AND channel.channel_type IN ('zalo_oa', 'personal_zalo_import')`, tenantID).
		Where(`NOT EXISTS (SELECT 1 FROM cloudify_order_confirmations AS sent
			WHERE sent.tenant_id = action.tenant_id AND BINARY sent.order_code = BINARY action.order_code
			AND BINARY sent.customer_code = BINARY action.customer_code AND sent.delivered_at IS NOT NULL)`)

	// A personal delivery checkpoint identifies the customer-facing send.
	// Supervisor-only Internbot drafts do not count as customer notices.
	personal := database.Table("cloudify_order_events AS event").
		Select(`CONCAT(event.id, '~', BINARY target.group_id) AS id, event.tenant_id, event.id AS event_id, event.order_id,
			event.order_code, event.customer_code, COALESCE(event.customer_erp_label, '') AS customer_ma,
			event.customer_erp_id, event.customer_name, COALESCE(chat.name, '') AS group_name,
			NULL AS delivered_at, event.created_at AS sort_at, NULL AS confirmed_at, '' AS sender_id, '' AS sender_name,
			'' AS text, '' AS message_id, '' AS quote_message_id, '' AS evidence_content_type,
			COALESCE(event.customer_erp_label, '') AS debt_customer_ma`).
		Joins(`CROSS JOIN JSON_TABLE(IF(JSON_VALID(event.internbot_draft_progress), event.internbot_draft_progress, '{}'),
			'$.Targets[*]' COLUMNS (
				group_id VARCHAR(36) PATH '$.Recipient.GroupID',
				customer_delivery TINYINT PATH '$.Recipient.CustomerDelivery',
				next_page INT PATH '$.NextPage'
			)) AS target`).
		Joins("LEFT JOIN crm_groups AS chat ON chat.tenant_id = event.tenant_id AND BINARY chat.id = BINARY target.group_id").
		Where(`event.tenant_id = ? AND event.kind = 'created' AND event.internbot_draft_status = 'sent'
			AND target.customer_delivery = 1 AND target.next_page > 0 AND target.group_id <> ''`, tenantID).
		Where(`NOT EXISTS (SELECT 1 FROM cloudify_order_confirmations AS sent
			WHERE sent.tenant_id = event.tenant_id AND sent.order_id = event.order_id AND sent.delivered_at IS NOT NULL)
			AND NOT EXISTS (SELECT 1 FROM order_actions AS action
				JOIN channels AS channel ON channel.tenant_id = action.tenant_id AND channel.id = action.channel_id
				WHERE action.tenant_id = event.tenant_id AND BINARY action.order_code = BINARY event.order_code
				AND BINARY action.customer_code = BINARY event.customer_code
				AND action.kind = 'create' AND action.agent_type = 'public' AND action.status = 'done' AND action.confirmed_at IS NOT NULL
				AND channel.channel_type IN ('zalo_oa', 'personal_zalo_import'))`)

	return database.Table("(? UNION ALL ? UNION ALL ?) AS tracking", notices, direct, personal)
}
