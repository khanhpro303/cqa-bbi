import { createHash, randomUUID, timingSafeEqual } from 'node:crypto';
import type { FastifyInstance } from 'fastify';
import { config } from '../config.js';
import { logger } from '../logger.js';
import { registerDeliveryAttentionRoutes } from './delivery-attention.js';
import { registerInternbotOrderDraftRoute, registerOrderNoticeRoute, registerStaffNotificationRoutes } from './internbot-order-draft.js';
import { registerPersonalZaloReconciliationRoute } from './reconciliation-delivery.js';
import { registerScheduledReconciliationRoute } from './reconciliation-scheduled.js';
import { registerInternalWorkDeliveryRoute } from './internal-work-delivery.js';
import { registerStaffReplyRoute } from './staff-reply.js';
import type { GatewayStore } from '../store/file-store.js';
import type { SyncService } from '../sync/sync-service.js';
import type { ZaloAccountPool } from '../zalo/account-pool.js';
import { contactSources, type ContactSource } from '../zalo/contacts.js';

interface AccountRouteDeps {
  store: GatewayStore;
  syncService: SyncService;
  pool: ZaloAccountPool;
}

export async function registerAccountRoutes(app: FastifyInstance, deps: AccountRouteDeps): Promise<void> {
  await app.register(async (accounts) => {
    accounts.addHook('onRequest', async (request, reply) => {
      if (config.adminSecret.length < 32) {
        return reply.status(503).send({ error: 'gateway_admin_auth_unavailable' });
      }
      const authorization = request.headers.authorization || '';
      const token = authorization.startsWith('Bearer ') ? authorization.slice(7) : '';
      const expected = createHash('sha256').update(config.adminSecret).digest();
      const actual = createHash('sha256').update(token).digest();
      if (!token || !timingSafeEqual(actual, expected)) {
        return reply.status(401).send({ error: 'invalid_gateway_admin_token' });
      }
    });
    registerAuthorizedAccountRoutes(accounts, deps);
    registerDeliveryAttentionRoutes(accounts, deps.store);
    registerInternbotOrderDraftRoute(accounts, deps.store, deps.pool);
    registerOrderNoticeRoute(accounts, deps.store, deps.pool);
    registerStaffNotificationRoutes(accounts, deps.store, deps.pool);
    registerPersonalZaloReconciliationRoute(accounts, deps.pool);
    registerScheduledReconciliationRoute(accounts, deps.store, deps.pool);
    registerInternalWorkDeliveryRoute(accounts, deps.store, deps.pool);
    registerStaffReplyRoute(accounts, deps.store, deps.pool);
  });
}

function registerAuthorizedAccountRoutes(app: FastifyInstance, deps: AccountRouteDeps): void {
  app.get('/api/v1/accounts', async () => {
    return {
      accounts: (await deps.store.listAccounts()).map(sanitizeAccount),
    };
  });

  app.get('/api/v1/accounts/:accountId', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const account = await deps.store.getAccount(accountId);
    if (!account) {
      return reply.status(404).send({ error: 'account_not_found' });
    }
    return sanitizeAccount(account);
  });

  app.get('/api/v1/accounts/:accountId/roster', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const account = await deps.store.getAccount(accountId);
    if (!account) return reply.status(404).send({ error: 'account_not_found' });
    try {
      return await deps.pool.captureRoster(accountId);
    } catch (error) {
      return reply.status(409).send({ error: error instanceof Error ? error.message : 'account_not_connected' });
    }
  });

  app.get('/api/v1/accounts/:accountId/group-memberships', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const account = await deps.store.getAccount(accountId);
    if (!account) return reply.status(404).send({ error: 'account_not_found' });
    const query = request.query as { ids?: unknown; details?: unknown; members?: unknown };
    const groupIDs = typeof query.ids === 'string'
      ? [...new Set(query.ids.split(',').map((id) => id.trim()).filter(Boolean))].sort()
      : [];
    if (groupIDs.length === 0 || groupIDs.length > 20 || groupIDs.some((id) => !/^\d{1,64}$/.test(id)) ||
        (query.details !== undefined && query.details !== '1') ||
        (query.members !== undefined && query.members !== '1') ||
        (query.details === '1' && (groupIDs.length !== 1 || query.members === '1'))) {
      return reply.status(400).send({ error: 'invalid_group_membership_query' });
    }
    try {
      return query.members === '1'
        ? await deps.pool.getGroupMemberships(accountId, groupIDs, false, true)
        : await deps.pool.getGroupMemberships(accountId, groupIDs, query.details === '1');
    } catch (error) {
      const reason = error instanceof Error ? error.message : '';
      const code = reason === 'account_not_connected' || reason === 'account_connection_changed'
        ? reason
        : 'group_membership_unavailable';
      return reply.status(code === 'account_not_connected' || code === 'account_connection_changed' ? 409 : 503)
        .send({ error: code });
    }
  });

  // Names and photos for Zalo IDs that CQA already has from a member list.
  app.get('/api/v1/accounts/:accountId/profiles', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const account = await deps.store.getAccount(accountId);
    if (!account) return reply.status(404).send({ error: 'account_not_found' });
    const { ids: rawIDs } = request.query as { ids?: unknown };
    const ids = typeof rawIDs === 'string' ? [...new Set(rawIDs.split(','))] : [];
    if (ids.length === 0 || ids.length > 100 || ids.some((id) => !/^\d{1,64}$/.test(id))) {
      return reply.status(400).send({ error: 'invalid_profile_query' });
    }
    try {
      return await deps.pool.getProfiles(accountId, ids);
    } catch (error) {
      if (error instanceof Error && error.message === 'account_not_connected') {
        return reply.status(409).send({ error: error.message });
      }
      logger.warn(`[zalo:${accountId}] profiles unavailable`, error);
      return reply.status(503).send({ error: 'zalo_profiles_unavailable' });
    }
  });

  // People the account can see, for an admin to link to a CQA profile.
  app.get('/api/v1/accounts/:accountId/contacts', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    if (!await deps.store.getAccount(accountId)) return reply.status(404).send({ error: 'account_not_found' });
    const { q, id, group_id: groupId, sources, refresh, limit = '30' } = request.query as Record<string, unknown>;
    const wanted = typeof sources === 'string' ? sources.split(',') : undefined;
    const validID = (value: unknown) => value === undefined || (typeof value === 'string' && /^\d{1,64}$/.test(value));
    if ((q !== undefined && (typeof q !== 'string' || q.length > 256)) || !validID(id) || !validID(groupId) ||
        (sources !== undefined && !wanted?.every((source) => contactSources.includes(source as ContactSource))) ||
        (refresh !== undefined && refresh !== '1') || typeof limit !== 'string' || !/^(?:[1-9]\d?|100)$/.test(limit)) {
      return reply.status(400).send({ error: 'invalid_contact_query' });
    }
    try {
      return await deps.pool.getContacts(accountId, {
        search: q as string | undefined, id: id as string | undefined, groupId: groupId as string | undefined,
        sources: wanted as ContactSource[] | undefined, refresh: refresh === '1', limit: Number(limit),
      });
    } catch (error) {
      const reason = error instanceof Error ? error.message : '';
      if (reason === 'account_not_connected' || reason === 'account_connection_changed') {
        return reply.status(409).send({ error: reason });
      }
      logger.warn(`[zalo:${accountId}] contacts unavailable`, error);
      return reply.status(503).send({ error: 'zalo_contacts_unavailable' });
    }
  });

  app.post('/api/v1/accounts', async (request, reply) => {
    const body = request.body as {
      tenantId?: string;
      channelId?: string;
      importEndpoint?: string;
      importSecret?: string;
      accountExternalId?: string;
      displayName?: string;
    };

    if (!body?.tenantId || !body?.channelId || !body?.importEndpoint || !body?.importSecret) {
      return reply.status(400).send({
        error: 'tenantId, channelId, importEndpoint, importSecret are required',
      });
    }

    const account = await deps.store.saveAccount(
      {
        tenantId: body.tenantId,
        channelId: body.channelId,
        importEndpoint: body.importEndpoint,
        importSecret: body.importSecret,
        accountExternalId: body.accountExternalId,
        displayName: body.displayName,
      },
      randomUUID(),
    );

    return reply.status(201).send(sanitizeAccount(account));
  });

  app.put('/api/v1/accounts/:accountId', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const current = await deps.store.getAccount(accountId);
    if (!current) {
      return reply.status(404).send({ error: 'account_not_found' });
    }

    const body = request.body as {
      tenantId?: string;
      channelId?: string;
      importEndpoint?: string;
      importSecret?: string;
      accountExternalId?: string;
      displayName?: string;
    };

    let account;
    try {
      account = await deps.store.saveAccount(
        {
          tenantId: body.tenantId || current.tenantId,
          channelId: body.channelId || current.channelId,
          importEndpoint: body.importEndpoint || current.importEndpoint,
          importSecret: body.importSecret || current.importSecret,
          accountExternalId: body.accountExternalId || current.accountExternalId,
          displayName: body.displayName || current.displayName,
        },
        accountId,
      );
    } catch (error) {
      if (error instanceof Error && error.message === 'account_binding_immutable') {
        return reply.status(409).send({ error: 'account_binding_immutable' });
      }
      throw error;
    }

    return sanitizeAccount(account);
  });

  // Called by CQA when it deletes the channel an account imports into, so the
  // account stops listening to Zalo and stops posting to a channel that no
  // longer exists.
  app.delete('/api/v1/accounts/:accountId', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    deps.pool.disconnect(accountId);
    const deleted = await deps.store.deleteAccount(accountId);
    if (!deleted) {
      return reply.status(404).send({ error: 'account_not_found' });
    }
    return { status: 'deleted' };
  });

  app.post('/api/v1/accounts/:accountId/login/qr', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const account = await deps.store.getAccount(accountId);
    if (!account) {
      return reply.status(404).send({ error: 'account_not_found' });
    }
    void deps.pool.loginQR(accountId).catch((error) => logger.warn('Gateway QR login failed', error));
    return reply.status(202).send({ status: 'qr_pending' });
  });

  app.post('/api/v1/accounts/:accountId/reconnect', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const account = await deps.store.getAccount(accountId);
    if (!account?.sessionData?.imei) {
      return reply.status(400).send({ error: 'session_not_found' });
    }
    void deps.pool.reconnect(accountId, account.sessionData).catch((error) => logger.warn('Gateway reconnect failed', error));
    return { status: 'connecting' };
  });

  app.post('/api/v1/accounts/:accountId/chatbot/session-notice', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    const body = (request.body ?? {}) as {
      threadType?: unknown; threadId?: unknown; text?: unknown; idleSince?: unknown; recheckToken?: unknown;
      senderId?: unknown; whileCollecting?: unknown;
    };
    const text = typeof body.text === 'string' ? body.text.trim() : '';
    const idleSince = typeof body.idleSince === 'string' ? Date.parse(body.idleSince) : Number.NaN;
    if ((body.threadType !== 'user' && body.threadType !== 'group') || typeof body.threadId !== 'string' ||
        !/^[0-9]{1,64}$/.test(body.threadId) || !text || text.length > 4000 ||
        (body.idleSince !== undefined && Number.isNaN(idleSince)) ||
        (body.senderId !== undefined && (typeof body.senderId !== 'string' || !/^[0-9]{1,64}$/.test(body.senderId))) ||
        (body.whileCollecting !== undefined && typeof body.whileCollecting !== 'boolean') ||
        (body.recheckToken !== undefined &&
          (typeof body.recheckToken !== 'string' || body.recheckToken.length < 16 || body.recheckToken.length > 8_192))) {
      return reply.status(400).send({ error: 'invalid_session_notice' });
    }
    if (!await deps.store.getAccount(accountId)) return reply.status(404).send({ error: 'account_not_found' });
    try {
      const status = await deps.pool.sendSessionNotice(accountId, {
        threadType: body.threadType, threadId: body.threadId, text,
        idleSince: Number.isNaN(idleSince) ? undefined : idleSince,
        ...(typeof body.senderId === 'string' && { senderId: body.senderId }),
        ...(body.whileCollecting && { whileCollecting: true as const }),
        // The digest binds the text exactly as CQA sent it, before the trim.
        ...(typeof body.recheckToken === 'string' && typeof body.text === 'string' && { recheck: {
          token: body.recheckToken, textDigest: createHash('sha256').update(body.text, 'utf8').digest('hex'),
        } }),
        // CQA stopped waiting (its own timeout): it will ask again, so a
        // notice still queued here must not go out as well.
      }, () => reply.raw.destroyed);
      if (status === 'unavailable') return reply.status(409).send({ error: 'account_not_connected' });
      // CQA could not run its last check: nothing was sent, CQA retries.
      if (status === 'check_unavailable') return reply.status(503).send({ error: 'session_notice_check_unavailable' });
      return { status };
    } catch (error) {
      logger.warn(`[zalo:${accountId}] session notice failed`, error);
      return reply.status(502).send({ error: 'session_notice_failed' });
    }
  });

  app.post('/api/v1/accounts/:accountId/sync', async (request, reply) => {
    const { accountId } = request.params as { accountId: string };
    try {
      await deps.syncService.syncAccount(accountId);
      return reply.status(202).send({ status: 'queued' });
    } catch (error) {
      return reply.status(500).send({ error: String(error) });
    }
  });
}

function sanitizeAccount(account: Awaited<ReturnType<GatewayStore['getAccount']>> & object) {
  if (!account) return account;
  return {
    id: account.id,
    tenantId: account.tenantId,
    channelId: account.channelId,
    accountExternalId: account.accountExternalId,
    status: account.status,
    displayName: account.displayName,
    avatarUrl: account.avatarUrl,
    zaloUid: account.zaloUid,
    qrImage: account.qrImage,
    qrGeneratedAt: account.qrGeneratedAt,
    hasSession: Boolean(account.sessionData?.imei),
    lastError: account.lastError,
    lastImportedAt: account.lastImportedAt,
    syncBlockedReason: account.syncBlockedReason,
    syncBlockedAt: account.syncBlockedAt,
    createdAt: account.createdAt,
    updatedAt: account.updatedAt,
  };
}
