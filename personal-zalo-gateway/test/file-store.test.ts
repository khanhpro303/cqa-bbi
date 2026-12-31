import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { buildChatbotRequest } from '../src/chatbot/cqa-chatbot-client.js';
import type { IncomingGatewayMessage } from '../src/types.js';
import { attachZaloListener } from '../src/zalo/listener.js';
import { GatewayStore } from '../src/store/file-store.js';

test('GatewayStore deduplicates messages and builds pending sync batches', async () => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();

  const account = await store.saveAccount({
    tenantId: 'tenant-1',
    channelId: 'channel-1',
    importEndpoint: 'http://localhost:8080/api/internal/imports/personal-zalo',
    importSecret: 'secret-1',
  });

  const inserted = await store.recordIncomingMessage(account.id, {
    senderUid: 'u-1',
    senderName: 'Alice',
    content: 'hello',
    contentType: 'text',
    msgId: 'm-1',
    timestamp: Date.parse('2026-04-08T00:00:00.000Z'),
    isSelf: false,
    threadId: 'u-1',
    threadType: 'user',
  });

  const duplicate = await store.recordIncomingMessage(account.id, {
    senderUid: 'u-1',
    senderName: 'Alice',
    content: 'hello',
    contentType: 'text',
    msgId: 'm-1',
    timestamp: Date.parse('2026-04-08T00:00:00.000Z'),
    isSelf: false,
    threadId: 'u-1',
    threadType: 'user',
  });

  assert.equal(inserted, true);
  assert.equal(duplicate, false);

  const batch = await store.nextSyncBatch(account.id, 10, 10);
  assert.ok(batch);
  assert.equal(batch?.conversations.length, 1);
  assert.equal(batch?.conversations[0]?.messages.length, 1);

  await store.markBatchSynced(account.id, { 'user:u-1': ['m-1'] }, '2026-04-08T00:05:00.000Z');
  const nextBatch = await store.nextSyncBatch(account.id, 10, 10);
  assert.equal(nextBatch, null);
});

test('manual chatbot reply timestamps survive a GatewayStore restart', async (t) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-manual-reply-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const statePath = path.join(dir, 'state.json');
  const store = new GatewayStore(statePath);
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant', channelId: 'channel', accountExternalId: '10001',
    importEndpoint: 'http://localhost/import', importSecret: 'test-secret',
  });
  const observedAt = Date.now() - 1_000;

  await store.noteManualChatbotReply(account.id, 'group', '50005', observedAt);
  await store.noteManualChatbotReply(account.id, 'group', '50005', null);

  const restarted = new GatewayStore(statePath);
  await restarted.init();
  const repliedAt = await restarted.manualChatbotReplyAt(account.id, 'group', '50005');
  assert.equal(repliedAt, observedAt);
  assert.equal(await restarted.manualChatbotReplyAt(account.id, 'user', '50005'), undefined);
});

test('replayed history adds a missing reply ID to the archive without starting a bot turn', async (t) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-reply-replay-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant', channelId: 'channel', accountExternalId: '10001',
    importEndpoint: 'http://localhost/import', importSecret: 'test-secret',
  });
  const message = {
    senderUid: '20002', senderName: 'Uyên', content: 'đã xử lý', contentType: 'text', msgId: '40004',
    timestamp: Date.now(), isSelf: false, threadId: '20002', threadType: 'user' as const,
    rawData: { message_type: 'webchat' }, sourceContentIsString: true, sourceTimestampIsValid: true,
  };
  assert.equal(await store.recordIncomingMessage(account.id, message), true);
  await store.markBatchSynced(account.id, { 'user:20002': ['40004'] }, new Date().toISOString());

  assert.equal(await store.recordIncomingMessage(account.id, {
    ...message, rawData: { ...message.rawData, zalo_reply: { message_id: '30003' } },
  }, true, true), false);
  assert.equal((await store.listChatbotTurns(account.id)).length, 0);
  const replay = await store.nextSyncBatch(account.id, 10, 10);
  assert.deepEqual(replay?.conversations[0]?.messages[0]?.raw_data.zalo_reply, { message_id: '30003' });

  // A later conflicting replay cannot rewrite the first archived relationship.
  assert.equal(await store.recordIncomingMessage(account.id, {
    ...message, rawData: { ...message.rawData, zalo_reply: { message_id: '99999' } },
  }, true, true), false);
  assert.deepEqual((await store.getAccount(account.id))?.threads['user:20002'].messages['40004'].rawData.zalo_reply,
    { message_id: '30003' });
});

test('an old import acknowledgement cannot mark a newly enriched reply reference synced', async (t) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-reply-ack-race-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant', channelId: 'channel', accountExternalId: '10001',
    importEndpoint: 'http://localhost/import', importSecret: 'test-secret',
  });
  const message = {
    senderUid: '20002', senderName: 'Uyên', content: 'đã xử lý', contentType: 'text', msgId: '40004',
    timestamp: Date.now(), isSelf: false, threadId: '20002', threadType: 'user' as const,
    rawData: { message_type: 'webchat' }, sourceContentIsString: true, sourceTimestampIsValid: true,
  };
  await store.recordIncomingMessage(account.id, message);
  const oldBatch = await store.nextSyncBatch(account.id, 10, 10);
  assert.equal(oldBatch?.conversations[0]?.messages[0]?.raw_data.zalo_reply, undefined);

  await store.recordIncomingMessage(account.id, {
    ...message, rawData: { ...message.rawData, zalo_reply: { message_id: '30003' } },
  }, false, true);
  await store.markBatchSynced(account.id, { 'user:20002': ['40004'] }, new Date().toISOString(), {
    'user:20002': { '40004': null },
  });
  const enriched = await store.nextSyncBatch(account.id, 10, 10);
  assert.deepEqual(enriched?.conversations[0]?.messages[0]?.raw_data.zalo_reply, { message_id: '30003' });

  await store.markBatchSynced(account.id, { 'user:20002': ['40004'] }, new Date().toISOString(), {
    'user:20002': { '40004': '30003' },
  });
  assert.equal(await store.nextSyncBatch(account.id, 10, 10), null);
});

test('late history and import updates preserve a disconnected account connection error', async (t) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-sync-errors-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const { id } = await store.saveAccount({
    tenantId: 'tenant', channelId: 'channel', importEndpoint: 'http://localhost/import', importSecret: 'test',
  });
  const connectionError = 'QR expired. Start a new login.';
  const importError = 'Import channel is unavailable';
  const syncedAt = '2026-04-08T00:05:00.000Z';
  await store.setAccountRuntime(id, { lastError: connectionError });

  await store.recordIncomingMessage(id, {
    senderUid: 'u-1', senderName: 'Alice', content: 'hello', contentType: 'text',
    msgId: 'm-1', timestamp: Date.parse(syncedAt), isSelf: false, threadId: 'u-1', threadType: 'user',
  }, false, true);
  assert.equal((await store.getAccount(id))?.lastError, connectionError);

  await store.setAccountRuntime(id, { lastError: importError, syncBlockedReason: importError, syncBlockedAt: syncedAt });
  const blocked = await store.getAccount(id);
  assert.equal(blocked?.lastError, connectionError);
  assert.equal(blocked?.syncBlockedReason, importError);

  await store.markBatchSynced(id, { 'user:u-1': ['m-1'] }, syncedAt);
  const synced = await store.getAccount(id);
  assert.equal(synced?.lastError, connectionError);
  assert.equal(synced?.syncBlockedReason, undefined);
  assert.equal(synced?.lastImportedAt, syncedAt);

  await store.setAccountRuntime(id, { lastError: '' });
  await store.setAccountRuntime(id, { lastError: importError, syncBlockedReason: importError });
  assert.equal((await store.getAccount(id))?.lastError, importError);
  await store.markBatchSynced(id, {}, syncedAt);
  assert.equal((await store.getAccount(id))?.lastError, '');
});

test('recoverChatbotTurns never replays an interrupted CQA request or Zalo send', async () => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-recovery-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant-1', channelId: 'channel-1', importEndpoint: 'http://localhost', importSecret: 'secret',
    accountExternalId: '10001',
  });
  const incoming = {
    senderUid: '20002', senderName: 'Alice', content: 'hello', contentType: 'text', msgId: 'recovery-1',
    timestamp: Date.now(), isSelf: false, threadId: '20002', threadType: 'user' as const,
    sourceContentIsString: true, sourceTimestampIsValid: true, rawData: { message_type: 'webchat' },
  };
  await store.recordIncomingMessage(account.id, incoming, true);
  const key = await store.activateChatbotTurn(account.id, incoming);
  assert.ok(key);
  await store.transitionChatbotTurn(account.id, key, 'pending', 'processing');

  await store.recoverChatbotTurns(account.id);

  const turns = await store.listChatbotTurns(account.id);
  assert.equal(turns[0]?.[1].status, 'unknown');
  assert.equal(turns[0]?.[1].lastError, 'gateway_restarted_while_cqa_request_was_in_flight');
});

test('20 replayed synced conversations cannot hide the next unsynced conversation', async (t) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-replay-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const statePath = path.join(dir, 'state.json');
  const store = new GatewayStore(statePath);
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant', channelId: 'channel', importEndpoint: 'http://localhost/import', importSecret: 'test',
  });
  const incoming = (index: number) => ({
    senderUid: String(index), senderName: 'customer', threadId: String(index), threadType: 'user' as const,
    timestamp: Date.UTC(2026, 0, 1) + index, msgId: String(index), content: 'test', contentType: 'text', isSelf: false,
  });
  for (let index = 1; index <= 20; index++) await store.recordIncomingMessage(account.id, incoming(index));
  const first = await store.nextSyncBatch(account.id, 20, 200);
  assert.equal(first?.conversations.length, 20);
  await store.markBatchSynced(account.id, Object.fromEntries(first!.conversations.map(
    (conv) => [conv.threadKey, conv.messages.map((message) => message.external_id)],
  )), new Date().toISOString());
  for (let index = 1; index <= 20; index++) await store.recordIncomingMessage(account.id, incoming(index));
  assert.equal((await store.getAccount(account.id))?.threads['user:1'].pending, false);

  // Production volumes may already contain pending flags left behind by older releases.
  const state = JSON.parse(await fs.readFile(statePath, 'utf8'));
  for (const thread of first!.conversations) state.accounts[account.id].threads[thread.threadKey].pending = true;
  await fs.writeFile(statePath, JSON.stringify(state));
  await store.recordIncomingMessage(account.id, incoming(21));
  const next = await store.nextSyncBatch(account.id, 20, 200);
  assert.deepEqual(next?.conversations.map((conv) => conv.threadKey), ['user:21']);
});

test('a message written from another account of the workspace names that account', async (t) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-sibling-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = async (tenantId: string, channelId: string, uid: string) => {
    const { id } = await store.saveAccount({
      tenantId, channelId, accountExternalId: uid, importEndpoint: 'http://localhost:8080/api/internal/imports/personal-zalo', importSecret: 'secret',
    });
    return (await store.setAccountRuntime(id, { status: 'connected', zaloUid: uid, zaloGlobalId: `GLOBAL${uid}` }))!;
  };
  const a = await account('tenant-1', 'channel-a', '10001');
  const b = await account('tenant-1', 'channel-b', '20002');
  await account('tenant-2', 'channel-c', '30003');

  // Account A sees everyone under IDs of its own.
  const people: Record<string, string> = { '77002': 'GLOBAL20002', '77003': 'GLOBAL30003', '77004': 'GLOBALCUSTOMER', '77005': '', '20002': 'GLOBALOTHER' };
  const listener = Object.assign(new EventEmitter(), { start() {} });
  const heard: IncomingGatewayMessage[] = [];
  attachZaloListener({
    accountId: a.id, ownId: '10001', store, onDisconnected: async () => {},
    api: {
      listener,
      getUserInfo: async (uid: string) => ({ changed_profiles: { [`${uid}_0`]: { zaloName: `Zalo ${uid}`, globalId: people[uid] } } }),
      getGroupInfo: async () => ({ gridInfoMap: { '50005': { name: 'Đại lý Minh', globalId: 'GLOBALGROUP' } } }),
    },
    onLiveMessage: async (message) => { heard.push(message); },
  });
  const write = async (uidFrom: string, type: 0 | 1): Promise<Record<string, unknown>> => {
    const ts = String(Date.now());
    const data = { msgId: `9${heard.length}${uidFrom}`, uidFrom, msgType: 'webchat', ts, content: 'lấy 10 cái FF399 nhé' };
    for (const handler of listener.listeners('message')) {
      await handler({ type, threadId: type === 1 ? '50005' : uidFrom, isSelf: uidFrom === '0', data });
    }
    const message = heard.at(-1)!;
    assert.equal(message.senderUid, uidFrom);
    const request = buildChatbotRequest(a, message, { baseUrl: 'http://app:8080', secret: 'x'.repeat(32) });
    assert.ok(request);
    return JSON.parse(request.body);
  };
  const say = async (uidFrom: string) => (await write(uidFrom, 1)).sender_channel_id;
  assert.equal(await say('77002'), 'channel-b');
  // In a 1:1 chat too, and with the account: a channel can change its Zalo.
  for (const type of [0, 1] as const) {
    const sent = await write('77002', type);
    assert.deepEqual([sent.sender_channel_id, sent.sender_account_id], ['channel-b', '20002']);
    const customer = await write('77004', type);
    assert.equal('sender_channel_id' in customer || 'sender_account_id' in customer, false);
  }
  assert.equal(await say('77003'), undefined, 'an account of another workspace is a stranger');
  assert.equal(await say('77004'), undefined);
  assert.equal(await say('77005'), undefined, 'Zalo gave no global ID');
  assert.equal(await say('20002'), undefined, 'the same number for someone else');
  const saved = (await store.getAccount(a.id))!;
  assert.equal(saved.threads['group:50005']?.globalId, 'GLOBALGROUP');
  assert.equal(Object.values(saved.chatbotTurns ?? {})[0]?.message.senderChannelId, 'channel-b');
  people['20002'] = '';
  assert.equal(await say('20002'), undefined, 'the same number proves nothing');

  // B's account was connected under an older channel before.
  const old = await account('tenant-1', 'channel-0', '20002');
  await store.setAccountRuntime(old.id, { status: 'disconnected' });
  await store.setAccountRuntime(b.id, { status: 'connected' });
  assert.equal(await say('77002'), 'channel-b');
  await store.setAccountRuntime(b.id, { status: 'disconnected' });
  await store.setAccountRuntime(old.id, { status: 'connected' });
  assert.equal(await say('77002'), 'channel-0');
  // B's channel signed in with another Zalo: the old record still knows whose the first one was.
  const now = await account('tenant-1', 'channel-b', '20009');
  await store.setAccountRuntime(old.id, { status: 'disconnected', syncBlockedReason: 'channel_inactive' });
  assert.deepEqual(await write('77002', 0).then((sent) => [sent.sender_channel_id, sent.sender_account_id]), ['channel-b', '20002']);
  await store.deleteAccount(now.id);
  await store.setAccountRuntime(old.id, { status: 'connected', syncBlockedReason: undefined });
  await store.setAccountRuntime(b.id, { status: 'connected', syncBlockedReason: 'channel_inactive' });
  assert.equal(await say('77002'), 'channel-0', 'CQA no longer has the channel of the other record');
  await store.setAccountRuntime(old.id, { status: 'disconnected' });
  assert.equal(await say('77002'), 'channel-0', 'nor when the live one is offline');
  await store.setAccountRuntime(old.id, { syncBlockedReason: 'channel_inactive' });
  assert.equal(await say('77002'), 'channel-b', 'a bot whose channel is off is still no customer');
  await store.setAccountRuntime(old.id, { syncBlockedReason: undefined });

  people['77002'] = '';
  assert.equal(await say('77002'), 'channel-0', 'Zalo told who this is before');
  people['77002'] = 'GLOBALCUSTOMER';
  assert.equal(await say('77002'), undefined, 'the latest answer counts');
});
