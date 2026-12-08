import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import fs from 'node:fs/promises';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import test, { type TestContext } from 'node:test';
import Fastify from 'fastify';
import { GatewayStore } from '../src/store/file-store.js';

const adminSecret = 'gateway-admin-test-secret-at-least-32-bytes';
process.env.PERSONAL_ZALO_GATEWAY_ADMIN_SECRET = adminSecret;
const { registerAccountRoutes } = await import('../src/routes/accounts.js');
const { decodeScheduledBody } = await import('../src/routes/reconciliation-scheduled.js');
const { ZaloAccountPool } = await import('../src/zalo/account-pool.js');

const { Zalo } = createRequire(import.meta.url)('zca-js');
const pdf = Buffer.from('%PDF-1.7\nsynthetic scheduled reconciliation');
const filename = 'DoiSoat_Thang11_QA72_XuatNgay_20261201_0830.pdf';
const workbook = Buffer.from('PK\x03\x04synthetic customer debt workbook');
const workbookFilename = 'cong-no-S001-2026-12-08.xlsx';

function body(overrides: Record<string, unknown> = {}) {
  return {
    tenantId: 'tenant-1', channelId: 'channel-1', accountExternalId: '10001',
    threadType: 'user', threadId: '20002', deliveryId: 'a'.repeat(64), filename,
    pdfBase64: pdf.toString('base64'), message: 'Dạ BBI gửi anh bảng đối soát tháng 11/2026 ạ.',
    issuedAt: Math.floor(Date.now() / 1_000), ...overrides,
  };
}

function workbookBody(overrides: Record<string, unknown> = {}) {
  return body({ threadType: 'group', threadId: '50005', filename: workbookFilename,
    pdfBase64: undefined, xlsxBase64: workbook.toString('base64'), ...overrides });
}

test('scheduled reconciliation input is strict: thread, delivery id, file name, PDF bytes and age', () => {
  assert.ok(decodeScheduledBody(body()));
  assert.ok(decodeScheduledBody(body({ message: '' })));
  assert.equal(decodeScheduledBody(body({ threadType: 'group', threadId: '10001' })), null);
  assert.equal(decodeScheduledBody(body({ deliveryId: 'A'.repeat(64) })), null);
  assert.equal(decodeScheduledBody(body({ filename: 'bao-cao.pdf' })), null);
  assert.equal(decodeScheduledBody(body({ pdfBase64: Buffer.from('not a pdf').toString('base64') })), null);
  assert.equal(decodeScheduledBody(body({ issuedAt: Math.floor(Date.now() / 1_000) - 600 })), null);
  assert.equal(decodeScheduledBody(body({ message: ' leading space' })), null);
  assert.equal(decodeScheduledBody(body({ message: 'a'.repeat(2_001) })), null);
  // The digest ignores the message and the PDF bytes, so a retry with a new
  // message or a newer export is the same delivery.
  const first = decodeScheduledBody(body());
  const retry = decodeScheduledBody(body({ message: 'Tin khác', pdfBase64: Buffer.from('%PDF-2').toString('base64') }));
  assert.equal(first?.digest, retry?.digest);
  assert.notEqual(first?.digest, decodeScheduledBody(body({ threadId: '20003' }))?.digest);
});

test('a scheduled debt workbook requires a group, safe filename and a single XLSX payload', () => {
  const decoded = decodeScheduledBody(workbookBody());
  assert.equal(decoded?.fileType, 'xlsx');
  assert.deepEqual(decoded?.file, workbook);
  for (const overrides of [
    { threadType: 'user' },
    { filename: '../' + workbookFilename },
    { filename: 'cong-no-S001-2026-12-08.csv' },
    { xlsxBase64: pdf.toString('base64') },
    { xlsxBase64: workbook.toString('base64') + '=' },
    { pdfBase64: pdf.toString('base64') },
  ]) assert.equal(decodeScheduledBody(workbookBody(overrides)), null);
  assert.notEqual(decoded?.digest, decodeScheduledBody(body({ threadType: 'group', threadId: '50005' }))?.digest);
});

test('scheduled reconciliation route needs the admin token and the exact account binding', async (t) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-scheduled-routes-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant-1', channelId: 'channel-1', importEndpoint: 'http://app:8080/api/internal/imports/personal-zalo',
    importSecret: 'channel-import-secret', accountExternalId: '10001', displayName: 'Zalo account',
  });
  const calls: unknown[][] = [];
  const app = Fastify({ logger: false });
  await registerAccountRoutes(app, {
    store, syncService: {} as never,
    pool: { sendScheduledFile: async (...args: unknown[]) => { calls.push(args); return 'sent'; } } as never,
  });
  t.after(async () => {
    await app.close();
    await fs.rm(dir, { recursive: true, force: true });
  });
  const url = `/api/v1/accounts/${account.id}/reconciliation/scheduled`;
  const headers = { authorization: `Bearer ${adminSecret}` };
  assert.equal((await app.inject({ method: 'POST', url, payload: body() })).statusCode, 401);
  assert.equal((await app.inject({ method: 'POST', url, payload: workbookBody() })).statusCode, 401);
  assert.equal((await app.inject({ method: 'POST', url, headers, payload: body({ filename: 'x.pdf' }) })).statusCode, 400);
  assert.equal((await app.inject({ method: 'POST', url, headers, payload: body({ channelId: 'other' }) })).statusCode, 409);
  assert.equal(calls.length, 0);
  const sent = await app.inject({ method: 'POST', url, headers, payload: body() });
  assert.equal(sent.statusCode, 200);
  assert.deepEqual(sent.json(), { status: 'sent' });
  assert.equal(calls.length, 1);
  const sentWorkbook = await app.inject({ method: 'POST', url, headers, payload: workbookBody() });
  assert.equal(sentWorkbook.statusCode, 200);
  assert.equal(calls.length, 2);
});

class TestListener extends EventEmitter {
  start() {}
  requestOldMessages() {}
  stop() {}
  async close() {}
}

async function connected(t: TestContext, sendMessage: (...args: unknown[]) => Promise<unknown>, groupIds: string[] = []) {
  const originalURL = process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
  const originalSecret = process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = 'http://app:8080';
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = 'chatbot-deployment-secret-32-bytes!';
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-scheduled-pool-'));
  const stateFile = path.join(dir, 'state.json');
  const store = new GatewayStore(stateFile);
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant-1', channelId: 'channel-1',
    importEndpoint: 'http://localhost/api/internal/imports/personal-zalo', importSecret: 'test-secret',
  });
  await store.setAccountRuntime(account.id, { sessionData: { cookie: [], imei: 'test-device', userAgent: 'test-agent' } });
  const listener = new TestListener();
  t.mock.method(Zalo.prototype, 'login', async () => ({
    listener,
    getOwnId: () => '10001',
    getUserInfo: async () => ({}),
    getAllFriends: async () => [],
    getAllGroups: async () => ({ gridVerMap: Object.fromEntries(groupIds.map((id) => [id, '1'])) }),
    getGroupInfo: async () => ({ gridInfoMap: {} }),
    sendMessage,
  }));
  const pool = new ZaloAccountPool(store);
  t.after(async () => {
    await pool.shutdown(1_000);
    await fs.rm(dir, { recursive: true, force: true });
    if (originalURL === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    else process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = originalURL;
    if (originalSecret === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
    else process.env.PERSONAL_ZALO_CHATBOT_SECRET = originalSecret;
  });
  await pool.bootstrapReconnects();
  assert.equal((await store.getAccount(account.id))?.status, 'connected');
  return { pool, store, account, stateFile, listener };
}

test('a scheduled file goes out once: message first, then the PDF, even after a restart', async (t) => {
  let id = 900;
  const sendMessage = t.mock.fn(async (content: unknown) => {
    id++;
    return typeof content === 'string'
      ? { message: { msgId: String(id) }, attachment: [] }
      : { message: null, attachment: [{ msgId: String(id) }] };
  });
  const { pool, account, stateFile } = await connected(t, sendMessage);
  const input = decodeScheduledBody(body())!;
  assert.equal(await pool.sendScheduledFile(account.id, { ...input, accountExternalId: '10009' }), 'binding_mismatch');
  assert.equal(await pool.sendScheduledFile(account.id, input), 'sent');
  assert.equal(await pool.sendScheduledFile(account.id, input), 'sent');
  assert.equal(sendMessage.mock.callCount(), 2);
  assert.deepEqual(sendMessage.mock.calls[0]?.arguments, [input.message, '20002', 0]);
  assert.deepEqual(sendMessage.mock.calls[1]?.arguments, [{
    msg: '',
    attachments: [{ data: pdf, filename: 'DoiSoat_Thang11_QA72_XuatNgay_20261201_0830_CQA.pdf', metadata: { totalSize: pdf.length } }],
  }, '20002', 0]);
  const restarted = new GatewayStore(stateFile);
  assert.equal(await restarted.reserveScheduledFileDelivery(account.id, input.deliveryId, input.digest, 'new-process'), 'sent');
});

test('a scheduled file is never resent after an uncertain Zalo reply, and needs group membership', async (t) => {
  const sendMessage = t.mock.fn(async () => { throw new Error('simulated Zalo timeout'); });
  const { pool, account } = await connected(t, sendMessage, ['50005']);
  const direct = decodeScheduledBody(body({ message: '' }))!;
  assert.equal(await pool.sendScheduledFile(account.id, direct), 'unknown');
  assert.equal(await pool.sendScheduledFile(account.id, direct), 'unknown');
  assert.equal(sendMessage.mock.callCount(), 1);

  const absent = decodeScheduledBody(body({ threadType: 'group', threadId: '60006', deliveryId: 'b'.repeat(64) }))!;
  assert.equal(await pool.sendScheduledFile(account.id, absent), 'group_absent');
  assert.equal(sendMessage.mock.callCount(), 1);
});

test('a scheduled workbook keeps its XLSX name and its echoes never archive the file link', async (t) => {
  const content = { title: workbookFilename, href: 'https://files.example.invalid/private-workbook' };
  const echo = { isSelf: true, type: 1, threadId: '50005', data: {
    msgId: '90002', uidFrom: '10001', msgType: 'share.file', ts: String(Date.now()), content,
  } };
  const sendMessage = t.mock.fn(async (payload: unknown) => {
    if (typeof payload === 'string') return { message: { msgId: '90001' }, attachment: [] };
    for (const handler of connection.listener.listeners('message')) await handler(echo);
    return { message: null, attachment: [{ msgId: echo.data.msgId }] };
  });
  const connection = await connected(t, sendMessage, ['50005']);
  const { pool, store, account, listener } = connection;
  const noteManual = t.mock.method(store, 'noteManualChatbotReply');
  const input = decodeScheduledBody(workbookBody({ message: 'BBI gửi bảng công nợ kèm theo.' }))!;
  assert.equal(await pool.sendScheduledFile(account.id, input), 'sent');
  assert.equal(await pool.sendScheduledFile(account.id, input), 'sent');
  assert.equal(sendMessage.mock.callCount(), 2);
  assert.deepEqual(sendMessage.mock.calls[1]?.arguments, [{
    msg: '', attachments: [{ data: workbook, filename: workbookFilename, metadata: { totalSize: workbook.length } }],
  }, '50005', 1]);
  assert.equal(noteManual.mock.callCount(), 0);
  for (const handler of listener.listeners('old_messages')) {
    await handler([{ ...echo, data: { ...echo.data, msgId: '90003' } }]);
  }
  const thread = (await store.getAccount(account.id))?.threads['group:50005'];
  for (const id of ['90002', '90003']) {
    assert.equal(thread?.messages[id]?.content, '[Tệp công nợ]');
    assert.deepEqual(thread?.messages[id]?.attachments, []);
  }
  assert.ok(!JSON.stringify(thread).includes('private-workbook'));
});

test('a workbook is held if group access changes after text, and the partial send cannot retry', async (t) => {
  const groups = ['50005'];
  const sendMessage = t.mock.fn(async () => {
    groups.length = 0;
    return { message: { msgId: '90001' }, attachment: [] };
  });
  const { pool, account } = await connected(t, sendMessage, groups);
  const input = decodeScheduledBody(workbookBody())!;
  assert.equal(await pool.sendScheduledFile(account.id, input), 'unknown');
  assert.equal(await pool.sendScheduledFile(account.id, input), 'unknown');
  assert.equal(sendMessage.mock.callCount(), 1);
});
