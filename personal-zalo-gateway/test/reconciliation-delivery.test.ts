import assert from 'node:assert/strict';
import { createHmac } from 'node:crypto';
import { EventEmitter } from 'node:events';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test, { type TestContext } from 'node:test';
import Fastify from 'fastify';
import { GatewayStore } from '../src/store/file-store.js';
import type { IncomingGatewayMessage } from '../src/types.js';

const fixtureSigningKey = 'fixture-'.repeat(5);
process.env.PERSONAL_ZALO_GATEWAY_ADMIN_SECRET = fixtureSigningKey;
const { registerAccountRoutes } = await import('../src/routes/accounts.js');
const { ZaloAccountPool } = await import('../src/zalo/account-pool.js');
const { attachZaloListener } = await import('../src/zalo/listener.js');
const route = '/api/v1/reconciliation/delivery';
const pdf = Buffer.from('%PDF-1.7\nsynthetic reconciliation file');
const filename = 'DoiSoat_Thang7_QA72_XuatNgay_20260914_1519.pdf';
const uploadedFilename = 'DoiSoat_Thang7_QA72_XuatNgay_20260914_1519_CQA.pdf';
const grantId = 'c669b493-b56e-4187-9b1b-44bd98dbdb76';
const reconciliationReply = 'Đối soát tháng 8 có tổng giá trị 12.345.000đ.';

function signedHeaders(fields: string[], body = pdf) {
  const signature = createHmac('sha256', fixtureSigningKey).update(`zalo-reconciliation-v1\0${fields.join('\0')}\0`).update(body).digest('hex');
  return {
    authorization: `Bearer ${fixtureSigningKey}`,
    'content-type': 'application/pdf',
    'x-reconciliation-metadata': fields.join(' '),
    'x-reconciliation-signature': signature,
  };
}

function signedReplyHeaders(fields: string[], body = Buffer.from(reconciliationReply)) {
  const signature = createHmac('sha256', fixtureSigningKey).update(`zalo-reconciliation-v2\0${fields.join('\0')}\0`).update(body).digest('hex');
  return {
    authorization: `Bearer ${fixtureSigningKey}`,
    'content-type': 'application/vnd.cqa.reconciliation-reply+text',
    'x-reconciliation-metadata': fields.join(' '),
    'x-reconciliation-signature': signature,
  };
}

async function fixture(t: TestContext) {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-reconciliation-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant', channelId: 'channel', accountExternalId: '10001',
    displayName: 'Test gateway', importEndpoint: 'http://unused.invalid/', importSecret: 'test-import-secret',
  });
  await store.setAccountRuntime(account.id, { status: 'connected', zaloUid: '10001' });
  const app = Fastify({ logger: false });
  const pool = new ZaloAccountPool(store);
  await registerAccountRoutes(app, { store, syncService: {} as never, pool });
  t.after(async () => {
    await app.close();
    await fs.rm(dir, { recursive: true, force: true });
  });
  return { app, pool, store, account };
}

test('reconciliation requires admin authentication and signs the complete scoped request', async (t) => {
  const { app, pool } = await fixture(t);
  const send = t.mock.method(pool, 'sendReconciliationPDF', async () => ({ status: 'sent', messageId: '70007' } as const));
  const fields = [String(Math.floor(Date.now() / 1_000)), 'tenant', 'channel', '10001', 'user', '20002', '20002', '30003', grantId, filename];
  const headers = signedHeaders(fields);
  const request = { method: 'POST' as const, url: route, payload: pdf };
  assert.equal((await app.inject({ ...request, headers: { ...headers, authorization: '' } })).statusCode, 401);
  assert.equal((await app.inject({ ...request, headers, payload: Buffer.from('%PDF-change') })).statusCode, 403);
  assert.equal((await app.inject({ ...request, headers: {
    ...headers, 'x-reconciliation-metadata': fields.join(' ').replace('channel', 'other-channel'),
  } })).statusCode, 403);
  const [stamp, tenant, channel, own, type, thread, sender, message] = fields;
  assert.equal((await app.inject({ ...request, headers: signedHeaders([stamp, tenant, channel, own, type, thread, '90009', message, grantId, filename]) })).statusCode, 403);
  assert.equal((await app.inject({ ...request, headers: signedHeaders([stamp, tenant, channel, own, type, thread, sender, message, grantId, '../wrong.pdf']) })).statusCode, 403);
  assert.equal((await app.inject({ ...request, headers: signedHeaders(['1700000000', ...fields.slice(1)]) })).statusCode, 403);
  assert.equal(send.mock.callCount(), 0);

  const approved = await app.inject({ ...request, headers });
  assert.equal(approved.statusCode, 200);
  assert.deepEqual(approved.json(), { message_id: '70007' });
  assert.equal(send.mock.callCount(), 1);
});

test('reconciliation reply uses a distinct signed payload kind and bounded plain text', async (t) => {
  const { app, pool } = await fixture(t);
  const send = t.mock.method(pool, 'sendReconciliationReply', async () => ({ status: 'sent', messageId: '70007' } as const));
  const fields = [String(Math.floor(Date.now() / 1_000)), 'tenant', 'channel', '10001', 'user', '20002', '20002', '30003', grantId, 'reply'];
  const body = Buffer.from(reconciliationReply);
  const headers = signedReplyHeaders(fields, body);
  const request = { method: 'POST' as const, url: route, payload: body };

  assert.equal((await app.inject({ ...request, headers: { ...headers, authorization: '' } })).statusCode, 401);
  assert.equal((await app.inject({ ...request, headers, payload: Buffer.from(`${reconciliationReply}!`) })).statusCode, 403);
  assert.equal((await app.inject({ ...request, headers: signedReplyHeaders([...fields.slice(0, -1), filename], body) })).statusCode, 403);
  assert.equal((await app.inject({ ...request, headers: { ...headers, 'content-type': 'application/pdf' } })).statusCode, 403);
  const oversized = Buffer.from('a'.repeat(2_001));
  assert.equal((await app.inject({ ...request, payload: oversized, headers: signedReplyHeaders(fields, oversized) })).statusCode, 403);
  assert.equal(send.mock.callCount(), 0);

  const approved = await app.inject({ ...request, headers });
  assert.equal(approved.statusCode, 200);
  assert.deepEqual(approved.json(), { message_id: '70007' });
  assert.equal(send.mock.callCount(), 1);
  const delivered = send.mock.calls.at(0)?.arguments[0];
  assert.ok(delivered);
  assert.equal(delivered.reply, reconciliationReply);
});

test('reconciliation gateway delivers only once to the live inbound thread and rejects a different account', async (t) => {
  const oldBaseURL = process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
  const oldSecret = process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = 'http://app.invalid';
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = 'test-only-chatbot-key-at-least-thirty-two';
  t.after(() => {
    if (oldBaseURL === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    else process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = oldBaseURL;
    if (oldSecret === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
    else process.env.PERSONAL_ZALO_CHATBOT_SECRET = oldSecret;
  });
  const { app, pool, store, account } = await fixture(t);
  const source: IncomingGatewayMessage = {
    senderUid: '20002', senderName: 'Test customer', threadType: 'user', threadId: '20002', msgId: '30003',
    content: 'xin đối soát tháng 7', contentType: 'text', isSelf: false, timestamp: Date.now(),
    sourceContentIsString: true, sourceTimestampIsValid: true,
  };
  await store.recordIncomingMessage(account.id, source, true);
  const turnKey = await store.activateChatbotTurn(account.id, source);
  assert.ok(turnKey);
  assert.ok(await store.transitionChatbotTurn(account.id, turnKey, 'pending', 'processing'));
  const state = pool as unknown as {
    instances: Map<string, unknown>;
    handleSelfMessage: (id: string, chatbot: unknown, threadId: string, threadType: string, message: unknown) => Promise<void>;
  };
  const active = { cancelled: false, threadId: '20002', threadType: 'user', mode: 'chatbot' };
  const chatbot = {
    threads: new Map([['user:20002', active]]),
    guards: { ownId: '10001', rateLimiter: { schedule: (callback: (record: () => void) => Promise<void>) => callback(() => undefined) },
      directEchoIds: { recordSent: () => undefined, isEcho: () => false } },
  };
  const sendMessage = t.mock.fn(async (..._args: unknown[]) => {
    await state.handleSelfMessage(account.id, chatbot, '20002', 'user', {
      id: '70007', contentType: 'file', text: JSON.stringify({ title: uploadedFilename }),
    });
    return { attachment: [{ msgId: '70007' }] };
  });
  const preflight = t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    assert.equal(url, 'http://app.invalid/api/internal/chatbot/personal-zalo');
    assert.equal(request.redirect, 'error');
    const headers = new Headers(request.headers);
    assert.match(headers.get('X-CQA-Signature') ?? '', /^[0-9a-f]{64}$/);
    assert.match(headers.get('X-CQA-Chatbot-Signature') ?? '', /^[0-9a-f]{64}$/);
    const body = JSON.parse(String(request.body));
    assert.equal(body.reconciliation_proof, grantId);
    assert.equal(body.thread_id, '20002');
    assert.equal(body.account_external_id, '10001');
    assert.equal(body.sender_id, '20002');
    assert.equal(sendMessage.mock.callCount(), body.message_id === '30003' ? 0 : 1);
    return new Response(null, { status: body.message_id === '30003' ? 204 : 403 });
  });
  state.instances.set(account.id, {
    status: 'connected', api: { sendMessage }, chatbot,
  });

  const fields = [String(Math.floor(Date.now() / 1_000)), 'tenant', 'channel', '10001', 'user', '20002', '20002', '30003', grantId, filename];
  const request = { method: 'POST' as const, url: route, payload: pdf };
  for (const replacements of [{ 1: 'other-tenant' }, { 2: 'other-channel' }, { 3: '70007' }, { 5: '20004', 6: '20004' }, { 7: '60006' }]) {
    const wrong = fields.map((field, index) => replacements[index as keyof typeof replacements] || field);
    assert.equal((await app.inject({ ...request, headers: signedHeaders(wrong) })).statusCode, 409);
  }
  assert.equal(sendMessage.mock.callCount(), 0);
  assert.equal(preflight.mock.callCount(), 0);

  const sends = await Promise.all([
    app.inject({ ...request, headers: signedHeaders(fields) }),
    app.inject({ ...request, headers: signedHeaders(fields) }),
  ]);
  assert.deepEqual(sends.map(({ statusCode }) => statusCode).sort(), [200, 409]);
  assert.equal(active.cancelled, false);
  assert.equal(sendMessage.mock.callCount(), 1);
  assert.equal(preflight.mock.callCount(), 1);
  assert.deepEqual(sendMessage.mock.calls[0].arguments, [{
    msg: '', attachments: [{ data: pdf, filename: uploadedFilename, metadata: { totalSize: pdf.length } }],
  }, '20002', 0]);

  const revoked = { ...source, msgId: '40004' };
  await store.recordIncomingMessage(account.id, revoked, true);
  const revokedTurn = await store.activateChatbotTurn(account.id, revoked);
  assert.ok(revokedTurn);
  assert.ok(await store.transitionChatbotTurn(account.id, revokedTurn, 'pending', 'processing'));
  const revokedFields = [...fields];
  revokedFields[7] = revoked.msgId;
  const denied = await app.inject({ ...request, headers: signedHeaders(revokedFields) });
  assert.equal(denied.statusCode, 409);
  assert.equal(preflight.mock.callCount(), 2);
  assert.equal(sendMessage.mock.callCount(), 1);
});

test('reconciliation reply is one-shot, exact-thread, and fails closed on final revocation', async (t) => {
  const oldBaseURL = process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
  const oldSecret = process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = 'http://app.invalid';
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = 'test-only-chatbot-key-at-least-thirty-two';
  t.after(() => {
    if (oldBaseURL === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    else process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = oldBaseURL;
    if (oldSecret === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
    else process.env.PERSONAL_ZALO_CHATBOT_SECRET = oldSecret;
  });
  const { app, pool, store, account } = await fixture(t);
  const source: IncomingGatewayMessage = {
    senderUid: '20002', senderName: 'Test customer', threadType: 'user', threadId: '20002', msgId: '30003',
    content: 'tháng 8 tổng bao nhiêu', contentType: 'text', isSelf: false, timestamp: Date.now(),
    sourceContentIsString: true, sourceTimestampIsValid: true,
  };
  await store.recordIncomingMessage(account.id, source, true);
  const turnKey = await store.activateChatbotTurn(account.id, source);
  assert.ok(turnKey);
  assert.ok(await store.transitionChatbotTurn(account.id, turnKey, 'pending', 'processing'));
  const state = pool as unknown as {
    instances: Map<string, unknown>;
    handleSelfMessage: (id: string, chatbot: unknown, threadId: string, threadType: string, message: unknown) => Promise<void>;
  };
  const active = { cancelled: false, threadId: '20002', threadType: 'user', mode: 'internbot' };
  const chatbot = {
    threads: new Map([['user:20002', active]]),
    guards: {
      ownId: '10001',
      rateLimiter: { schedule: (callback: (record: () => void) => Promise<void>) => callback(() => undefined) },
      echoShield: { recordSent: () => undefined, isEcho: () => false },
      directEchoIds: { recordSent: () => undefined, isEcho: () => false },
    },
  };
  const sendMessage = t.mock.fn(async (...args: unknown[]) => {
    await state.handleSelfMessage(account.id, chatbot, '20002', 'user', {
      id: '70007', contentType: 'text', text: args[0],
    });
    return { message: { msgId: '70007' } };
  });
  const preflight = t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const body = JSON.parse(String(request.body));
    return new Response(null, { status: body.message_id === '30003' ? 204 : 403 });
  });
  state.instances.set(account.id, { status: 'connected', api: { sendMessage }, chatbot });

  const fields = [String(Math.floor(Date.now() / 1_000)), 'tenant', 'channel', '10001', 'user', '20002', '20002', '30003', grantId, 'reply'];
  const request = { method: 'POST' as const, url: route, payload: Buffer.from(reconciliationReply) };
  const wrongTarget = [...fields];
  wrongTarget[5] = '20004';
  wrongTarget[6] = '20004';
  assert.equal((await app.inject({ ...request, headers: signedReplyHeaders(wrongTarget) })).statusCode, 409);
  assert.equal(sendMessage.mock.callCount(), 0);
  assert.equal(preflight.mock.callCount(), 0);

  const sends = await Promise.all([
    app.inject({ ...request, headers: signedReplyHeaders(fields) }),
    app.inject({ ...request, headers: signedReplyHeaders(fields) }),
  ]);
  assert.deepEqual(sends.map(({ statusCode }) => statusCode).sort(), [200, 409]);
  assert.equal(sendMessage.mock.callCount(), 1);
  assert.deepEqual(sendMessage.mock.calls[0].arguments, [reconciliationReply, '20002', 0]);
  assert.equal(preflight.mock.callCount(), 1);

  const revoked = { ...source, msgId: '40004' };
  await store.recordIncomingMessage(account.id, revoked, true);
  const revokedTurn = await store.activateChatbotTurn(account.id, revoked);
  assert.ok(revokedTurn);
  assert.ok(await store.transitionChatbotTurn(account.id, revokedTurn, 'pending', 'processing'));
  const revokedFields = [...fields];
  revokedFields[7] = revoked.msgId;
  assert.equal((await app.inject({ ...request, headers: signedReplyHeaders(revokedFields) })).statusCode, 409);
  assert.equal(preflight.mock.callCount(), 2);
  assert.equal(sendMessage.mock.callCount(), 1);
});

test('skill PDF links are redacted on live and replay while manually sent PDFs remain available', async (t) => {
  const { store, account } = await fixture(t);
  const socket = Object.assign(new EventEmitter(), { start: () => undefined });
  attachZaloListener({ accountId: account.id, ownId: '10001', api: { listener: socket }, store,
    onDisconnected: async () => undefined });
  const content = { title: uploadedFilename, href: 'https://files.example.invalid/private-pdf' };
  const manualContent = { title: filename, href: 'https://files.example.invalid/manual-pdf' };
  const message = { isSelf: true, type: 0, threadId: '20002', data: {
    msgId: '70007', uidFrom: '10001', msgType: 'share.file', ts: String(Date.now()), content,
  } };
  for (const onMessage of socket.listeners('message')) {
    await onMessage(message);
    await onMessage({ ...message, data: { ...message.data, msgId: '70009', content: manualContent } });
  }
  for (const onHistory of socket.listeners('old_messages')) {
    await onHistory([
      { ...message, data: { ...message.data, msgId: '70008' } },
      { ...message, data: { ...message.data, msgId: '70010', content: manualContent } },
    ]);
  }
  const thread = (await store.getAccount(account.id))?.threads['user:20002'];
  assert.equal(thread?.messages['70007'].content, '[Tệp đối soát]');
  assert.deepEqual(thread?.messages['70007'].attachments, []);
  assert.equal(thread?.messages['70008'].content, '[Tệp đối soát]');
  assert.ok(!JSON.stringify(thread).includes('private-pdf'));
  for (const id of ['70009', '70010']) {
    assert.deepEqual(thread?.messages[id].attachments, [{ type: 'file', url: manualContent.href, name: filename }]);
  }
});
