import assert from 'node:assert/strict';
import { createHash, createHmac, randomBytes } from 'node:crypto';
import { EventEmitter } from 'node:events';
import fs from 'node:fs/promises';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import test, { type TestContext } from 'node:test';
import Fastify from 'fastify';
import { GatewayStore } from '../src/store/file-store.js';
import type { InternalWorkDelivery } from '../src/zalo/account-pool.js';

const secret = randomBytes(32).toString('hex');
process.env.PERSONAL_ZALO_GATEWAY_ADMIN_SECRET = secret;
const { registerAccountRoutes } = await import('../src/routes/accounts.js');
const { ZaloAccountPool } = await import('../src/zalo/account-pool.js');
const { Zalo, ZaloApiError } = createRequire(import.meta.url)('zca-js');
const url = '/api/v1/internal-work/delivery';
const binding = { tenantId: 'tenant-1', channelId: 'channel-1', accountExternalId: '10001' };
const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jStUAAAAASUVORK5CYII=', 'base64');
const jpeg = Buffer.from('ffd8ffc0000b080001000201011100ffda', 'hex');
const pdf = Buffer.from('%PDF-1.7\nSynthetic internal work');
const text = 'Châu ơi, nhắc em chốt lịch trước 16:30.';

function body(overrides: Record<string, string> = {}): Record<string, string> {
  return { ...binding, recipientId: '20002', deliveryId: 'notice-1', sentAt: new Date().toISOString(), text, ...overrides };
}

function headers(payload: Record<string, string>): Record<string, string> {
  const mediaDigest = createHash('sha256').update(Buffer.from(payload.data || '', 'base64')).digest('hex');
  const signature = createHmac('sha256', secret).update([
    'cqa-internal-work-v1', payload.tenantId, payload.channelId, payload.accountExternalId, payload.recipientId,
    payload.deliveryId, payload.sentAt, payload.text || '', payload.filename || '', payload.contentType || '', mediaDigest,
  ].join('\0')).digest('hex');
  return { authorization: `Bearer ${secret}`, 'x-cqa-internal-work-signature': signature };
}

async function newStore(t: TestContext) {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-internal-work-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const file = path.join(dir, 'state.json');
  const store = new GatewayStore(file);
  await store.init();
  const account = await store.saveAccount({
    ...binding, importEndpoint: 'http://app:8080/api/internal/imports/personal-zalo',
    importSecret: 'fake-channel-import-secret', displayName: 'Internal Zalo account',
  });
  return { store, file, account };
}

test('internal work route authenticates the exact bot, recipient and payload', async (t) => {
  const { store, account } = await newStore(t);
  const calls = t.mock.fn(async (_accountId: string, _input: InternalWorkDelivery) => ({ status: 'sent', messageId: '90001' }));
  const app = Fastify({ logger: false });
  t.after(() => app.close());
  await registerAccountRoutes(app, { store, syncService: {} as never, pool: { sendInternalWork: calls } as never });

  const original = body();
  assert.equal((await app.inject({ method: 'POST', url, payload: original })).statusCode, 401);
  assert.equal((await app.inject({
    method: 'POST', url, headers: headers(original), payload: { ...original, recipientId: '30003' },
  })).statusCode, 403);
  for (const [key, value] of [['tenantId', 'other'], ['channelId', 'other'], ['accountExternalId', '10002']]) {
    const payload = body({ [key]: value });
    assert.equal((await app.inject({ method: 'POST', url, headers: headers(payload), payload })).statusCode, 409);
  }
  for (const [key, value] of [['recipientId', binding.accountExternalId], ['sentAt', '2020-01-01T00:00:00Z']]) {
    const payload = body({ [key]: value });
    assert.equal((await app.inject({ method: 'POST', url, headers: headers(payload), payload })).statusCode, 400);
  }
  const forgedGroup = { ...original, mentionId: '30003', memberIds: ['30003'] };
  assert.equal((await app.inject({ method: 'POST', url, headers: headers(original), payload: forgedGroup })).statusCode, 403);
  assert.equal(calls.mock.callCount(), 0);
  const response = await app.inject({ method: 'POST', url, headers: headers(original), payload: original });
  assert.deepEqual(response.json(), { status: 'sent', messageId: '90001' });
  assert.equal(calls.mock.calls[0]?.arguments[0], account.id);
  assert.equal(calls.mock.calls[0]?.arguments[1].recipientId, '20002');
  const digest = calls.mock.calls[0]?.arguments[1].digest;
  const renewed = { ...original, sentAt: new Date(Date.now() + 100).toISOString() };
  await app.inject({ method: 'POST', url, headers: headers(renewed), payload: renewed });
  assert.equal(calls.mock.calls[1]?.arguments[1].digest, digest);

  for (const [filename, contentType, data, dimensions] of [
    ['ảnh.png', 'image/png', png, { width: 1, height: 1 }],
    ['ảnh.jpg', 'image/jpeg', jpeg, { width: 2, height: 1 }],
    ['hướng dẫn.pdf', 'application/pdf', pdf, {}],
    ['𠀀'.repeat(100) + '.pdf', 'application/pdf', pdf, {}],
  ] as const) {
    const payload = body({ text: '', filename, contentType, data: data.toString('base64') });
    const signed = headers(payload);
    const altered = { ...payload, data: Buffer.concat([data, Buffer.from('extra')]).toString('base64') };
    assert.equal((await app.inject({ method: 'POST', url, headers: signed, payload: altered })).statusCode, 403);
    assert.equal((await app.inject({ method: 'POST', url, headers: signed, payload })).statusCode, 200);
    assert.deepEqual(calls.mock.calls.at(-1)?.arguments[1].media, { filename, data, ...dimensions });
  }
  const wrongMedia = body({ text: '', filename: 'ảnh.png', contentType: 'image/png', data: pdf.toString('base64') });
  assert.equal((await app.inject({ method: 'POST', url, headers: headers(wrongMedia), payload: wrongMedia })).statusCode, 415);
});

class TestListener extends EventEmitter {
  start() {}
  requestOldMessages() {}
  stop() {}
  async close() {}
}

async function connected(
  t: TestContext, sendMessage: (...args: unknown[]) => Promise<unknown>, members?: string[], groupInfo: Record<string, unknown> = {},
  globalIds: Record<string, string> = {}, onProfiles: (ids: string[]) => void = () => {},
) {
  const originalURL = process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
  const originalSecret = process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = 'http://app:8080';
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = randomBytes(32).toString('hex');
  const { store, file, account } = await newStore(t);
  await store.setAccountRuntime(account.id, { sessionData: { cookie: [], imei: 'test-device', userAgent: 'test-agent' } });
  const listener = new TestListener();
  const login = t.mock.method(Zalo.prototype, 'login', async () => ({
    listener, getOwnId: () => binding.accountExternalId, getUserInfo: async () => ({}),
    getAllFriends: async () => [], getAllGroups: async () => ({ gridVerMap: members ? { '30003': '1' } : {} }), sendMessage,
    getGroupInfo: async () => ({ gridInfoMap: { '30003': {
      // The shape Zalo returns in production: only memVerList names the members.
      groupId: '30003', hasMoreMember: 0, totalMember: members?.length, memberIds: [], currentMems: [],
      memVerList: members?.map((id) => `${id}_0`), ...groupInfo,
    } } }),
    getGroupMembersInfo: async (ids: string[]) => {
      onProfiles(ids);
      return { profiles: Object.fromEntries(ids.map((id) => [`${id}_0`, { displayName: `Zalo ${id}`, globalId: globalIds[id] }])) };
    },
  }));
  const pool = new ZaloAccountPool(store);
  t.after(async () => {
    await pool.shutdown(1_000);
    if (originalURL === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    else process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = originalURL;
    if (originalSecret === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
    else process.env.PERSONAL_ZALO_CHATBOT_SECRET = originalSecret;
  });
  await pool.bootstrapReconnects();
  assert.equal((await store.getAccount(account.id))?.status, 'connected');
  return { pool, store, file, account, listener, login };
}

function delivery(overrides: Partial<InternalWorkDelivery> = {}): InternalWorkDelivery {
  return { ...binding, recipientId: '20002', deliveryId: 'notice-1', digest: 'f'.repeat(64),
    expiresAt: Date.now() + 60_000, text, ...overrides };
}

test('internal work text needs a confirmed private receipt even after a recent manual reply', async (t) => {
  const send = t.mock.fn(async (..._args: unknown[]) => {
    const echo = {
      isSelf: true, type: 0, threadId: '20002',
      data: { msgId: '90001', uidFrom: '10001', msgType: 'webchat', ts: String(Date.now()), content: text },
    };
    for (const handler of connection.listener.listeners('message')) await handler(echo);
    return { message: { msgId: '90001' }, attachment: [] };
  });
  const connection = await connected(t, send);
  const { pool, store, file, account } = connection;
  await store.noteManualChatbotReply(account.id, 'user', '20002', Date.now());
  const manual = t.mock.method(store, 'noteManualChatbotReply');
  const input = delivery();
  assert.deepEqual(await pool.sendInternalWork(account.id, { ...input, channelId: 'different' }), { status: 'binding_mismatch' });
  assert.deepEqual(await pool.sendInternalWork(account.id, input, () => true), { status: 'unavailable' });
  assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'sent', messageId: '90001' });
  assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'sent', messageId: '90001' });
  assert.deepEqual(await pool.sendInternalWork(account.id, { ...input, recipientId: '30003', digest: 'a'.repeat(64) }), { status: 'delivery_conflict' });
  assert.deepEqual(send.mock.calls.map((call) => call.arguments), [[text, '20002', 0]]);
  assert.equal(manual.mock.callCount(), 0);
  const reopened = await new GatewayStore(file).getAccount(account.id);
  assert.equal(reopened?.scheduledFileDeliveries?.['internal-work:notice-1'].messageId, '90001');
});

test('a zero private receipt stays unconfirmed on replay', async (t) => {
  const send = t.mock.fn(async () => ({ message: { msgId: '0' } }));
  const { pool, account } = await connected(t, send);
  const input = delivery();
  assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'unknown' });
  assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'unknown' });
  assert.equal(send.mock.callCount(), 1);
});

test('media goes to the private chat and a reply without a Zalo receipt is never retried', async (t) => {
  const send = t.mock.fn(async (..._args: unknown[]) => ({ message: null, attachment: [] }));
  const { pool, account, file } = await connected(t, send);
  const input = delivery({ text: '', media: { filename: 'ảnh.png', data: png, width: 1, height: 1 } });
  assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'unknown' });
  assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'unknown' });
  assert.deepEqual(send.mock.calls.map((call) => call.arguments), [[
    { msg: '', attachments: [{ data: png, filename: 'ảnh.png', metadata: { totalSize: png.length, width: 1, height: 1 } }] },
    '20002', 0,
  ]]);
  const reopened = await new GatewayStore(file).getAccount(account.id);
  assert.equal(reopened?.scheduledFileDeliveries?.['internal-work:notice-1'].status, 'unknown');
});

test('a coded Zalo rejection is unavailable, while an uncoded transport failure remains terminal', async (t) => {
  const rejectedSend = t.mock.fn(async () => { throw new ZaloApiError('recipient rejected', 201); });
  const rejected = await connected(t, rejectedSend);
  const rejectedInput = delivery();
  assert.deepEqual(await rejected.pool.sendInternalWork(rejected.account.id, rejectedInput), { status: 'unavailable' });
  assert.deepEqual(await rejected.pool.sendInternalWork(rejected.account.id, rejectedInput), { status: 'unavailable' });
  assert.equal(rejectedSend.mock.callCount(), 2, 'a confirmed non-delivery can be safely retried');

  const timeoutSend = t.mock.fn(async () => { throw new Error('socket timed out after request upload'); });
  const ambiguous = await connected(t, timeoutSend);
  const ambiguousInput = delivery({ deliveryId: 'notice-timeout', digest: 'e'.repeat(64) });
  assert.deepEqual(await ambiguous.pool.sendInternalWork(ambiguous.account.id, ambiguousInput), { status: 'unknown' });
  assert.deepEqual(await ambiguous.pool.sendInternalWork(ambiguous.account.id, ambiguousInput), { status: 'unknown' });
  assert.equal(timeoutSend.mock.callCount(), 1, 'an ambiguous send is never retried');
});

test('a coded media rejection preserves the existing unknown and no-retry behavior', async (t) => {
  const send = t.mock.fn(async () => { throw new ZaloApiError('media rejected', 202); });
  const { pool, account } = await connected(t, send);
  const input = delivery({ text: '', media: { filename: 'ảnh.png', data: png, width: 1, height: 1 } });
  assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'unknown' });
  assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'unknown' });
  assert.equal(send.mock.callCount(), 1);
});

test('a concurrent retry is held while its first Zalo send is in flight', { timeout: 5_000 }, async (t) => {
  let unblockSend!: () => void;
  let noteStarted!: () => void;
  const waiting = new Promise<void>((resolve) => { unblockSend = resolve; });
  const started = new Promise<void>((resolve) => { noteStarted = resolve; });
  const send = t.mock.fn(async () => {
    noteStarted();
    await waiting;
    return { message: { msgId: '90001' }, attachment: [] };
  });
  const { pool, account } = await connected(t, send);
  const input = delivery();
  const first = pool.sendInternalWork(account.id, input);
  await started;
  try {
    assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'in_progress' });
  } finally {
    unblockSend();
  }
  assert.deepEqual(await first, { status: 'sent', messageId: '90001' });
  assert.equal(send.mock.callCount(), 1);
});

test('group assignment verifies every member again before sending media', async (t) => {
  const members = ['10001', '20002'];
  const send = t.mock.fn(async (..._args: unknown[]) => ({ message: { msgId: '90001' }, attachment: [] }));
  const { pool, account } = await connected(t, send, members);
  const input = delivery({ recipientId: '30003', group: { mentionId: '20002', memberIds: ['20002'] } });
  assert.deepEqual(await pool.sendInternalWork(account.id, input), { status: 'sent', messageId: '90001' });
  assert.deepEqual(send.mock.calls[0].arguments, [
    { msg: '@Đồng nghiệp ' + text, mentions: [{ uid: '20002', pos: 0, len: '@Đồng nghiệp'.length }] }, '30003', 1,
  ]);
  members.push('99999');
  const media = delivery({ ...input, deliveryId: 'file-1', text: '', media: { data: pdf, filename: 'a.pdf' } });
  assert.equal((await pool.sendInternalWork(account.id, media)).status, 'binding_mismatch');
  members.splice(1);
  assert.equal((await pool.sendInternalWork(account.id, { ...media, deliveryId: 'file-2' })).status, 'binding_mismatch');
  assert.equal(send.mock.callCount(), 1);
});

test('staff notices and PNGs check the complete live roster before sending', async (t) => {
  const send = t.mock.fn(async () => ({}));
  const members = ['10001', '20002', '99999'];
  const { pool, account } = await connected(t, send, members);
  const input = {
    ...binding, groupId: '30003', deliveryId: 'c'.repeat(64), digest: 'b'.repeat(64),
    caption: 'Confidential notice', staffMemberIds: ['20002', '40004'],
  };
  const image = { ...input, deliveryId: 'd'.repeat(64), image: png, filename: 'report.png', width: 1, height: 1 };
  const unverified = { outcome: 'group_unverified', members: [{ id: '99999', name: 'Zalo 99999' }] };
  assert.deepEqual(await pool.sendInternbotOrderDraft(account.id, input), unverified);
  assert.deepEqual(await pool.sendInternbotOrderDraft(account.id, image), unverified);
  members[2] = 'incomplete';
  assert.deepEqual(await pool.sendInternbotOrderDraft(account.id, image), { outcome: 'roster_blocked', reason: 'incomplete' });
  assert.equal(send.mock.callCount(), 0);
  members.pop();
  assert.equal(await pool.sendInternbotOrderDraft(account.id, input), 'sent');
  assert.equal(await pool.sendInternbotOrderDraft(account.id, input), 'sent');
  assert.equal(send.mock.callCount(), 1);
  members.push('99999');
  assert.deepEqual(await pool.sendInternbotOrderDraft(account.id, image), unverified);
  members.splice(0, 1);
  assert.equal(await pool.sendInternbotOrderDraft(account.id, image), 'group_absent');
  assert.equal(send.mock.callCount(), 1);
});

test('a staff notice says why the group members cannot be checked', async (t) => {
  const send = t.mock.fn(async () => ({}));
  const members = ['10001', '20002'];
  const groupInfo: Record<string, unknown> = { setting: { lockViewMember: 1 } };
  const { pool, store, account } = await connected(t, send, members, groupInfo);
  const app = Fastify({ logger: false });
  t.after(() => app.close());
  await registerAccountRoutes(app, { store, syncService: {} as never, pool });
  const post = async (kind: 'notice' | 'receipt') => {
    const response = await app.inject({
      method: 'POST', url: `/api/v1/accounts/${account.id}/staff/${kind}`, headers: { authorization: `Bearer ${secret}` },
      payload: {
        ...binding, groupId: '30003', deliveryId: randomBytes(32).toString('hex'), staffMemberIds: ['20002'], botChannels: {},
        ...(kind === 'notice' ? { text: 'Test' } : { caption: 'Test', filename: 'report.png', imageBase64: png.toString('base64') }),
      },
    });
    return [response.statusCode, response.body ? response.json() : undefined];
  };
  for (const kind of ['notice', 'receipt'] as const) {
    groupInfo.setting = { lockViewMember: 1 };
    assert.deepEqual(await post(kind), [503, { error: 'group_roster_unavailable', reason: 'hidden' }]);
    groupInfo.setting = {};
    groupInfo.hasMoreMember = 1;
    assert.deepEqual(await post(kind), [503, { error: 'group_roster_unavailable', reason: 'incomplete' }]);
    groupInfo.hasMoreMember = 0;
    groupInfo.groupId = 'another';
    assert.deepEqual(await post(kind), [503, { error: 'group_roster_unavailable', reason: 'unreadable' }]);
    groupInfo.groupId = '30003';
  }
  assert.equal(send.mock.callCount(), 0);
  assert.deepEqual(await post('notice'), [204, undefined]);
  assert.equal(send.mock.callCount(), 1);
});

test('staff notices allow only bound sibling bots alongside real staff', async (t) => {
  const send = t.mock.fn(async () => ({}));
  // Zalo shows the other bot, 40004 to itself, under another ID here.
  const members = ['10001', '20002', '70004'];
  const globalIds = { '70004': 'GLOBAL40004', '99999': 'GLOBAL99999' };
  const { pool, store, account, login } = await connected(t, send, members, {}, globalIds);
  const connectBot = async (id: string, uid: string) => {
    login.mock.mockImplementation(async () => ({
      listener: new TestListener(), getOwnId: () => uid,
      getUserInfo: async () => ({ changed_profiles: { [`${uid}_0`]: { globalId: `GLOBAL${uid}` } } }),
    }));
    await pool.reconnect(id, { cookie: [], imei: 'test-bot', userAgent: 'test-agent' });
    assert.equal((await store.getAccount(id))?.status, 'connected');
  };
  const bot = await store.saveAccount({
    tenantId: binding.tenantId, channelId: 'internbot', accountExternalId: '40004',
    importEndpoint: account.importEndpoint, importSecret: 'fixture', displayName: 'Paused Internbot',
  });
  const app = Fastify({ logger: false });
  t.after(() => app.close());
  await registerAccountRoutes(app, { store, syncService: {} as never, pool });
  let answer: unknown;
  const post = async (
    kind: 'notice' | 'receipt',
    botChannels: Record<string, string> = { internbot: '40004' },
    staffMemberIds = ['20002'],
  ) => {
    const payload = {
      ...binding, groupId: '30003', deliveryId: randomBytes(32).toString('hex'),
      staffMemberIds, botChannels,
      ...(kind === 'notice' ? { text: 'Test' } : { caption: 'Test', filename: 'report.png', imageBase64: png.toString('base64') }),
    };
    const response = await app.inject({
      method: 'POST', url: `/api/v1/accounts/${account.id}/staff/${kind}`,
      headers: { authorization: `Bearer ${secret}` }, payload,
    });
    answer = response.body ? response.json() : undefined;
    return response.statusCode;
  };
  assert.equal(await post('notice'), 409);
  await store.setAccountRuntime(bot.id, { status: 'connected', zaloUid: '40004' });
  // A persisted status can predate the gateway restart.
  assert.equal(await post('notice'), 409);
  await connectBot(bot.id, '40004');
  assert.equal(await post('notice', { internbot: '50005' }), 409);
  assert.equal(await post('notice'), 204);
  assert.equal(await post('receipt'), 204);
  await store.setAccountRuntime(bot.id, { syncBlockedReason: 'channel_inactive' });
  assert.equal(await post('notice'), 409);
  await store.setAccountRuntime(bot.id, { syncBlockedReason: undefined });
  members.push('99999');
  for (const kind of ['notice', 'receipt'] as const) {
    assert.equal(await post(kind), 409);
    assert.deepEqual(answer, { error: 'group_members_unverified', total: 1, members: [{ id: '99999', name: 'Zalo 99999' }] });
  }
  const foreign = await store.saveAccount({
    tenantId: 'other', channelId: 'foreign', accountExternalId: '99999',
    importEndpoint: account.importEndpoint, importSecret: 'fixture', displayName: 'Other tenant',
  });
  await connectBot(foreign.id, '99999');
  assert.equal(await post('notice', { internbot: '40004', foreign: '99999' }), 409);
  members.splice(1, 3, '70004');
  assert.equal(await post('receipt'), 409);
  assert.equal(await post('receipt', { internbot: '40004' }, ['70004']), 204, 'someone linked the bot account as staff');
  members.push('20002');
  assert.equal(await post('notice', { internbot: '40004' }, ['20002', '70004']), 204);
  pool.disconnect(bot.id);
  assert.equal(await post('notice'), 409);
  assert.equal(await post('notice', { internbot: '40004' }, ['20002', '70004']), 204, 'staff do not have to be connected');
  assert.equal(send.mock.callCount(), 5);

  // Our bot is there under 70004. Someone else has the number that it has for itself.
  await connectBot(bot.id, '40004');
  members.splice(0, members.length, '10001', '20002', '70004', '40004');
  assert.equal(await post('notice'), 409, 'one bot does not vouch for two members');
  assert.equal(send.mock.callCount(), 5);
});

test('a work post reaches a staff group that also holds our other bot, never one with a stranger', async (t) => {
  const send = t.mock.fn(async (..._args: unknown[]) => ({ message: { msgId: '90001' }, attachment: [] }));
  // Zalo shows the other bot, 40004 to itself, under another ID here.
  const members = ['10001', '20002', '70004'];
  const globalIds: Record<string, string> = { '70004': 'GLOBAL40004', '99999': 'GLOBAL99999' };
  const { pool, store, account, login } = await connected(t, send, members, {}, globalIds);
  const bot = await store.saveAccount({
    tenantId: binding.tenantId, channelId: 'bot-b', accountExternalId: '40004',
    importEndpoint: account.importEndpoint, importSecret: 'fixture', displayName: 'Bot B',
  });
  const app = Fastify({ logger: false });
  t.after(() => app.close());
  await registerAccountRoutes(app, { store, syncService: {} as never, pool });
  let id = 0;
  const post = async (botChannels: Record<string, string> | undefined, deliveryId = `work-${id++}`) => {
    const payload = {
      ...binding, recipientId: '30003', deliveryId, sentAt: new Date().toISOString(), text,
      mentionId: '20002', memberIds: ['20002'], ...(botChannels ? { botChannels } : {}),
    };
    // The same bytes an older CQA signs: bot bindings are not part of the signature.
    const signature = createHmac('sha256', secret).update([
      'cqa-internal-work-v1', payload.tenantId, payload.channelId, payload.accountExternalId, payload.recipientId, payload.deliveryId,
      'group', '20002', '20002', payload.sentAt, text, '', '', createHash('sha256').update('').digest('hex'),
    ].join('\0')).digest('hex');
    const response = await app.inject({
      method: 'POST', url, headers: { authorization: `Bearer ${secret}`, 'x-cqa-internal-work-signature': signature }, payload,
    });
    return response.json().status;
  };
  const bots = { 'bot-b': '40004' };

  assert.equal(await post(bots, 'retried'), 'binding_mismatch', 'the other bot is not connected');
  login.mock.mockImplementation(async () => ({
    listener: new TestListener(), getOwnId: () => '40004',
    getUserInfo: async () => ({ changed_profiles: { '40004_0': { globalId: 'GLOBAL40004' } } }),
  }));
  await pool.reconnect(bot.id, { cookie: [], imei: 'test-bot', userAgent: 'test-agent' });
  assert.equal(await post(undefined), 'binding_mismatch', 'CQA did not name the bot');
  assert.equal(await post({ 'bot-b': '50005' }), 'binding_mismatch');
  assert.equal(await post({ [binding.channelId]: '40004' }), 'binding_mismatch');
  assert.equal(await post(bots, 'retried'), 'sent', 'the same delivery goes out once the bot is back');
  assert.equal(await post(bots), 'sent');

  // The channel was connected twice: one record of the account is stale.
  const stale = await store.saveAccount({
    tenantId: binding.tenantId, channelId: 'bot-0', accountExternalId: '40004',
    importEndpoint: account.importEndpoint, importSecret: 'fixture', displayName: 'Bot B before',
  });
  await store.setAccountRuntime(stale.id, { zaloGlobalId: 'GLOBAL40004' });
  assert.equal(await post({ 'bot-0': '40004', ...bots }), 'sent', 'one live record of the bot is enough');
  send.mock.resetCalls();

  members.push('99999');
  assert.equal(await post(bots), 'binding_mismatch', 'a stranger still blocks the post');
  members[3] = '40004';
  globalIds['40004'] = 'GLOBALOTHER';
  assert.equal(await post(bots), 'binding_mismatch', 'a stranger with the number that our bot has for itself');
  globalIds['40004'] = '';
  members[3] = '40004';
  assert.equal(await post(bots), 'binding_mismatch', 'the number alone does not prove that it is our bot');
  members.splice(0, members.length, '10001', '70004');
  assert.equal(await post(bots), 'binding_mismatch', 'the assignee left the group');
  assert.equal(send.mock.callCount(), 0);
});

test('someone who joins while Zalo tells who the members are does not read the message', async (t) => {
  const send = t.mock.fn(async () => ({}));
  const members = ['10001', '20002', '70004'];
  const globalIds: Record<string, string> = { '70004': 'GLOBAL40004' };
  let joins = ['70004', '99999'];
  const { pool, store, account, login } = await connected(t, send, members, {}, globalIds, (ids) => {
    if (ids.includes(joins[0]!) && !members.includes(joins[1]!)) members.push(joins[1]!);
  });
  const bot = await store.saveAccount({
    tenantId: binding.tenantId, channelId: 'bot-b', accountExternalId: '40004',
    importEndpoint: account.importEndpoint, importSecret: 'fixture', displayName: 'Bot B',
  });
  login.mock.mockImplementation(async () => ({
    listener: new TestListener(), getOwnId: () => '40004',
    getUserInfo: async () => ({ changed_profiles: { '40004_0': { globalId: 'GLOBAL40004' } } }),
  }));
  await pool.reconnect(bot.id, { cookie: [], imei: 'test-bot', userAgent: 'test-agent' });
  const deliver = (deliveryId: string) => pool.sendInternbotOrderDraft(account.id, {
    ...binding, groupId: '30003', deliveryId, caption: 'Test', digest: 'd'.repeat(64),
    staffMemberIds: ['20002'], botChannels: new Map([['bot-b', '40004']]),
  });
  assert.deepEqual(await deliver('a'.repeat(64)), { outcome: 'group_unverified', members: [{ id: '99999', name: 'Zalo 99999' }] });
  members.pop();
  assert.equal(await deliver('b'.repeat(64)), 'sent', 'what Zalo told is remembered, so nothing is asked again');
  assert.equal(send.mock.callCount(), 1);

  // The one who joins has the number that our bot has for itself.
  members.push('70005');
  globalIds['70005'] = 'GLOBAL40004';
  joins = ['70005', '40004'];
  assert.deepEqual(await deliver('c'.repeat(64)), { outcome: 'group_unverified', members: [{ id: '40004', name: 'Zalo 40004' }] });
  assert.equal(send.mock.callCount(), 1);
});

test('a staff notice goes out as before when only bots by their own number are left to check', async (t) => {
  const send = t.mock.fn(async () => ({}));
  const members = ['10001', '20002', '40004'];
  const asked: string[] = [];
  // Zalo tells that 40004 is somebody else here. Nobody has to ask for a notice that always went out.
  const { pool, store, account, login } = await connected(t, send, members, {}, { '40004': 'GLOBALOTHER' }, (ids) => asked.push(...ids));
  const bot = await store.saveAccount({
    tenantId: binding.tenantId, channelId: 'bot-b', accountExternalId: '40004',
    importEndpoint: account.importEndpoint, importSecret: 'fixture', displayName: 'Bot B',
  });
  login.mock.mockImplementation(async () => ({
    listener: new TestListener(), getOwnId: () => '40004',
    getUserInfo: async () => ({ changed_profiles: { '40004_0': { globalId: 'GLOBAL40004' } } }),
  }));
  await pool.reconnect(bot.id, { cookie: [], imei: 'test-bot', userAgent: 'test-agent' });
  assert.equal(await pool.sendInternbotOrderDraft(account.id, {
    ...binding, groupId: '30003', deliveryId: 'a'.repeat(64), caption: 'Test', digest: 'd'.repeat(64),
    staffMemberIds: ['20002', '40004'], botChannels: new Map([['bot-b', '40004']]),
  }), 'sent');
  assert.deepEqual(asked, []);
});

test('checking who the members are takes no longer than reading the group once', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 1_800_000_000_000 });
  const send = t.mock.fn(async () => ({}));
  const members = ['10001', '20002', '70004'];
  // The time is up once Zalo has told who 70004 is.
  const { pool, store, account, login } = await connected(t, send, members, {}, { '70004': 'GLOBAL40004' },
    () => queueMicrotask(() => t.mock.timers.tick(10_000)));
  const bot = await store.saveAccount({
    tenantId: binding.tenantId, channelId: 'bot-b', accountExternalId: '40004',
    importEndpoint: account.importEndpoint, importSecret: 'fixture', displayName: 'Bot B',
  });
  login.mock.mockImplementation(async () => ({
    listener: new TestListener(), getOwnId: () => '40004',
    getUserInfo: async () => ({ changed_profiles: { '40004_0': { globalId: 'GLOBAL40004' } } }),
  }));
  await pool.reconnect(bot.id, { cookie: [], imei: 'test-bot', userAgent: 'test-agent' });
  const deliver = (deliveryId: string) => pool.sendInternbotOrderDraft(account.id, {
    ...binding, groupId: '30003', deliveryId, caption: 'Test', digest: 'd'.repeat(64),
    staffMemberIds: ['20002'], botChannels: new Map([['bot-b', '40004']]),
  });
  assert.deepEqual(await deliver('a'.repeat(64)), { outcome: 'roster_blocked', reason: 'unreadable' });
  assert.equal(await deliver('b'.repeat(64)), 'sent', 'the answer is remembered for the next try');
});
