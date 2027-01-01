import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import Fastify from 'fastify';
import { GatewayStore } from '../src/store/file-store.js';

const adminSecret = 'gateway-admin-test-secret-at-least-32-bytes';
process.env.PERSONAL_ZALO_GATEWAY_ADMIN_SECRET = adminSecret;
const { registerAccountRoutes } = await import('../src/routes/accounts.js');

async function fixture(
  sendSessionNotice: (...args: unknown[]) => Promise<string> = async () => 'sent',
  sendInternbotOrderDraft: (...args: unknown[]) => Promise<string> = async () => 'sent',
) {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-routes-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant-1',
    channelId: 'channel-1',
    importEndpoint: 'http://app:8080/api/internal/imports/personal-zalo',
    importSecret: 'channel-import-secret',
    accountExternalId: '10001',
    displayName: 'Zalo account',
  });
  await store.setAccountRuntime(account.id, {
    status: 'disconnected',
    sessionData: { cookie: [{ key: 'secret-cookie' }], imei: 'device-1', userAgent: 'agent' },
  });
  const app = Fastify({ logger: false });
  await registerAccountRoutes(app, {
    store,
    syncService: { syncAccount: async () => undefined } as never,
    pool: {
      disconnect: () => undefined,
      loginQR: async () => undefined,
      reconnect: async () => undefined,
      sendSessionNotice,
      sendInternbotOrderDraft,
    } as never,
  });
  return { app, account };
}

test('management routes fail closed without a valid bearer token', async () => {
  const { app } = await fixture();
  try {
    const missing = await app.inject({ method: 'GET', url: '/api/v1/accounts' });
    assert.equal(missing.statusCode, 401);
    const invalid = await app.inject({
      method: 'GET', url: '/api/v1/accounts', headers: { authorization: 'Bearer wrong' },
    });
    assert.equal(invalid.statusCode, 401);
  } finally {
    await app.close();
  }
});

const pngBase64 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jHioAAAAASUVORK5CYII=';
const orderDraftPayload = {
  tenantId: 'tenant-1', channelId: 'channel-1', accountExternalId: '10001', groupId: '50005',
  deliveryId: 'a'.repeat(64), filename: 'XNDH-ĐH001-KH01-1.png', imageBase64: pngBase64,
  caption: 'Bản nháp xác nhận đơn DH001',
};

test('Internbot order drafts require admin auth, strict PNG input and exact account binding', async () => {
  const calls: unknown[][] = [];
  const { app, account } = await fixture(undefined, async (...args) => {
    calls.push(args);
    return 'sent';
  });
  const url = `/api/v1/accounts/${account.id}/orders/receipt`;
  const headers = { authorization: `Bearer ${adminSecret}` };
  try {
    assert.equal((await app.inject({ method: 'POST', url, payload: orderDraftPayload })).statusCode, 401);
    assert.equal((await app.inject({ method: 'POST', url, headers, payload: {
      ...orderDraftPayload, deliveryId: 'A'.repeat(64),
    } })).statusCode, 400);
    assert.equal((await app.inject({ method: 'POST', url, headers, payload: {
      ...orderDraftPayload, imageBase64: Buffer.from('not png').toString('base64'),
    } })).statusCode, 400);
    assert.equal((await app.inject({ method: 'POST', url, headers, payload: {
      ...orderDraftPayload, filename: '../../receipt.png',
    } })).statusCode, 400);
    const mismatch = await app.inject({ method: 'POST', url, headers, payload: {
      ...orderDraftPayload, groupId: '50006', accountExternalId: '10002',
    } });
    assert.equal(mismatch.statusCode, 409);
    assert.equal(mismatch.json().error, 'account_binding_mismatch');

    assert.equal((await app.inject({ method: 'POST', url, headers, payload: orderDraftPayload })).statusCode, 204);
    assert.equal(calls.length, 1);
    const forwarded = calls[0]?.[1] as Record<string, unknown>;
    assert.equal(forwarded.width, 1);
    assert.equal(forwarded.height, 1);
    assert.ok(Buffer.isBuffer(forwarded.image));
    assert.equal('imageBase64' in forwarded, false);
  } finally {
    await app.close();
  }
});

test('Internbot order draft route maps delivery outcomes without claiming uncertain sends succeeded', async () => {
  const headers = { authorization: `Bearer ${adminSecret}` };
  const cases = [
    ['in_progress', 202, undefined],
    ['unknown', 422, 'order_draft_delivery_unknown'],
    ['binding_mismatch', 409, 'account_binding_mismatch'],
    ['group_absent', 409, 'supervisor_group_unavailable'],
    ['delivery_conflict', 409, 'delivery_id_conflict'],
    ['unavailable', 503, 'account_not_connected'],
    ['roster_unavailable', 503, 'supervisor_roster_unavailable'],
  ] as const;
  for (const [outcome, status, error] of cases) {
    const { app, account } = await fixture(undefined, async () => outcome);
    try {
      const response = await app.inject({
        method: 'POST', url: `/api/v1/accounts/${account.id}/orders/receipt`, headers, payload: orderDraftPayload,
      });
      assert.equal(response.statusCode, status, outcome);
      if (error) assert.equal(response.json().error, error);
    } finally {
      await app.close();
    }
  }
});

const orderNoticePayload = {
  tenantId: 'tenant-1', channelId: 'channel-1', accountExternalId: '10001', groupId: '50005',
  deliveryId: 'd'.repeat(64), text: 'Dạ đơn hàng DH001 của anh/chị đang được giao ạ.',
};

test('order notices require admin auth, plain text and exact account binding', async () => {
  const calls: unknown[][] = [];
  const { app, account } = await fixture(undefined, async (...args) => {
    calls.push(args);
    return 'sent';
  });
  const url = `/api/v1/accounts/${account.id}/orders/notice`;
  const headers = { authorization: `Bearer ${adminSecret}` };
  try {
    assert.equal((await app.inject({ method: 'POST', url, payload: orderNoticePayload })).statusCode, 401);
    for (const bad of [
      { deliveryId: 'D'.repeat(64) },
      { text: '' },
      { text: ' padded ' },
      { text: 'x'.repeat(4001) },
      { groupId: '10001' },
    ]) {
      assert.equal((await app.inject({ method: 'POST', url, headers, payload: { ...orderNoticePayload, ...bad } })).statusCode, 400);
    }
    const mismatch = await app.inject({ method: 'POST', url, headers, payload: {
      ...orderNoticePayload, groupId: '50006', accountExternalId: '10002',
    } });
    assert.equal(mismatch.statusCode, 409);
    assert.equal(mismatch.json().error, 'account_binding_mismatch');
    assert.equal(calls.length, 0);

    assert.equal((await app.inject({ method: 'POST', url, headers, payload: orderNoticePayload })).statusCode, 204);
    assert.equal(calls.length, 1);
    const forwarded = calls[0]?.[1] as Record<string, unknown>;
    assert.equal(forwarded.caption, orderNoticePayload.text);
    assert.equal(forwarded.image, undefined);
    assert.match(String(forwarded.digest), /^[0-9a-f]{64}$/);
  } finally {
    await app.close();
  }
});

test('a sent notice returns the id of its Zalo message', async () => {
  let sentId: string | undefined = '90001';
  const { app, account } = await fixture(undefined, async (_account, _input, _closed, onSent) => {
    if (sentId) (onSent as (id: string) => void)(sentId);
    return 'sent';
  });
  const request = {
    method: 'POST' as const, url: `/api/v1/accounts/${account.id}/orders/notice`,
    headers: { authorization: `Bearer ${adminSecret}` }, payload: orderNoticePayload,
  };
  try {
    const sent = await app.inject(request);
    assert.equal(sent.statusCode, 204);
    assert.equal(sent.headers['x-zalo-message-id'], '90001');
    // A repeated delivery sends nothing, so there is no id to give.
    sentId = undefined;
    const repeated = await app.inject(request);
    assert.equal(repeated.statusCode, 204);
    assert.equal(repeated.headers['x-zalo-message-id'], undefined);
  } finally {
    await app.close();
  }
});

test('order notices can go to one person instead of a group', async () => {
  const calls: unknown[][] = [];
  const { app, account } = await fixture(undefined, async (...args) => {
    calls.push(args);
    return 'sent';
  });
  const url = `/api/v1/accounts/${account.id}/orders/notice`;
  const headers = { authorization: `Bearer ${adminSecret}` };
  const { groupId: _group, ...direct } = orderNoticePayload;
  try {
    for (const bad of [
      { ...orderNoticePayload, userId: '70007' },
      { ...direct, userId: '10001' },
      { ...direct, userId: 'abc' },
      direct,
    ]) {
      assert.equal((await app.inject({ method: 'POST', url, headers, payload: bad })).statusCode, 400);
    }
    assert.equal(calls.length, 0);
    assert.equal((await app.inject({ method: 'POST', url, headers, payload: { ...direct, userId: '70007' } })).statusCode, 204);
    const forwarded = calls[0]?.[1] as Record<string, unknown>;
    assert.equal(forwarded.threadType, 'user');
    assert.equal(forwarded.groupId, '70007');
    assert.equal((await app.inject({ method: 'POST', url, headers, payload: orderNoticePayload })).statusCode, 204);
    const group = calls[1]?.[1] as Record<string, unknown>;
    assert.equal(group.threadType, 'group');
    assert.notEqual(group.digest, forwarded.digest);
  } finally {
    await app.close();
  }
});

test('order notice route maps delivery outcomes like receipts', async () => {
  const headers = { authorization: `Bearer ${adminSecret}` };
  const cases = [
    ['in_progress', 202, undefined],
    ['unknown', 422, 'order_notice_delivery_unknown'],
    ['binding_mismatch', 409, 'account_binding_mismatch'],
    ['group_absent', 409, 'group_unavailable'],
    ['delivery_conflict', 409, 'delivery_id_conflict'],
    ['unavailable', 503, 'account_not_connected'],
    ['roster_unavailable', 503, 'group_roster_unavailable'],
  ] as const;
  for (const [outcome, status, error] of cases) {
    const { app, account } = await fixture(undefined, async () => outcome);
    try {
      const response = await app.inject({
        method: 'POST', url: `/api/v1/accounts/${account.id}/orders/notice`, headers, payload: orderNoticePayload,
      });
      assert.equal(response.statusCode, status, outcome);
      if (error) assert.equal(response.json().error, error);
    } finally {
      await app.close();
    }
  }
});

test('authenticated account responses expose only operational fields and hasSession', async () => {
  const { app } = await fixture();
  try {
    const response = await app.inject({
      method: 'GET',
      url: '/api/v1/accounts',
      headers: { authorization: `Bearer ${adminSecret}` },
    });
    assert.equal(response.statusCode, 200);
    const account = response.json().accounts[0];
    assert.equal(account.hasSession, true);
    assert.equal(account.tenantId, 'tenant-1');
    for (const sensitive of ['importSecret', 'importEndpoint', 'sessionData', 'threads']) {
      assert.equal(sensitive in account, false, `${sensitive} must be redacted`);
    }
  } finally {
    await app.close();
  }
});

test('create responses are authenticated and redacted', async () => {
  const { app } = await fixture();
  try {
    const response = await app.inject({
      method: 'POST',
      url: '/api/v1/accounts',
      headers: { authorization: `Bearer ${adminSecret}` },
      payload: {
        tenantId: 'tenant-2',
        channelId: 'channel-2',
        importEndpoint: 'http://app:8080/api/internal/imports/personal-zalo',
        importSecret: 'another-import-secret',
      },
    });
    assert.equal(response.statusCode, 201);
    const account = response.json();
    assert.equal(account.tenantId, 'tenant-2');
    assert.equal(account.hasSession, false);
    assert.equal('importSecret' in account, false);
    assert.equal('importEndpoint' in account, false);
    assert.equal('threads' in account, false);
  } finally {
    await app.close();
  }
});

test('an existing account binding cannot be repointed to another channel', async () => {
  const { app, account } = await fixture();
  try {
    const response = await app.inject({
      method: 'PUT',
      url: `/api/v1/accounts/${account.id}`,
      headers: { authorization: `Bearer ${adminSecret}` },
      payload: { tenantId: account.tenantId, channelId: 'another-channel' },
    });
    assert.equal(response.statusCode, 409);
    assert.equal(response.json().error, 'account_binding_immutable');
  } finally {
    await app.close();
  }
});

test('session notices are authenticated, validated and passed to the pool', async () => {
  const calls: unknown[][] = [];
  const { app, account } = await fixture(async (...args) => {
    calls.push(args.slice(0, 2));
    assert.equal(typeof args[2], 'function', 'the pool can see when CQA stops waiting');
    return 'skipped_manual';
  });
  try {
    const url = `/api/v1/accounts/${account.id}/chatbot/session-notice`;
    const payload = { threadType: 'group', threadId: '50005', text: ' Hẹn gặp lại ', idleSince: '2026-11-28T10:00:00Z' };
    assert.equal((await app.inject({ method: 'POST', url, payload })).statusCode, 401);
    const headers = { authorization: `Bearer ${adminSecret}` };
    for (const invalid of [{ ...payload, threadType: 'room' }, { ...payload, threadId: 'abc' }, { ...payload, text: ' ' },
      { ...payload, idleSince: 'yesterday' }, { ...payload, whileCollecting: 'yes' }, { ...payload, senderId: 'Lan' }]) {
      assert.equal((await app.inject({ method: 'POST', url, headers, payload: invalid })).statusCode, 400);
    }
    const response = await app.inject({ method: 'POST', url, headers, payload });
    assert.equal(response.statusCode, 200);
    assert.deepEqual(response.json(), { status: 'skipped_manual' });
    const notice = { threadType: 'group', threadId: '50005', text: 'Hẹn gặp lại', idleSince: Date.parse('2026-11-28T10:00:00Z') };
    assert.deepEqual(calls, [[account.id, notice]]);
    for (const whileCollecting of [true, false]) {
      assert.equal((await app.inject({ method: 'POST', url, headers, payload: { ...payload, whileCollecting } })).statusCode, 200);
    }
    assert.equal((await app.inject({ method: 'POST', url, headers, payload: { ...payload, senderId: '20003' } })).statusCode, 200);
    assert.deepEqual(calls.slice(1), [[account.id, { ...notice, whileCollecting: true }], [account.id, notice],
      [account.id, { ...notice, senderId: '20003' }]]);
  } finally {
    await app.close();
  }
});

test('a session notice passes its recheck token to the pool and reports a failed check as retryable', async () => {
  const calls: unknown[][] = [];
  let outcome = 'sent';
  const { app, account } = await fixture(async (...args) => {
    calls.push(args.slice(0, 2));
    return outcome;
  });
  try {
    const url = `/api/v1/accounts/${account.id}/chatbot/session-notice`;
    const headers = { authorization: `Bearer ${adminSecret}` };
    const payload = { threadType: 'group', threadId: '50005', text: ' Nhân viên sẽ trả lời\uFEFF', recheckToken: 'signed-notice-recheck-token-0001' };
    for (const recheckToken of [42, 'short', 'x'.repeat(8_193)]) {
      assert.equal((await app.inject({ method: 'POST', url, headers, payload: { ...payload, recheckToken } })).statusCode, 400);
    }
    const sent = await app.inject({ method: 'POST', url, headers, payload });
    assert.equal(sent.statusCode, 200);
    assert.deepEqual(calls, [[account.id, {
      threadType: 'group', threadId: '50005', text: 'Nhân viên sẽ trả lời', idleSince: undefined,
      // The digest binds the text as CQA sent it, before the gateway's trim.
      recheck: { token: 'signed-notice-recheck-token-0001',
        textDigest: createHash('sha256').update(' Nhân viên sẽ trả lời\uFEFF', 'utf8').digest('hex') },
    }]]);
    outcome = 'skipped_access';
    assert.deepEqual((await app.inject({ method: 'POST', url, headers, payload })).json(), { status: 'skipped_access' });
    outcome = 'check_unavailable';
    const unavailable = await app.inject({ method: 'POST', url, headers, payload });
    assert.equal(unavailable.statusCode, 503);
    assert.equal(unavailable.json().error, 'session_notice_check_unavailable');
  } finally {
    await app.close();
  }
});

test('staff notifications require authenticated group requests and verified member IDs', async () => {
  const calls: unknown[][] = [];
  const { app, account } = await fixture(undefined, async (...args) => {
    calls.push(args);
    return 'sent';
  });
  const headers = { authorization: `Bearer ${adminSecret}` };
  try {
    for (const [kind, base] of [['notice', orderNoticePayload], ['receipt', orderDraftPayload]] as const) {
      const url = `/api/v1/accounts/${account.id}/staff/${kind}`;
      const valid = { ...base, staffMemberIds: ['70007'] };
      assert.equal((await app.inject({ method: 'POST', url, payload: valid })).statusCode, 401);
      for (const staffMemberIds of [undefined, [], ['70007', '70007'], ['10001'], ['bad']]) {
        const payload = { ...base, staffMemberIds };
        assert.equal((await app.inject({ method: 'POST', url, headers, payload })).statusCode, 400);
      }
      const { groupId: _group, ...direct } = valid;
      assert.equal((await app.inject({ method: 'POST', url, headers, payload: { ...direct, userId: '70007' } })).statusCode, 400);
      assert.equal((await app.inject({ method: 'POST', url, headers, payload: valid })).statusCode, 204);
      const forwarded = calls.at(-1)?.[1] as Record<string, unknown>;
      assert.deepEqual(forwarded.staffMemberIds, ['70007']);
    }
    assert.equal(calls.length, 2);
  } finally {
    await app.close();
  }
});
