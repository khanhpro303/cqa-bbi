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
import type { StaffReplyDelivery } from '../src/zalo/account-pool.js';

const secret = randomBytes(32).toString('hex');
process.env.PERSONAL_ZALO_GATEWAY_ADMIN_SECRET = secret;
process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = 'http://cqa.test';
process.env.PERSONAL_ZALO_CHATBOT_SECRET = randomBytes(32).toString('hex');
const { registerAccountRoutes } = await import('../src/routes/accounts.js');
const { ZaloAccountPool } = await import('../src/zalo/account-pool.js');
const { Zalo, ZaloApiError } = createRequire(import.meta.url)('zca-js');
const binding = { tenantId: 'tenant-1', channelId: 'channel-1', accountExternalId: '10001' };
const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jStUAAAAASUVORK5CYII=', 'base64');

class TestListener extends EventEmitter {
  start(): void {}
  stop(): void {}
  requestOldMessages(): void {}
  async close(): Promise<void> {}
}

async function connected(t: TestContext, sendMessage: (...args: any[]) => Promise<unknown>) {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-staff-reply-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    ...binding, importEndpoint: 'http://cqa.test/import', importSecret: 'fake', displayName: 'Shop',
  });
  await store.setAccountRuntime(account.id, { sessionData: { cookie: [], imei: 'test', userAgent: 'agent' } });
  const listener = new TestListener();
  t.mock.method(Zalo.prototype, 'login', async () => ({
    listener, getOwnId: () => '10001', getUserInfo: async () => ({}), getAllFriends: async () => [],
    getAllGroups: async () => ({ gridVerMap: {} }), getGroupInfo: async () => ({ gridInfoMap: {} }), sendMessage,
  }));
  const pool = new ZaloAccountPool(store);
  t.after(() => pool.shutdown(1_000));
  await pool.bootstrapReconnects();
  assert.equal((await store.getAccount(account.id))?.status, 'connected');
  return { pool, store, account, listener };
}

function reply(overrides: Partial<StaffReplyDelivery> = {}): StaffReplyDelivery {
  return { ...binding, threadType: 'group', threadId: '30003', deliveryId: 'd-1', digest: 'f'.repeat(64),
    expiresAt: Date.now() + 60_000, text: 'Dạ em gửi báo giá ạ', ...overrides };
}

test('a staff reply goes out once and counts as a reply typed by hand', async (t) => {
  const send = t.mock.fn(async () => ({ message: { msgId: '90001' }, attachment: [] }));
  const { pool, store, account } = await connected(t, send);
  const manual = t.mock.method(store, 'noteManualChatbotReply');
  assert.deepEqual(await pool.sendStaffReply(account.id, reply({ channelId: 'other' })), { status: 'binding_mismatch' });
  assert.deepEqual(await pool.sendStaffReply(account.id, reply(), () => true), { status: 'unavailable' });
  assert.deepEqual(await pool.sendStaffReply(account.id, reply()), { status: 'sent', messageId: '90001' });
  assert.deepEqual(await pool.sendStaffReply(account.id, reply()), { status: 'sent', messageId: '90001' });
  assert.deepEqual(send.mock.calls.map((call) => call.arguments), [['Dạ em gửi báo giá ạ', '30003', 1]] as never);
  assert.deepEqual(manual.mock.calls.map((call) => call.arguments.slice(0, 3)), [[account.id, 'group', '30003']]);

  // Zalo went away after the message arrived: the answer is still that it was sent.
  pool.disconnect(account.id);
  assert.deepEqual(await pool.sendStaffReply(account.id, reply()), { status: 'sent', messageId: '90001' });
  assert.deepEqual(await pool.sendStaffReply(account.id, reply({ deliveryId: 'd-2' })), { status: 'unavailable' });
});

test('a refusal by Zalo is final and a lost receipt is never sent again', async (t) => {
  const refused = t.mock.fn(async () => { throw new ZaloApiError('blocked', 201); });
  const first = await connected(t, refused);
  assert.deepEqual(await first.pool.sendStaffReply(first.account.id, reply()), { status: 'rejected' });
  t.mock.restoreAll();
  const lost = t.mock.fn(async () => { throw new Error('socket closed'); });
  const second = await connected(t, lost);
  const manual = t.mock.method(second.store, 'noteManualChatbotReply');
  assert.deepEqual(await second.pool.sendStaffReply(second.account.id, reply()), { status: 'unknown' });
  assert.deepEqual(await second.pool.sendStaffReply(second.account.id, reply()), { status: 'unknown' });
  assert.equal(lost.mock.callCount(), 1);
  assert.equal(manual.mock.callCount(), 0);
});

test('the route takes only what CQA signed for that chat', async (t) => {
  const { store } = await connected(t, async () => ({}));
  const sent = t.mock.fn(async (_id: string, _input: StaffReplyDelivery) => ({ status: 'sent', messageId: '1' }));
  const app = Fastify({ logger: false });
  t.after(() => app.close());
  await registerAccountRoutes(app, { store, syncService: {} as never, pool: { sendStaffReply: sent } as never });
  const post = async (payload: Record<string, string>, tampered: Record<string, string> = {}) => {
    const digest = createHash('sha256').update(Buffer.from(payload.data ?? '', 'base64')).digest('hex');
    const signature = createHmac('sha256', secret).update(['cqa-staff-reply-v1', payload.tenantId, payload.channelId, payload.accountExternalId,
      payload.threadType, payload.threadId, payload.deliveryId, payload.sentAt, payload.text ?? '', payload.filename ?? '', digest].join('\0')).digest('hex');
    return (await app.inject({ method: 'POST', url: '/api/v1/staff-reply/delivery', payload: { ...payload, ...tampered },
      headers: { authorization: `Bearer ${secret}`, 'x-cqa-staff-reply-signature': signature } })).statusCode;
  };
  const text = { ...binding, threadType: 'user', threadId: '20002', deliveryId: 'a-1', sentAt: new Date().toISOString(), text: 'Chào anh' };
  assert.equal(await post(text), 200);
  assert.equal(await post(text, { threadId: '20003' }), 403);
  assert.equal(await post(text, { threadType: 'group' }), 403);
  assert.equal(await post({ ...text, channelId: 'other' }), 409);
  assert.equal(await post({ ...text, sentAt: new Date(Date.now() - 300_000).toISOString() }), 400);
  const { text: _, ...bare } = text;
  assert.equal(await post({ ...bare, filename: 'a.png', data: png.toString('base64') }), 200);
  assert.equal(await post({ ...bare, filename: 'a.png', data: Buffer.from('not a picture').toString('base64') }), 415);
  assert.equal(await post({ ...bare, filename: 'báo giá.xlsx', data: Buffer.from('PK').toString('base64') }), 200);
  assert.deepEqual(sent.mock.calls.map((call) => [call.arguments[1].media?.filename, call.arguments[1].media?.width]),
    [[undefined, undefined], ['a.png', 1], ['báo giá.xlsx', undefined]]);
});
