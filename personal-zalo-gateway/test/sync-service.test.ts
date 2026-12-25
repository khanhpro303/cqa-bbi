import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test, { type TestContext } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { GatewayStore } from '../src/store/file-store.js';
import { SyncService } from '../src/sync/sync-service.js';
import type { IncomingGatewayMessage } from '../src/types.js';

async function storeWithPendingMessage() {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-sync-'));
  const stateFile = path.join(dir, 'state.json');
  const store = new GatewayStore(stateFile);
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant-1',
    channelId: 'deleted-channel',
    importEndpoint: 'http://cqa.test/api/internal/imports/personal-zalo',
    importSecret: 'secret-1',
    accountExternalId: 'zalo-1',
  });
  await store.recordIncomingMessage(account.id, {
    senderUid: 'u-1',
    senderName: 'Alice',
    content: 'hello',
    contentType: 'text',
    msgId: 'm-1',
    timestamp: Date.parse('2026-11-18T12:00:00.000Z'),
    isSelf: false,
    threadId: 'u-1',
    threadType: 'user',
  });
  return { store, account, stateFile };
}

function successfulAcknowledgement(init?: RequestInit, overrides: Record<string, unknown> = {}) {
  const request = JSON.parse(String(init?.body));
  const messages = request.conversations.reduce(
    (total: number, conversation: { messages: unknown[] }) => total + conversation.messages.length,
    0,
  );
  return Response.json({
    request_id: request.request_id,
    conversations: request.conversations.length,
    messages_processed: messages,
    messages_inserted: messages,
    messages_deduplicated: 0,
    ...overrides,
  }, { status: 202 });
}

function isSettingsRequest(request: RequestInfo | URL) {
  return new URL(String(request)).pathname.endsWith('/settings');
}

function mockLegacyCQA(t: TestContext, importResponse: (init?: RequestInit) => Response) {
  return t.mock.method(globalThis, 'fetch', async (request: RequestInfo | URL, init?: RequestInit) =>
    isSettingsRequest(request) ? new Response(null, { status: 404 }) : importResponse(init));
}

test('an account whose CQA channel is gone is paused instead of retried every interval', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  let calls = 0;
  let answer = (_init?: RequestInit) => new Response('{"error":"invalid_internal_target"}', { status: 401 });
  mockLegacyCQA(t, (init) => {
    calls++;
    return answer(init);
  });
  const service = new SyncService(store, 60_000, 10, 10, 5_000);

  await service.syncAll();
  assert.equal(calls, 1);
  let stored = await store.getAccount(account.id);
  assert.match(stored?.syncBlockedReason || '', /deleted-channel/);

  await service.syncAll();
  assert.equal(calls, 1, 'a paused account must not be sent again on schedule');

  // CQA revalidates the immutable binding: syncing resumes.
  await store.saveAccount({ ...account }, account.id);
  answer = (init) => successfulAcknowledgement(init);
  await service.syncAll();
  assert.equal(calls, 2);
  stored = await store.getAccount(account.id);
  assert.equal(stored?.syncBlockedReason, undefined);
  assert.equal(await store.nextSyncBatch(account.id, 10, 10), null);
  assert.equal(service.healthSnapshot().failingAccounts, 0);
});

test('other import failures are still retried on the next interval', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  let calls = 0;
  let now = Date.now();
  t.mock.method(Date, 'now', () => now);
  mockLegacyCQA(t, () => {
    calls++;
    return new Response('{"error":"invalid_internal_signature"}', { status: 401 });
  });
  const service = new SyncService(store, 60_000, 10, 10, 5_000);
  await service.syncAll();
  now += 60_000;
  await service.syncAll();
  assert.equal(calls, 2);
  assert.equal((await store.getAccount(account.id))?.syncBlockedReason, undefined);
});

test('a mismatched acknowledgement keeps the batch pending until CQA confirms the same request', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  let calls = 0;
  let now = Date.now();
  t.mock.method(Date, 'now', () => now);
  mockLegacyCQA(t, (init) => {
    calls++;
    return successfulAcknowledgement(init, calls === 1 ? { request_id: 'another-request' } : {});
  });
  const service = new SyncService(store, 60_000, 10, 10, 5_000);

  await service.syncAll();
  assert.ok(await store.nextSyncBatch(account.id, 10, 10), 'unacknowledged messages must remain durable');
  assert.equal(service.healthSnapshot().failures, 1);

  now += 60_000;
  await service.syncAll();
  assert.equal(calls, 2);
  assert.equal(await store.nextSyncBatch(account.id, 10, 10), null);
  assert.equal(service.healthSnapshot().failingAccounts, 0);
});

test('deleteAccount removes the account', async () => {
  const { store, account } = await storeWithPendingMessage();
  assert.equal(await store.deleteAccount(account.id), true);
  assert.equal(await store.getAccount(account.id), null);
  assert.equal(await store.deleteAccount(account.id), false);
});

test('an inconsistent physical and configured Zalo identity is never synchronized', async (t) => {
  const { store, account, stateFile } = await storeWithPendingMessage();
  const state = JSON.parse(await fs.readFile(stateFile, 'utf8'));
  state.accounts[account.id].zaloUid = 'physical-zalo';
  state.accounts[account.id].accountExternalId = 'configured-zalo';
  await fs.writeFile(stateFile, JSON.stringify(state));
  const fetchMock = t.mock.method(globalThis, 'fetch', async () => Response.json({}));
  const service = new SyncService(store, 60_000, 10, 10, 5_000);

  await service.syncAll();

  assert.equal(fetchMock.mock.callCount(), 0);
  await assert.rejects(store.nextSyncBatch(account.id, 10, 10), /account_identity_mismatch/);
});

test('health snapshot reports sync outcomes without account identifiers', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  mockLegacyCQA(t, (init) => successfulAcknowledgement(init));
  const service = new SyncService(store, 60_000, 10, 10, 5_000);
  t.after(() => service.stop());

  service.start();
  for (let attempt = 0; attempt < 100 && !service.healthSnapshot().lastSuccessAt; attempt++) {
    await delay(10);
  }
  const snapshot = service.healthSnapshot();
  assert.equal(snapshot.running, true);
  assert.equal(snapshot.shuttingDown, false);
  assert.equal(snapshot.attempts, 1);
  assert.equal(snapshot.failures, 0);
  assert.equal(snapshot.failingAccounts, 0);
  assert.ok(snapshot.lastAttemptAt);
  assert.ok(snapshot.lastSuccessAt);
  assert.equal(JSON.stringify(snapshot).includes(account.id), false);

  assert.equal(await service.shutdown(100), true);
  assert.equal(service.healthSnapshot().running, false);
  assert.equal(service.healthSnapshot().shuttingDown, true);
});

test('shutdown stops new sync work and reports a bounded drain timeout', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  await store.recordIncomingMessage(account.id, {
    senderUid: 'u-1', senderName: 'Alice', content: 'second', contentType: 'text', msgId: 'm-2',
    timestamp: Date.parse('2026-11-18T12:01:00.000Z'), isSelf: false, threadId: 'u-1', threadType: 'user',
  });
  let releaseFetch!: () => void;
  const pendingFetch = new Promise<void>((resolve) => { releaseFetch = resolve; });
  let calls = 0;
  t.mock.method(globalThis, 'fetch', async (_request: RequestInfo | URL, init?: RequestInit) => {
    calls++;
    await pendingFetch;
    return successfulAcknowledgement(init);
  });
  const service = new SyncService(store, 60_000, 10, 1, 5_000);
  const sync = service.syncAccount(account.id);
  await delay(10);

  assert.equal(await service.shutdown(10), false);
  await service.syncAccount(account.id);
  assert.equal(calls, 1, 'shutdown must reject new sync work');
  releaseFetch();
  await sync;
  assert.equal(calls, 1, 'shutdown must not start the next pending batch');
  assert.equal(service.healthSnapshot().inFlight, 0);
  assert.ok(await store.nextSyncBatch(account.id, 10, 10), 'unsent batches remain durable for restart');
});

test('a successful idle account does not clear another account failure', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  await store.saveAccount({
    tenantId: 'tenant-2', channelId: 'idle', importEndpoint: 'http://cqa.test', importSecret: 'secret-2',
    accountExternalId: 'zalo-2',
  });
  mockLegacyCQA(t, () => new Response('{"error":"temporary"}', { status: 500 }));
  const service = new SyncService(store, 60_000, 10, 10, 5_000);

  await service.syncAll();
  const snapshot = service.healthSnapshot();
  assert.equal(snapshot.failingAccounts, 1);
  assert.equal(snapshot.failures, 1);

  await store.deleteAccount(account.id);
  await service.syncAll();
  assert.equal(service.healthSnapshot().failingAccounts, 0, 'deleted accounts must not keep readiness degraded');
});

test('each channel follows its own configured interval and changes take effect before the previous interval expires', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  const other = await store.saveAccount({
    tenantId: 'tenant-2', channelId: 'slower-channel', importEndpoint: account.importEndpoint, importSecret: 'secret-2',
    accountExternalId: 'zalo-2',
  });
  let now = Date.now();
  t.mock.method(Date, 'now', () => now);
  const minutes = new Map([[account.channelId, 1], [other.channelId, 5]]);
  t.mock.method(globalThis, 'fetch', async (request: RequestInfo | URL, init?: RequestInit) => {
    if (!isSettingsRequest(request)) return successfulAcknowledgement(init);
    const channelId = JSON.parse(String(init?.body)).channel_id;
    return Response.json({ active: true, sync_interval_minutes: minutes.get(channelId) });
  });
  const service = new SyncService(store, 900_000, 10, 10, 5_000);

  await service.syncAll();
  assert.equal(service.healthSnapshot().attempts, 2, 'startup should attempt each configured account');
  now += 59_999;
  await service.syncAll();
  assert.equal(service.healthSnapshot().attempts, 2);
  now += 1;
  await service.syncAll();
  assert.equal(service.healthSnapshot().attempts, 3, 'only the one-minute channel is due');
  minutes.set(other.channelId, 1);
  await service.syncAll();
  assert.equal(service.healthSnapshot().attempts, 4, 'the new interval applies without reconnect');
});

test('a paused channel and an unavailable settings route do not flush pending messages', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  let status = 401;
  let active = false;
  let uploads = 0;
  t.mock.method(globalThis, 'fetch', async (request: RequestInfo | URL, init?: RequestInit) => {
    if (!isSettingsRequest(request)) {
      uploads++;
      return successfulAcknowledgement(init);
    }
    if (status !== 200) return Response.json({ error: 'invalid_internal_target' }, { status });
    return Response.json({ active });
  });
  const service = new SyncService(store, 900_000, 10, 10, 5_000);

  await service.syncAll();
  assert.equal(service.healthSnapshot().failingAccounts, 1);
  assert.equal((await store.getAccount(account.id))?.syncBlockedReason, undefined);
  status = 200;
  await service.syncAll();
  assert.equal(service.healthSnapshot().failingAccounts, 0, 'intentionally paused is not failing');
  assert.equal(uploads, 0);
  assert.ok(await store.nextSyncBatch(account.id, 10, 10));
  active = true;
  await service.syncAll();
  assert.equal(uploads, 1);
  assert.equal(await store.nextSyncBatch(account.id, 10, 10), null);
});

test('messages sent while the channel is off never reach CQA, and those from before and after do', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  let now = Date.parse('2026-11-18T13:00:00.000Z');
  t.mock.method(Date, 'now', () => now);
  const send = (msgId: string, overrides: Partial<IncomingGatewayMessage> = {}, historyOnly = false) =>
    store.recordIncomingMessage(account.id, {
      senderUid: 'u-1', senderName: 'Alice', content: msgId, contentType: 'text', msgId,
      timestamp: now, isSelf: false, threadId: 'u-1', threadType: 'user', ...overrides,
    }, false, historyOnly);
  // CQA writes its local time, the gateway stores UTC.
  let settings: Record<string, unknown> = { active: false, inactive_since: '2026-11-18T19:30:00+07:00' };
  let whileAsking = async () => {};
  const batches: { conversation: { last_message_at: string }; messages: { external_id: string }[] }[] = [];
  const imported = () => batches.flatMap(({ messages }) => messages.map((message) => message.external_id));
  t.mock.method(globalThis, 'fetch', async (request: RequestInfo | URL, init?: RequestInit) => {
    if (isSettingsRequest(request)) {
      const answer = settings;
      await whileAsking();
      return Response.json(answer);
    }
    batches.push(...JSON.parse(String(init?.body)).conversations);
    return successfulAcknowledgement(init);
  });
  const service = new SyncService(store, 60_000, 10, 10, 5_000);

  // The backlog of a channel that was off long before this gateway started.
  await send('off-direct', { timestamp: Date.parse('2026-11-18T12:30:00.000Z') });
  await send('off-group', { threadId: 'g-1', threadType: 'group' });
  await send('off-self', { isSelf: true });
  // Arrives after the gateway read its messages: the channel may be on by then.
  whileAsking = () => send('while-asking').then(() => undefined);
  await service.syncAll();
  whileAsking = async () => {};

  const stored = (await store.getAccount(account.id))!;
  assert.deepEqual(Object.values(stored.threads).flatMap((conv) =>
    conv.messageOrder.filter((id) => !conv.messages[id]!.syncedAt)), ['m-1', 'while-asking']);
  assert.equal(stored.threads['group:g-1']!.pending, false);
  assert.equal(stored.threads['user:u-1']!.messages['off-direct']!.content, 'off-direct', 'the gateway still knows the message');
  assert.equal(service.healthSnapshot().failingAccounts, 0);
  assert.equal(batches.length, 0);
  await service.syncAll();

  // A reconnect replays history, this time with the message it replies to.
  await send('off-direct', { rawData: { zalo_reply: { message_id: '123' } } }, true);
  settings = { active: true };
  await service.syncAll();
  assert.deepEqual(imported(), ['m-1']);
  assert.equal(batches[0]!.conversation.last_message_at, '2026-11-18T12:00:00.000Z', 'CQA has no later message');

  now += 60_000;
  await send('on-again', { threadId: 'g-1', threadType: 'group' });
  await service.syncAll();
  assert.deepEqual(imported(), ['m-1', 'on-again']);

  // Off again before the next check: what was sent in between still arrives.
  now += 1_000;
  await send('on-briefly');
  now += 1_000;
  settings = { active: false, inactive_since: new Date(now).toISOString() };
  await service.syncAll();
  settings = { active: true };
  now += 60_000;
  await service.syncAll();
  assert.deepEqual(imported(), ['m-1', 'on-again', 'on-briefly']);
});

test('a recall reaches CQA only for a message sent before the channel was switched off', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  const inactiveSince = '2026-11-18T12:30:00.000Z';
  let active = false;
  const imported: string[] = [];
  t.mock.method(globalThis, 'fetch', async (request: RequestInfo | URL, init?: RequestInit) => {
    if (isSettingsRequest(request)) return Response.json(active ? { active } : { active, inactive_since: inactiveSince });
    for (const { messages } of JSON.parse(String(init?.body)).conversations) {
      imported.push(...messages.map((message: { external_id: string }) => message.external_id));
    }
    return successfulAcknowledgement(init);
  });
  const service = new SyncService(store, 60_000, 10, 10, 5_000);
  const send = (msgId: string, contentType = 'text') => store.recordIncomingMessage(account.id, {
    senderUid: 'u-1', senderName: 'Alice', content: '', contentType, msgId,
    timestamp: Date.parse('2026-11-18T13:00:00.000Z'), isSelf: false, threadId: 'u-1', threadType: 'user',
  });

  await send('off-1');
  await send('off-2');
  await send('recall:u-1:off-1', 'recall');
  await service.syncAll();
  await send('recall:u-1:off-2', 'recall');
  await send('recall:u-1:m-1', 'recall');
  await service.syncAll();
  active = true;
  await service.syncAll();

  assert.deepEqual(imported, ['m-1', 'recall:u-1:m-1']);
});

test('messages of a paused account wait when CQA does not say since when, and a failed skip leaves other accounts alone', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  await store.saveAccount({
    tenantId: 'tenant-2', channelId: 'on', importEndpoint: 'http://cqa.test', importSecret: 'secret-2', accountExternalId: 'zalo-2',
  });
  let paused: Record<string, unknown> = { active: false };
  t.mock.method(globalThis, 'fetch', async (_request: RequestInfo | URL, init?: RequestInit) =>
    Response.json(JSON.parse(String(init?.body)).channel_id === 'on' ? { active: true } : paused));
  const service = new SyncService(store, 1, 10, 10, 5_000);

  await service.syncAll();
  assert.ok(await store.nextSyncBatch(account.id, 10, 10), 'an older CQA release');
  paused = { active: false, inactive_since: 'yesterday' };
  await service.syncAll();
  assert.ok(await store.nextSyncBatch(account.id, 10, 10), 'an unreadable time');
  assert.equal(service.healthSnapshot().failingAccounts, 1);

  t.mock.method(store, 'skipImportsSince', async () => { throw new Error('disk_full'); });
  paused = { active: false, inactive_since: '2026-11-18T00:00:00Z' };
  const attempts = service.healthSnapshot().attempts;
  await delay(2);
  await service.syncAll();
  assert.equal(service.healthSnapshot().attempts, attempts + 1);
});

test('an absent interval uses the legacy default measured from the latest manual sync', async (t) => {
  const { store, account } = await storeWithPendingMessage();
  const deploymentInterval = 900_000;
  let now = Date.now();
  t.mock.method(Date, 'now', () => now);
  t.mock.method(globalThis, 'fetch', async (request: RequestInfo | URL, init?: RequestInit) =>
    isSettingsRequest(request) ? Response.json({ active: true }) : successfulAcknowledgement(init));
  const service = new SyncService(store, deploymentInterval, 10, 10, 5_000);

  await service.syncAccount(account.id);
  now += deploymentInterval - 1;
  await service.syncAll();
  assert.equal(service.healthSnapshot().attempts, 1);
  now += 1;
  await service.syncAll();
  assert.equal(service.healthSnapshot().attempts, 2);
});
