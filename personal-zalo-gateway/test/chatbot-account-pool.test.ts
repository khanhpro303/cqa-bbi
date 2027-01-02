import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { EventEmitter } from 'node:events';
import fs from 'node:fs/promises';
import { createRequire } from 'node:module';
import os from 'node:os';
import path from 'node:path';
import test, { type TestContext } from 'node:test';
import { GatewayStore } from '../src/store/file-store.js';
import type { IncomingGatewayMessage } from '../src/types.js';
import { ZaloAccountPool } from '../src/zalo/account-pool.js';

const { FriendEventType, GroupEventType, initializeGroupEvent, Zalo } = createRequire(import.meta.url)('zca-js');
const session = { cookie: [], imei: 'test-device', userAgent: 'test-agent' };
const deliveryToken = 'test-delivery-token-at-least-16';

function directReply(payload: Record<string, unknown>): Response {
  return Response.json({ ...payload, delivery_token: deliveryToken });
}

function deliveryAuthorization(request: RequestInit): Response | null {
  const payload = JSON.parse(String(request.body));
  return payload.delivery_part ? Response.json({ allowed: true }) : null;
}

class TestListener extends EventEmitter {
  retryOnClose?: boolean;
  historyRequests = 0;

  start(options: { retryOnClose: boolean }) {
    this.retryOnClose = options.retryOnClose;
  }

  requestOldMessages() {
    this.historyRequests++;
  }

  async close(code: number) {
    for (const handleClose of this.rawListeners('closed')) {
      await handleClose.call(this, code, 'test close');
    }
  }

  async message(message: unknown) {
    for (const handleMessage of this.rawListeners('message')) {
      await handleMessage.call(this, message);
    }
  }

  async oldMessages(messages: unknown[]) {
    for (const handleOldMessages of this.rawListeners('old_messages')) {
      await handleOldMessages.call(this, messages);
    }
  }

  async undo(event: unknown) {
    for (const handleUndo of this.rawListeners('undo')) {
      await handleUndo.call(this, event);
    }
  }

  async friendEvent(event: unknown) {
    for (const handleFriendEvent of this.rawListeners('friend_event')) {
      await handleFriendEvent.call(this, event);
    }
  }

  async groupEvent(event: unknown) {
    for (const handleGroupEvent of this.rawListeners('group_event')) {
      await handleGroupEvent.call(this, event);
    }
  }

  stop() {}
}

async function connectFixture(
  t: TestContext,
  options: {
    ownId?: string;
    groupIds?: string[];
    getAllFriends?: (count: number, page: number) => Promise<unknown>;
    sendMessage?: (text: string, threadId: string, type: number) => Promise<unknown>;
  } = {},
) {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-pool-'));
  const stateFile = path.join(dir, 'state.json');
  const store = new GatewayStore(stateFile);
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'test-tenant',
    channelId: 'test-channel',
    importEndpoint: 'http://localhost/api/internal/imports/personal-zalo',
    importSecret: 'test-secret',
  });
  await store.setAccountRuntime(account.id, { sessionData: session });

  const listener = new TestListener();
  const login = t.mock.method(Zalo.prototype, 'login', async () => ({
    listener,
    getOwnId: () => options.ownId || 'test-account',
    getUserInfo: async () => ({}),
    getAllFriends: options.getAllFriends || (async () => []),
    getAllGroups: async () => ({ gridVerMap: Object.fromEntries((options.groupIds ?? []).map((id) => [id, '1'])) }),
    getGroupInfo: async () => ({ gridInfoMap: {} }),
    sendMessage: options.sendMessage || (async () => ({})),
  }));
  const pool = new ZaloAccountPool(store);
  t.after(async () => {
    await pool.shutdown(1_000);
    await fs.rm(dir, { recursive: true, force: true });
  });
  await pool.bootstrapReconnects();
  assert.equal((await store.getAccount(account.id))?.status, 'connected');
  return { account, stateFile, store, listener, login, pool };
}

test('Internbot sends caption and receipt only to a joined supervisor group and deduplicates after restart', async (t) => {
  configureTestChatbot(t);
  const chatSend = t.mock.fn(async () => ({}));
  const { account, stateFile, store, pool } = await connectFixture(t, {
    ownId: '10001', groupIds: ['50005'], sendMessage: chatSend,
  });
  const input = {
    tenantId: 'test-tenant', channelId: 'test-channel', accountExternalId: '10001', groupId: '50005',
    deliveryId: 'a'.repeat(64), filename: 'XNDH-ĐH900001-S084-1.png', caption: 'Bản nháp DH900001',
    width: 1, height: 1, image: Buffer.from('fake image bytes'), digest: 'b'.repeat(64),
  };
  assert.equal(await pool.sendInternbotOrderDraft(account.id, { ...input, groupId: '99999' }), 'group_absent');
  assert.equal(await pool.sendInternbotOrderDraft(account.id, input, () => true), 'unavailable');
  assert.equal(chatSend.mock.callCount(), 0);
  assert.equal(await pool.sendInternbotOrderDraft(account.id, input), 'sent');
  assert.equal(await pool.sendInternbotOrderDraft(account.id, input), 'sent');
  assert.equal(chatSend.mock.callCount(), 1);
  assert.deepEqual(chatSend.mock.calls[0]?.arguments, [{
    msg: input.caption,
    attachments: [{ data: input.image, filename: input.filename, metadata: { totalSize: input.image.length, width: 1, height: 1 } }],
  }, '50005', 1]);

  const unknownId = 'c'.repeat(64);
  assert.equal(await store.reserveOrderDraftDelivery(account.id, unknownId, input.digest, 'previous-process'), 'reserved');
  const restartedStore = new GatewayStore(stateFile);
  assert.equal(await restartedStore.reserveOrderDraftDelivery(account.id, input.deliveryId, input.digest, 'new-process'), 'sent');
  assert.equal(await restartedStore.reserveOrderDraftDelivery(account.id, unknownId, input.digest, 'new-process'), 'unknown');
});

test('owner notices go 1:1 to one person without a group roster check', async (t) => {
  configureTestChatbot(t);
  const chatSend = t.mock.fn(async () => ({}));
  const { account, pool } = await connectFixture(t, { ownId: '10001', groupIds: [], sendMessage: chatSend });
  const input = {
    tenantId: 'test-tenant', channelId: 'test-channel', accountExternalId: '10001', groupId: '70007', threadType: 'user' as const,
    deliveryId: '1'.repeat(64), caption: '[THÔNG BÁO TỰ ĐỘNG] Đơn hàng DH900001', digest: '2'.repeat(64),
  };
  assert.equal(await pool.sendInternbotOrderDraft(account.id, input), 'sent');
  assert.equal(await pool.sendInternbotOrderDraft(account.id, input), 'sent');
  assert.equal(chatSend.mock.callCount(), 1);
  assert.deepEqual(chatSend.mock.calls[0]?.arguments, [input.caption, '70007', 0]);
});

test('the echo of a 1:1 order notice does not pass for a staff member typing', async (t) => {
  configureTestChatbot(t);
  const receipts = [{ message: { msgId: '7100001' } }, { message: null, attachment: [{ msgId: '7100002' }] }];
  const sendMessage = t.mock.fn(async () => receipts.shift());
  const { account, listener, pool, store } = await connectFixture(t, { ownId: '10001', sendMessage });
  const notice = (deliveryId: string, caption: string) => ({
    tenantId: 'test-tenant', channelId: 'test-channel', accountExternalId: '10001', groupId: '20002', threadType: 'user' as const,
    deliveryId: deliveryId.repeat(64), caption, digest: '2'.repeat(64),
  });
  assert.equal(await pool.sendInternbotOrderDraft(account.id, notice('1', 'Đơn DH900001')), 'sent');
  assert.equal(await pool.sendInternbotOrderDraft(account.id,
    { ...notice('3', 'Đơn DH900002'), image: Buffer.from('ảnh'), filename: 'don.png', width: 1, height: 1 }), 'sent');
  // By the id of its receipt, and by its words when the echo comes first.
  await listener.message(selfMessage('7100001', 'Đã sửa chữ'));
  await listener.message(selfMessage('7100002', { href: 'https://photo.test/don.png', description: '' }, 'chat.photo'));
  await listener.message(selfMessage('7100003', 'Đơn DH900001'));
  await listener.message(selfMessage('7100004', { href: 'https://photo.test/don.png', description: 'Đơn DH900002' }, 'chat.photo'));
  assert.equal(await store.manualChatbotReplyAt(account.id, 'user', '20002'), undefined);
  await listener.message(selfMessage('7100005', 'Anh chờ em chút nha'));
  assert.ok(await store.manualChatbotReplyAt(account.id, 'user', '20002'));
});

test('a notice that echoes while the same chat is being answered does not take the answer down', async (t) => {
  configureTestChatbot(t);
  let echo = async () => {};
  const replies: string[] = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const authorized = deliveryAuthorization(request);
    if (authorized) return authorized;
    await echo();
    return directReply({ reply: 'Dạ còn ạ' });
  });
  const sendMessage = t.mock.fn(async (content: unknown) => {
    const text = typeof content === 'string' ? content : (content as { msg: string }).msg;
    replies.push(text);
    // The echo of the notice comes before its receipt, in the middle of the turn.
    if (text === 'Đơn DH900003') await listener.message(selfMessage('7300001', text));
    return { message: { msgId: String(7300100 + replies.length) }, attachment: [] };
  });
  const { account, listener, pool, store } = await connectFixture(t, { ownId: '10001', sendMessage });
  echo = async () => {
    assert.equal(await pool.sendInternbotOrderDraft(account.id, {
      tenantId: 'test-tenant', channelId: 'test-channel', accountExternalId: '10001', groupId: '20002', threadType: 'user',
      deliveryId: '4'.repeat(64), caption: 'Đơn DH900003', digest: '2'.repeat(64),
    }), 'sent');
  };
  await listener.message(directMessage('531'));
  assert.equal(await store.manualChatbotReplyAt(account.id, 'user', '20002'), undefined);
  assert.deepEqual(replies, ['Đơn DH900003', 'Dạ còn ạ']);
});

test('order notices without an image are sent as plain group text once per delivery id', async (t) => {
  configureTestChatbot(t);
  const chatSend = t.mock.fn(async () => ({ message: { msgId: 90001 }, attachment: [] }));
  const { account, pool } = await connectFixture(t, { ownId: '10001', groupIds: ['50005'], sendMessage: chatSend });
  const input = {
    tenantId: 'test-tenant', channelId: 'test-channel', accountExternalId: '10001', groupId: '50005',
    deliveryId: 'e'.repeat(64), caption: 'Dạ đơn hàng DH900001 của anh/chị đang được giao ạ.', digest: 'f'.repeat(64),
  };
  const ids: string[] = [];
  const send = () => pool.sendInternbotOrderDraft(account.id, input, undefined, (id) => ids.push(id));
  assert.equal(await send(), 'sent');
  assert.equal(await send(), 'sent');
  assert.equal(chatSend.mock.callCount(), 1);
  assert.deepEqual(ids, ['90001']);
  assert.deepEqual(chatSend.mock.calls[0]?.arguments, [input.caption, '50005', 1]);
  assert.equal(await pool.sendInternbotOrderDraft(account.id, { ...input, digest: '0'.repeat(64) }), 'delivery_conflict');
});

test('Internbot does not resend an order draft when Zalo delivery is uncertain', async (t) => {
  configureTestChatbot(t);
  const chatSend = t.mock.fn(async () => { throw new Error('simulated Zalo timeout'); });
  const { account, pool } = await connectFixture(t, { ownId: '10001', groupIds: ['50005'], sendMessage: chatSend });
  const input = {
    tenantId: 'test-tenant', channelId: 'test-channel', accountExternalId: '10001', groupId: '50005',
    deliveryId: 'a'.repeat(64), filename: 'XNDH-DH900001-S084-1.png', caption: 'Bản nháp DH900001',
    width: 1, height: 1, image: Buffer.from('fake image bytes'), digest: 'b'.repeat(64),
  };
  assert.equal(await pool.sendInternbotOrderDraft(account.id, input), 'unknown');
  assert.equal(await pool.sendInternbotOrderDraft(account.id, input), 'unknown');
  assert.equal(chatSend.mock.callCount(), 1);
});

test('incoming and outgoing friend acceptance each push one delta without loading the Zalo roster', async (t) => {
  configureTestChatbot(t);
  const getAllFriends = t.mock.fn(async () => []);
  const payloads: Record<string, string>[] = [];
  let notifySecond!: () => void;
  const secondDelivered = new Promise<void>((resolve) => { notifySecond = resolve; });
  const fetchMock = t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    assert.equal(url, 'http://app:8080/api/internal/imports/personal-zalo/roster/friend-added');
    payloads.push(JSON.parse(String(request.body)));
    if (payloads.length === 2) notifySecond();
    return new Response(null, { status: 204 });
  });
  const { listener } = await connectFixture(t, { ownId: '10001', getAllFriends });

  await listener.friendEvent({
    type: FriendEventType.REQUEST,
    data: { fromUid: '20002', toUid: '10001', src: 0, message: '' },
    threadId: '10001',
    isSelf: false,
  });
  await listener.friendEvent({ type: FriendEventType.ADD, data: '20002', threadId: '20002', isSelf: false });

  const largeNumericId = '900719925474099312345678';
  await listener.friendEvent({
    type: FriendEventType.REQUEST,
    data: { fromUid: '10001', toUid: largeNumericId, src: 0, message: '' },
    threadId: largeNumericId,
    isSelf: true,
  });
  await listener.friendEvent({ type: FriendEventType.ADD, data: largeNumericId, threadId: largeNumericId, isSelf: false });
  await secondDelivered;

  assert.deepEqual(payloads.map((payload) => payload.friend_id).sort(), ['20002', largeNumericId]);
  assert.ok(payloads.every((payload) => new Date(payload.observed_at).toISOString() === payload.observed_at));
  assert.equal(getAllFriends.mock.callCount(), 0);
  assert.equal(fetchMock.mock.callCount(), 2);

  await listener.friendEvent({ type: FriendEventType.ADD, data: 'bad-id', threadId: 'bad-id', isSelf: false });
  await listener.friendEvent({ type: FriendEventType.ADD, data: 20003, threadId: 20003, isSelf: false });
  await listener.friendEvent({ type: FriendEventType.ADD, data: '10001', threadId: '10001', isSelf: false });
  await new Promise(setImmediate);
  assert.equal(fetchMock.mock.callCount(), 2);
});

test('admin adding this account to a group pushes one delta without loading group roster or profile', async (t) => {
  configureTestChatbot(t);
  const ownId = '10001';
  const groupId = '30003';
  const longGroupName = `Nhóm ${'😀'.repeat(300)}`;
  const getAllFriends = t.mock.fn(async () => []);
  let delivered!: () => void;
  const delivery = new Promise<void>((resolve) => { delivered = resolve; });
  const payloads: Record<string, unknown>[] = [];
  const fetchMock = t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    assert.equal(url, 'http://app:8080/api/internal/imports/personal-zalo/roster/group-joined');
    payloads.push(JSON.parse(String(request.body)));
    delivered();
    return new Response(null, { status: 204 });
  });
  const { listener, login } = await connectFixture(t, { ownId, getAllFriends });
  const api = await login.mock.calls[0]!.result;
  const getAllGroups = t.mock.method(api, 'getAllGroups');
  const getGroupInfo = t.mock.method(api, 'getGroupInfo');

  await listener.groupEvent(initializeGroupEvent(ownId, {
    group_id: groupId,
    groupName: longGroupName,
    sourceId: '20002',
    updateMembers: [{ id: ownId, dName: 'Bot', avatar: '', type: 0, avatar_25: '' }],
  }, GroupEventType.JOIN, 'join'));
  await delivery;

  assert.equal(fetchMock.mock.callCount(), 1);
  assert.deepEqual(payloads.map(({ group_id, display_name, account_external_id }) => ({
    group_id, display_name, account_external_id,
  })), [{
    group_id: groupId,
    display_name: Array.from(longGroupName).slice(0, 255).join(''),
    account_external_id: ownId,
  }]);
  assert.equal(Array.from(String(payloads[0]?.display_name)).length, 255);
  assert.equal(getAllFriends.mock.callCount(), 0);
  assert.equal(getAllGroups.mock.callCount(), 0);
  assert.equal(getGroupInfo.mock.callCount(), 0);
});

test('unnamed friend ADD and group JOIN register before a targeted lookup and update the same observation', { timeout: 3_000 }, async (t) => {
  configureTestChatbot(t);
  const ownId = '10001';
  const friendId = '900719925474099312345678';
  const groupId = '30003';
  const { listener, login, store, account } = await connectFixture(t, { ownId });
  await store.recordIncomingMessage(account.id, {
    senderUid: '20002', senderName: 'Người gửi', content: 'Tin nhóm', contentType: 'text', msgId: '31003',
    timestamp: Date.now(), isSelf: false, threadId: groupId, threadType: 'group',
    rawData: {}, sourceContentIsString: true, sourceTimestampIsValid: true,
  });
  assert.equal((await store.getAccount(account.id))?.threads[`group:${groupId}`]?.customerName, 'Nhóm');
  const api = await login.mock.calls[0]!.result;
  const getAllFriends = t.mock.method(api, 'getAllFriends');
  const getAllGroups = t.mock.method(api, 'getAllGroups');
  const membership = new Map<string, Record<string, string>>();
  const updates: Record<string, string>[] = [];
  let startLookup!: () => void;
  const lookupStarted = new Promise<void>((resolve) => { startLookup = resolve; });
  let finishLookup!: () => void;
  const allowLookup = new Promise<void>((resolve) => { finishLookup = resolve; });
  let finishUpdates!: () => void;
  const updated = new Promise<void>((resolve) => { finishUpdates = resolve; });
  const getUserInfo = t.mock.method(api, 'getUserInfo', async (id: string) => {
    assert.equal(id, friendId);
    assert.ok(membership.has(friendId));
    startLookup();
    await allowLookup;
    return { changed_profiles: { [`${id}_0`]: { displayName: ` Bạn Zalo ${id} ` } } };
  });
  const getGroupInfo = t.mock.method(api, 'getGroupInfo', async (ids: string[]) => {
    assert.deepEqual(ids, [groupId]);
    assert.ok(membership.has(groupId));
    return { gridInfoMap: { [groupId]: { name: 'Nhóm Zalo' } } };
  });
  let notifyGroup!: () => void;
  const groupDelivered = new Promise<void>((resolve) => { notifyGroup = resolve; });
  t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    const payload = JSON.parse(String(request.body));
    if (url.endsWith('/display-name')) {
      updates.push(payload);
      const headers = new Headers(request.headers);
      assert.ok(headers.has('X-CQA-Signature'));
      assert.ok(headers.has('X-CQA-Chatbot-Signature'));
      if (updates.length === 2) finishUpdates();
      return new Response(null, { status: 204 });
    }
    assert.ok(url.endsWith('/friend-added') || url.endsWith('/group-joined'));
    assert.equal(payload.display_name, undefined);
    membership.set(payload.friend_id ?? payload.group_id, payload);
    if (payload.group_id) notifyGroup();
    return new Response(null, { status: 204, headers: { 'X-CQA-Zalo-Needs-Display-Name': '1' } });
  });

  await listener.friendEvent({ type: FriendEventType.ADD, data: friendId, threadId: friendId, isSelf: false });
  await lookupStarted;
  await listener.groupEvent({
    type: GroupEventType.JOIN, threadId: groupId, isSelf: false,
    data: { groupId, updateMembers: [{ id: ownId }] },
  });
  await groupDelivered;
  assert.equal(updates.length, 0);
  finishLookup();
  await updated;
  assert.deepEqual(updates.map(({ thread_type, thread_id, display_name, observed_at }) => [
    thread_type, thread_id, display_name, observed_at,
  ]), [
    ['user', friendId, `Bạn Zalo ${friendId}`, membership.get(friendId)?.observed_at],
    ['group', groupId, 'Nhóm Zalo', membership.get(groupId)?.observed_at],
  ]);
  assert.equal(getUserInfo.mock.callCount(), 1);
  assert.equal(getGroupInfo.mock.callCount(), 1);
  assert.equal(getAllFriends.mock.callCount(), 0);
  assert.equal(getAllGroups.mock.callCount(), 0);
});

test('Zalo 429 leaves the ID and pauses name lookups without delaying later ADD events', { timeout: 3_000 }, async (t) => {
  configureTestChatbot(t);
  const { listener, login } = await connectFixture(t, { ownId: '10001' });
  const api = await login.mock.calls[0]!.result;
  const getAllFriends = t.mock.method(api, 'getAllFriends');
  const getAllGroups = t.mock.method(api, 'getAllGroups');
  let rejected!: () => void;
  const lookupRejected = new Promise<void>((resolve) => { rejected = resolve; });
  const getUserInfo = t.mock.method(api, 'getUserInfo', async () => {
    rejected();
    throw new Error('Request failed with status code 429');
  });
  const ids: string[] = [];
  let registered!: () => void;
  const secondRegistered = new Promise<void>((resolve) => { registered = resolve; });
  const fetchMock = t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    assert.ok(url.endsWith('/friend-added'));
    const payload = JSON.parse(String(request.body));
    assert.equal(payload.display_name, undefined);
    ids.push(payload.friend_id);
    if (ids.length === 2) registered();
    return new Response(null, { status: 204, headers: { 'X-CQA-Zalo-Needs-Display-Name': '1' } });
  });
  await listener.friendEvent({ type: FriendEventType.ADD, data: '20002', threadId: '20002', isSelf: false });
  await lookupRejected;
  await listener.friendEvent({ type: FriendEventType.ADD, data: '20003', threadId: '20003', isSelf: true });
  await secondRegistered;
  await new Promise(setImmediate);
  assert.deepEqual(ids, ['20002', '20003']);
  assert.equal(fetchMock.mock.callCount(), 2);
  assert.equal(getUserInfo.mock.callCount(), 1);
  assert.equal(getAllFriends.mock.callCount(), 0);
  assert.equal(getAllGroups.mock.callCount(), 0);
});

test('group JOIN only targets explicit own-account membership and ignores requests or malformed payloads', async (t) => {
  configureTestChatbot(t);
  const ownId = '10001';
  const fetchMock = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }));
  const { listener } = await connectFixture(t, { ownId });

  const addsSomebodyElse = initializeGroupEvent(ownId, {
    groupId: '30003',
    groupName: 'Nhóm mới',
    sourceId: ownId,
    updateMembers: [{ id: '20002', dName: 'Người khác', avatar: '', type: 0, avatar_25: '' }],
  }, GroupEventType.JOIN, 'join');
  assert.equal(addsSomebodyElse.isSelf, true, 'zca-js marks the event self because sourceId is ownId');
  await listener.groupEvent(addsSomebodyElse);
  await listener.groupEvent(initializeGroupEvent(ownId, {
    groupId: '30003', uids: [ownId], totalPending: 1, time: String(Date.now()),
  }, GroupEventType.JOIN_REQUEST, 'join_request'));
  await listener.groupEvent({
    type: GroupEventType.JOIN, threadId: '30003', isSelf: true,
    data: { groupId: '30003', sourceId: ownId },
  });
  await listener.groupEvent({
    type: GroupEventType.JOIN, threadId: 'bad-group', isSelf: true,
    data: { groupId: 'bad-group', updateMembers: [{ id: ownId }] },
  });
  await listener.groupEvent({
    type: GroupEventType.JOIN, threadId: '30003', isSelf: true,
    data: { groupId: '30004', updateMembers: [{ id: ownId }] },
  });
  await listener.groupEvent({
    type: GroupEventType.JOIN, threadId: '30003', isSelf: true,
    data: { groupId: '30003', group_id: '30004', updateMembers: [{ id: ownId }] },
  });
  await new Promise(setImmediate);

  assert.equal(fetchMock.mock.callCount(), 0);
});

test('a new direct text requests one CQA reply and sends it to the same Zalo user', async (t) => {
  t.after(() => {
    delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  });
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = 'http://app:8080';
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = 'chatbot-deployment-secret-32-bytes!';
  let sent!: { text: string; threadId: string; type: number };
  let notifySent!: () => void;
  const sentPromise = new Promise<void>((resolve) => { notifySent = resolve; });
  const sendMessage = async (text: string, threadId: string, type: number) => {
    sent = { text, threadId, type };
    notifySent();
    return {};
  };
  const fetchMock = t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) =>
    deliveryAuthorization(request) ?? directReply({ reply: 'Chào bạn' }));
  const { listener, pool } = await connectFixture(t, { ownId: '10001', sendMessage });
  const incoming = {
    type: 0,
    threadId: '20002',
    isSelf: false,
    data: {
      uidFrom: '20002',
      dName: 'Khách hàng',
      content: 'Cho tôi hỏi sản phẩm',
      msgType: 'webchat',
      msgId: '30003',
      ts: String(Date.now()),
    },
  };

  // The history replay can win the race against the live event on reconnect.
  await listener.oldMessages([incoming]);
  assert.equal(fetchMock.mock.callCount(), 0);
  await listener.message(incoming);
  await sentPromise;
  await listener.message(incoming);

  assert.equal(fetchMock.mock.callCount(), 2);
  assert.deepEqual(sent, { text: 'Chào bạn', threadId: '20002', type: 0 });
  const request = fetchMock.mock.calls[0]?.arguments[1] as RequestInit;
  assert.equal(JSON.parse(String(request.body)).account_external_id, '10001');
  assert.equal(JSON.parse(String(request.body)).thread_id, '20002');
});

test('a new direct photo sends its original URL and caption to CQA', async (t) => {
  configureTestChatbot(t);
  let requestBody: Record<string, unknown> | undefined;
  const fetchMock = t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    requestBody = JSON.parse(String(request.body));
    return new Response(null, { status: 204 });
  });
  const { account, listener, store } = await connectFixture(t, { ownId: '10001' });

  await listener.message({
    type: 0,
    threadId: '20002',
    isSelf: false,
    data: {
      uidFrom: '20002',
      dName: 'Khách hàng',
      content: {
        description: '  kiểm tra phiếu này giúp chị  ',
        href: 'https://photo.zdn.vn/preview.jpg',
        oriUrl: 'https://photo.zdn.vn/original.jpg',
      },
      msgType: 'chat.photo',
      msgId: '32001',
      ts: String(Date.now()),
    },
  });

  assert.equal(fetchMock.mock.callCount(), 1);
  assert.equal(requestBody?.text, 'kiểm tra phiếu này giúp chị');
  assert.deepEqual(requestBody?.image_attachments, [
    { url: 'https://photo.zdn.vn/original.jpg' },
  ]);
  const stored = (await store.getAccount(account.id))?.threads['user:20002']?.messages['32001'];
  assert.deepEqual(JSON.parse(stored?.content ?? ''), {
    description: '  kiểm tra phiếu này giúp chị  ',
    href: 'https://photo.zdn.vn/preview.jpg',
    oriUrl: 'https://photo.zdn.vn/original.jpg',
  });
  assert.deepEqual(stored?.attachments, [
    { type: 'image', url: 'https://photo.zdn.vn/original.jpg' },
  ]);
});

test('a new direct video sends its original clip URL and caption to CQA', async (t) => {
  configureTestChatbot(t);
  let requestBody: Record<string, unknown> | undefined;
  const fetchMock = t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    requestBody = JSON.parse(String(request.body));
    return new Response(null, { status: 204 });
  });
  const { account, listener, store } = await connectFixture(t, { ownId: '10001' });

  await listener.message({
    type: 0,
    threadId: '20002',
    isSelf: false,
    data: {
      uidFrom: '20002',
      dName: 'Khách hàng',
      content: {
        title: '  xem clip kiểm hàng giúp chị  ',
        videoUrl: 'https://video.zdn.vn/original.mp4',
        thumbUrl: 'https://photo.zdn.vn/thumbnail.jpg',
      },
      msgType: 'chat.video.msg',
      msgId: '32002',
      ts: String(Date.now()),
    },
  });

  assert.equal(fetchMock.mock.callCount(), 1);
  assert.equal(requestBody?.text, 'xem clip kiểm hàng giúp chị');
  assert.deepEqual(requestBody?.source_attachments, [{
    message_id: '32002', type: 'video', url: 'https://video.zdn.vn/original.mp4',
  }]);
  assert.equal(requestBody?.image_attachments, undefined);
  const stored = (await store.getAccount(account.id))?.threads['user:20002']?.messages['32002'];
  assert.deepEqual(stored?.attachments, [{
    type: 'video', url: 'https://video.zdn.vn/original.mp4',
  }]);
  assert.doesNotMatch(JSON.stringify(stored?.attachments), /thumbnail/);
});

test('a revoked direct delivery is denied immediately before Zalo send', async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const fetchMock = t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const payload = JSON.parse(String(request.body));
    return payload.delivery_part ? new Response(null, { status: 204 }) : directReply({ reply: 'Không được gửi' });
  });
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });

  await listener.message(directMessage('31001'));

  assert.equal(fetchMock.mock.callCount(), 2);
  assert.equal(sendMessage.mock.callCount(), 0);
});

test('a persistent delivery authorization outage stops after bounded retries', async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  let calls = 0;
  t.mock.method(globalThis, 'fetch', async () =>
    ++calls === 1 ? directReply({ reply: 'Chờ cấp quyền' }) : new Response('unavailable', { status: 503 }));
  const { listener, pool } = await connectFixture(t, { ownId: '10001', sendMessage });

  await listener.message(directMessage('31002'));

  assert.equal(calls, 4);
  assert.equal(sendMessage.mock.callCount(), 0);
  assert.equal((await pool.healthSnapshot()).failedChatbotTurns, 1);
});

test('a turn CQA marks as a passing fault is asked again; a plain 503 is not', async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({ message: { msgId: '7000301' } }));
  let calls = 0;
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    if (url !== 'http://app:8080/api/internal/chatbot/personal-zalo') return directReply({ reply: 'unused' });
    calls++;
    return Response.json({ error: 'group_access_unavailable', retry: true }, { status: 503 });
  });
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });

  await listener.message(directMessage('31004'));
  assert.equal(calls, 3, 'retried up to the bounded attempts');

  calls = 0;
  t.mock.method(globalThis, 'fetch', async () => {
    calls++;
    return new Response('unavailable', { status: 503 });
  });
  await listener.message(directMessage('31005'));
  assert.equal(calls, 1);
  assert.equal(sendMessage.mock.callCount(), 0);
});

test('restored group reply is discarded when current access is denied', { timeout: 3000 }, async (t) => {
  configureTestChatbot(t);
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-recovery-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const first = await store.saveAccount({
    tenantId: 'tenant', channelId: 'first-channel', importEndpoint: 'http://localhost/import',
    importSecret: 'first-secret', accountExternalId: '10001',
  });
  await store.setAccountRuntime(first.id, { sessionData: session, zaloUid: '10001' });
  const oldMessage: IncomingGatewayMessage = {
    senderUid: '20002', senderName: 'Khách', content: 'Tin cũ', contentType: 'text', msgId: '31003',
    timestamp: Date.now() - 10 * 60_000, isSelf: false, threadId: '50005', threadType: 'group',
    rawData: { message_type: 'webchat' }, sourceContentIsString: true, sourceTimestampIsValid: true,
  };
  await store.recordIncomingMessage(first.id, oldMessage, true);
  const turnKey = await store.activateChatbotTurn(first.id, oldMessage);
  assert.ok(turnKey);
  await store.updateChatbotTurn(first.id, turnKey, 'ready', {
    reply: { reply: 'Phản hồi đã tạo', deliveryToken },
  });

  const sendMessage = t.mock.fn(async () => ({}));
  t.mock.method(Zalo.prototype, 'login', async () => ({
    listener: new TestListener(), getOwnId: () => '10001', getUserInfo: async () => ({}),
    getGroupInfo: async () => ({ gridInfoMap: {} }), sendMessage,
  }));
  const access = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }));
  const pool = new ZaloAccountPool(store);
  t.after(async () => {
    await pool.shutdown(1_000);
    await fs.rm(dir, { recursive: true, force: true });
  });
  await pool.bootstrapReconnects();
  for (let i = 0; i < 60 && (await store.getAccount(first.id))?.chatbotTurns?.[turnKey]; i++) {
    await new Promise((resolve) => setTimeout(resolve, 20));
  }
  assert.equal((await store.getAccount(first.id))?.chatbotTurns?.[turnKey], undefined);
  assert.equal(access.mock.callCount(), 1);
  const [url, request] = access.mock.calls[0]!.arguments;
  assert.ok(String(url).endsWith('/thread-access'));
  const body = JSON.parse(String((request as RequestInit).body));
  assert.equal(body.sender_id, oldMessage.senderUid);
  assert.equal(body.message_id, oldMessage.msgId);
  assert.equal(body.delivery_token, deliveryToken);
  assert.equal(body.delivery_digest, createHash('sha256').update('Phản hồi đã tạo').digest('hex'));
  assert.equal(sendMessage.mock.callCount(), 0);
});

test('a delayed ready reply does not block another account reconnect during bootstrap', { timeout: 3000 }, async (t) => {
  configureTestChatbot(t);
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-recovery-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const first = await store.saveAccount({
    tenantId: 'tenant', channelId: 'first-channel', importEndpoint: 'http://localhost/import',
    importSecret: 'first-secret', accountExternalId: '10001',
  });
  const second = await store.saveAccount({
    tenantId: 'tenant', channelId: 'second-channel', importEndpoint: 'http://localhost/import',
    importSecret: 'second-secret', accountExternalId: '10002',
  });
  await store.setAccountRuntime(first.id, { sessionData: session, zaloUid: '10001' });
  await store.setAccountRuntime(second.id, { sessionData: session, zaloUid: '10002' });
  const oldMessage: IncomingGatewayMessage = {
    senderUid: '20002', senderName: 'Khách', content: 'Tin cũ', contentType: 'text', msgId: '31003',
    timestamp: Date.now() - 10 * 60_000, isSelf: false, threadId: '20002', threadType: 'user',
    rawData: { message_type: 'webchat' }, sourceContentIsString: true, sourceTimestampIsValid: true,
  };
  await store.recordIncomingMessage(first.id, oldMessage, true);
  const turnKey = await store.activateChatbotTurn(first.id, oldMessage);
  assert.ok(turnKey);
  await store.updateChatbotTurn(first.id, turnKey, 'ready', {
    reply: { reply: 'Phản hồi đã tạo', deliveryToken },
  });

  const listeners = [new TestListener(), new TestListener()];
  let loginCount = 0;
  t.mock.method(Zalo.prototype, 'login', async () => {
    const index = loginCount++;
    return {
      listener: listeners[index], getOwnId: () => index === 0 ? '10001' : '10002',
      getUserInfo: async () => ({}), getGroupInfo: async () => ({ gridInfoMap: {} }), sendMessage: async () => ({}),
    };
  });
  let releaseAuthorization!: () => void;
  let authorizationStarted!: () => void;
  const started = new Promise<void>((resolve) => { authorizationStarted = resolve; });
  const blocked = new Promise<void>((resolve) => { releaseAuthorization = resolve; });
  t.mock.method(globalThis, 'fetch', async () => {
    authorizationStarted();
    await blocked;
    return Response.json({ allowed: true });
  });
  const pool = new ZaloAccountPool(store);
  t.after(async () => {
    releaseAuthorization();
    await pool.shutdown(1_000);
    await fs.rm(dir, { recursive: true, force: true });
  });

  const boot = pool.bootstrapReconnects();
  await started;
  await Promise.race([
    boot,
    new Promise((_, reject) => setTimeout(() => reject(new Error('bootstrap blocked on chatbot delivery')), 500)),
  ]);
  assert.equal((await store.getAccount(second.id))?.status, 'connected');
  releaseAuthorization();
});

test('old, self, malformed and disabled chatbot turns never send a Zalo reply', async (t) => {
  t.after(() => {
    delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  });
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = 'http://app:8080';
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = 'chatbot-deployment-secret-32-bytes!';
  const sendMessage = t.mock.fn(async () => ({}));
  let notifyRequested!: () => void;
  const requested = new Promise<void>((resolve) => { notifyRequested = resolve; });
  const fetchMock = t.mock.method(globalThis, 'fetch', async () => {
    notifyRequested();
    return new Response(null, { status: 204 });
  });
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });
  const baseMessage = {
    type: 0,
    threadId: '20002',
    isSelf: false,
    data: {
      uidFrom: '20002',
      content: 'Xin chào',
      msgType: 'webchat',
      msgId: '40004',
      ts: String(Date.now()),
    },
  };

  await listener.oldMessages([baseMessage]);
  await listener.message({ ...baseMessage, isSelf: true, data: { ...baseMessage.data, msgId: '40006' } });
  await listener.message({ ...baseMessage, data: { ...baseMessage.data, msgId: '40007' } });
  await listener.message({ ...baseMessage, data: { ...baseMessage.data, msgId: '40008', ts: undefined } });
  await listener.message({ ...baseMessage, data: { ...baseMessage.data, msgId: '40009', ts: `${Date.now()}invalid` } });
  await listener.message({ ...baseMessage, data: { ...baseMessage.data, msgId: '40010', content: { text: 'test' } } });
  await requested;

  assert.equal(fetchMock.mock.callCount(), 1, 'only the eligible live message reaches CQA');
  assert.equal(sendMessage.mock.callCount(), 0, 'CQA 204 never sends to Zalo');
});

function configureTestChatbot(t: TestContext): void {
  const originalURL = process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
  const originalSecret = process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  t.after(() => {
    if (originalURL === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    else process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = originalURL;
    if (originalSecret === undefined) delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
    else process.env.PERSONAL_ZALO_CHATBOT_SECRET = originalSecret;
  });
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = 'http://app:8080';
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = 'chatbot-deployment-secret-32-bytes!';
}

function directMessage(msgId: string, threadId = '20002') {
  return {
    type: 0,
    threadId,
    isSelf: false,
    data: { uidFrom: threadId, content: 'Xin chào', msgType: 'webchat', msgId, ts: String(Date.now()) },
  };
}

function groupMessage(msgId: string, senderId = '20002', threadId = '50005') {
  return {
    type: 1,
    threadId,
    isSelf: false,
    data: { uidFrom: senderId, content: 'bot ơi tư vấn giúp', msgType: 'webchat', msgId, ts: String(Date.now()) },
  };
}

test('a live group recall marks the original and syncs one notice without invoking the bot', async (t) => {
  configureTestChatbot(t);
  const fetchMock = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 200 }));
  const { listener, store, account } = await connectFixture(t);
  const original = groupMessage('731205');
  await listener.oldMessages([original]);
  const event = {
    isGroup: true, threadId: original.threadId, isSelf: false,
    data: {
      ...original.data, msgId: '731206',
      content: { globalMsgId: 731205, cliMsgId: 962501, deleteMsg: 0 },
    },
  };
  await listener.undo(event);
  await listener.undo(event);

  const batch = await store.nextSyncBatch(account.id, 10, 10);
  const group = batch?.conversations[0];
  assert.equal(group?.conversation.thread_type, 'group');
  assert.deepEqual(group?.messages.map(message => message.external_id), ['731205', 'recall:50005:731205']);
  assert.equal(group?.messages[0]?.raw_data?.deleted, true);
  assert.equal(group?.messages[1]?.raw_data?.message_type, 'recall');
  assert.equal(fetchMock.mock.callCount(), 0);
});

test('S062–LS22 replay groups each customer turn and includes the staff updates sent while waiting', async (t) => {
  configureTestChatbot(t);
  const at = (clock: string) => Date.parse(`2026-12-01T${clock}+07:00`);
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: at('15:59:30') });
  const calls: Array<{
    message_id: string; sender_id: string; schema_version: string; text: string;
    internbot_turn_messages?: Array<{ message_id: string; text: string }>;
    recent_messages?: Array<{ message_id: string; sender_id: string; text: string }>;
  }> = [];
  t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    if (!url.endsWith('/api/internal/chatbot/personal-zalo')) return new Response(null, { status: 204 });
    const payload = JSON.parse(String(request.body));
    calls.push(payload);
    if (payload.sender_id === '40004' || payload.internbot_turn_messages) return new Response(null, { status: 204 });
    return Response.json({ internbot_defer: { idle_ms: 20_000, max_wait_ms: 420_000 } }, { status: 202 });
  });
  const { listener, store, account, stateFile } = await connectFixture(t, { ownId: '10001' });
  const advance = (clock: string) => t.mock.timers.tick(at(clock) - Date.now());
  const send = async (clock: string, id: string, sender: string, text: string) => {
    advance(clock);
    const message = groupMessage(id, sender);
    message.data.content = text;
    await listener.message(message);
  };
  const waitFor = async (condition: () => boolean) => {
    // The events run on a fake clock, but the queue still reads and writes a real file.
    const deadline = performance.now() + 3_000;
    while (!condition() && performance.now() < deadline) {
      t.mock.timers.tick(0);
      await new Promise(setImmediate);
    }
    assert.ok(condition(), `expected the collection to reach CQA at ${new Date().toISOString()}, sent: ${JSON.stringify(calls.map((call) => call.message_id))}, queue: ${JSON.stringify((await store.listChatbotTurns(account.id)).map(([, turn]) => [turn.message.msgId, turn.status, turn.internbotCollectUntil]))}`);
  };
  await send('15:59:30', '101', '20002', 'FF805 3 mũ, E31 đen bóng S-M, 1 đôi ADV nâu sz 43, găng Snow Man 2XL lỗi trả hãng');
  await send('15:59:48', '102', '20002', 'Gồm có các sản phẩm này em à @Bbi Mia');
  await send('16:00:26', '103', '30003', 'Kích thước 64,55,51 ạ');
  await send('16:00:36', '104', '30003', 'Em đóng thành 1 kiện to rồi');
  await send('16:00:38', '105', '40004', 'C định gửi bên DVVC nào vậy ạ?');
  await send('16:00:52', '106', '20002', 'Spx ý em');
  await send('16:01:35', '107', '50006', 'SPX không nhận bưu phẩm to');
  advance('16:01:56');
  await waitFor(() => calls.some((call) => call.message_id === '107' && !!call.internbot_turn_messages));
  await send('16:02:07', '108', '40004', 'Xem phí trước để kho xin duyệt xong rồi mình hẵng bấm đặt nha.');
  await send('16:02:29', '109', '40004', 'Nếu k đóng nguyên kiện to được mình đóng mũ từng kiện nhỏ giúp em');

  const reopened = new GatewayStore(stateFile);
  const saved = (await reopened.listChatbotTurns(account.id)).filter(([, turn]) => turn.status === 'collecting');
  assert.deepEqual(saved.map(([, turn]) => turn.internbotTurnMessages?.map((message) => message.msgId)).sort(), [
    ['101', '102', '106'], ['103', '104'],
  ]);
  assert.equal(await reopened.releaseDueInternbotTurns(account.id), new Date(at('16:04:06')).toISOString());
  assert.equal(calls.filter((call) => ['102', '103', '104', '106'].includes(call.message_id)).length, 1);

  advance('16:04:07');
  await waitFor(() => calls.some((call) => call.message_id === '104' && !!call.internbot_turn_messages));
  advance('16:04:23');
  await waitFor(() => calls.some((call) => call.message_id === '106' && !!call.internbot_turn_messages));
  const grouped = calls.find((call) => call.message_id === '106')!;
  assert.equal(grouped.schema_version, 'personal-zalo-internbot-v1');
  assert.equal(grouped.text, 'Spx ý em');
  assert.deepEqual(grouped.internbot_turn_messages?.map((member) => member.message_id), ['101', '102', '106']);
  assert.deepEqual(grouped.recent_messages?.map((member) => member.message_id), ['103', '104', '105', '107', '108', '109']);

  await send('16:05:01', '110', '30003', 'Em xin báo lại tình trạng 4 mũ: 3 FF805 hỏng ron nước, E31 hỏng khóa, ADV đứt dây thít.');
  await send('16:05:17', '111', '30003', 'Tất cả sản phẩm đều mới chưa qua sử dụng ạ');
  await send('16:07:48', '112', '30003', 'Mình check giúp em xem kho bên nào nếu ship không qua thì bên em chủ động chở sang ạ');
  await send('16:08:35', '113', '30003', 'Và 1 đôi Snow Man sz 2XL lỗi trả hãng ạ');
  await send('16:09:37', '114', '40004', 'Anh ơi, check thông tin trước giúp em nha.');
  advance('16:12:02');
  await waitFor(() => calls.some((call) => call.message_id === '113' && !!call.internbot_turn_messages));
  const followup = calls.find((call) => call.message_id === '113')!;
  assert.deepEqual(followup.internbot_turn_messages?.map((member) => member.message_id), ['110', '111', '112', '113']);
  assert.equal(followup.recent_messages?.at(-1)?.message_id, '114');
  assert.equal(calls.filter((call) => !!call.internbot_turn_messages).length, 4);
});

test('Internbot keeps a delayed photo with the same customer’s text after a longer wait decision', async (t) => {
  configureTestChatbot(t);
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: Date.parse('2026-12-02T14:09:00+07:00') });
  const calls: Array<{
    message_id: string;
    turn_messages?: Array<{
      message_id: string;
      text: string;
      image_attachments?: Array<{ url: string }>;
      source_attachments?: Array<{ message_id: string; type: string; url: string; name?: string }>;
    }>;
    image_attachments?: Array<{ url: string }>;
    source_attachments?: Array<{ message_id: string; type: string; url: string; name?: string }>;
  }> = [];
  t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    if (!url.endsWith('/api/internal/chatbot/personal-zalo')) return new Response(null, { status: 204 });
    const payload = JSON.parse(String(request.body));
    calls.push(payload);
    if (payload.turn_messages) return new Response(null, { status: 204 });
    return Response.json({ conversation_defer: {
      mode: 'internbot', idle_ms: 210_000, max_wait_ms: 420_000,
    } }, { status: 202 });
  });
  const { listener, store, account } = await connectFixture(t, { ownId: '10001' });
  const waitFor = async (condition: () => Promise<boolean> | boolean) => {
    const deadline = performance.now() + 3_000;
    while (performance.now() < deadline) {
      if (await condition()) return;
      t.mock.timers.tick(0);
      await new Promise(setImmediate);
    }
    assert.fail('expected the Internbot collection to advance');
  };
  const original = groupMessage('56010');
  const text = 'túi duffal, holldall có sẵn ko ạ';
  original.data.content = text;
  await listener.message(original);
  await waitFor(async () => (await store.listChatbotTurns(account.id)).some(([, turn]) => turn.status === 'collecting'));
  t.mock.timers.tick(60_000);
  const originalURL = 'https://photo.zdn.vn/original.jpg';
  const photo = groupMessage('56011');
  await listener.message({ ...photo, data: { ...photo.data, msgType: 'chat.photo', content: { oriUrl: originalURL } } });
  await waitFor(async () => (await store.listChatbotTurns(account.id)).some(([, turn]) => turn.internbotTurnMessages?.length === 2));
  const fileURL = 'https://file-stal-1.dlfl.vn/don-hang.pdf';
  const file = groupMessage('56012');
  await listener.message({ ...file, data: { ...file.data, msgType: 'chat.file', content: {
    href: fileURL, fileName: 'don-hang.pdf',
  } } });
  await waitFor(async () => (await store.listChatbotTurns(account.id)).some(([, turn]) => turn.internbotTurnMessages?.length === 3));
  assert.equal(calls.length, 1, 'only the initial collection negotiation can precede the combined turn');

  t.mock.timers.tick(210_000);
  await waitFor(() => calls.some((call) => !!call.turn_messages));
  assert.equal(calls.length, 2);
  assert.deepEqual(calls[1].turn_messages?.map(({ message_id, text }) => ({ message_id, text })), [
    { message_id: '56010', text },
    { message_id: '56011', text: '' },
    { message_id: '56012', text: '[Tệp đính kèm: don-hang.pdf]' },
  ]);
  assert.equal(calls[1].image_attachments, undefined);
  assert.deepEqual(calls[1].source_attachments, [{
    message_id: '56012', type: 'file', url: fileURL, name: 'don-hang.pdf',
  }]);
  assert.deepEqual(calls[1].turn_messages?.[1].image_attachments, [{ url: originalURL }]);
  assert.deepEqual(calls[1].turn_messages?.[1].source_attachments, [{
    message_id: '56011', type: 'image', url: originalURL,
  }]);
  assert.deepEqual(calls[1].turn_messages?.[2].source_attachments, calls[1].source_attachments);
});

test('a collected turn survives a gateway restart and omits a recalled member', async (t) => {
  configureTestChatbot(t);
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: new Date() });
  const first = groupMessage('201');
  const calls: Array<{ message_id: string; internbot_turn_messages?: Array<{ message_id: string }> }> = [];
  t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    if (!url.endsWith('/api/internal/chatbot/personal-zalo')) return new Response(null, { status: 204 });
    const payload = JSON.parse(String(request.body));
    calls.push(payload);
    if (payload.internbot_turn_messages) return new Response(null, { status: 204 });
    return Response.json({ internbot_defer: { idle_ms: 210_000, max_wait_ms: 420_000 } }, { status: 202 });
  });
  const { listener, store, account, stateFile, pool } = await connectFixture(t, { ownId: '10001' });
  await listener.message(first);
  t.mock.timers.tick(2_000);
  await listener.message(groupMessage('202'));
  await store.markMessageDeleted(account.id, '202');
  await pool.shutdown(1_000);

  const resumedStore = new GatewayStore(stateFile);
  const resumedPool = new ZaloAccountPool(resumedStore);
  t.after(async () => { await resumedPool.shutdown(1_000); });
  await resumedPool.bootstrapReconnects();
  t.mock.timers.tick(209_999);
  assert.equal(calls.length, 1);
  t.mock.timers.tick(1);
  // The fake clock releases the timer, but recovery still uses real file I/O.
  const deadline = performance.now() + 3_000;
  while (calls.length < 2 && performance.now() < deadline) {
    t.mock.timers.tick(0);
    await new Promise(setImmediate);
  }
  assert.equal(calls.length, 2);
  assert.equal(calls[1]?.message_id, '201');
  assert.deepEqual(calls[1]?.internbot_turn_messages?.map((member) => member.message_id), ['201']);
  await resumedPool.shutdown(1_000);
});

test('Chatbot collects direct fragments and sends a configured command as its own turn', async (t) => {
  configureTestChatbot(t);
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: new Date() });
  const calls: Array<{ text: string; turn_collection_mode?: string; turn_messages?: Array<{ text: string }> }> = [];
  t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    if (!url.endsWith('/api/internal/chatbot/personal-zalo')) return new Response(null, { status: 204 });
    const payload = JSON.parse(String(request.body));
    calls.push(payload);
    if (payload.turn_messages || payload.text === 'dừng tư vấn') return new Response(null, { status: 204 });
    return Response.json({ conversation_defer: {
      mode: 'chatbot', idle_ms: 20_000, max_wait_ms: 420_000, immediate_keywords: ['dừng tư vấn'],
    } }, { status: 202 });
  });
  const { listener } = await connectFixture(t, { ownId: '10001' });
  const send = (id: string, content: string) => {
    const event = directMessage(id);
    event.data.content = content;
    return listener.message(event);
  };
  await send('501', 'Em cần đổi đôi giày');
  t.mock.timers.tick(2_000);
  await send('502', 'Size 43, còn nguyên hộp');
  assert.equal(calls.length, 1);
  await send('503', 'dừng tư vấn');
  assert.deepEqual(calls.find((call) => call.turn_messages)?.turn_messages?.map((member) => member.text), [
    'Em cần đổi đôi giày', 'Size 43, còn nguyên hộp',
  ]);
  assert.equal(calls.find((call) => call.turn_messages)?.turn_collection_mode, 'chatbot');
  assert.ok(calls.some((call) => call.text === 'dừng tư vấn' && !call.turn_messages));
});

test('calling the bot by name ends the wait for staff to go first', async (t) => {
  configureTestChatbot(t);
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: new Date() });
  const calls: Array<{ turn_messages?: Array<{ text: string }> }> = [];
  t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    if (!url.endsWith('/api/internal/chatbot/personal-zalo')) return new Response(null, { status: 204 });
    const payload = JSON.parse(String(request.body));
    calls.push(payload);
    if (payload.turn_messages) return new Response(null, { status: 204 });
    return Response.json({ conversation_defer: {
      mode: 'chatbot', idle_ms: 210_000, max_wait_ms: 420_000, immediate_keywords: ['chào bull'], call_names: ['bull'],
    } }, { status: 202 });
  });
  const { listener } = await connectFixture(t, { ownId: '10001' });
  const send = (id: string, content: string) => {
    const event = directMessage(id);
    event.data.content = content;
    return listener.message(event);
  };
  await send('511', 'Còn size 43 không');
  t.mock.timers.tick(2_000);
  await send('512', 'Màu bullet nha');
  assert.equal(calls.length, 1);
  await send('513', 'Bull ơi trả lời em với');
  for (const deadline = performance.now() + 3_000; calls.length < 2 && performance.now() < deadline;) {
    t.mock.timers.tick(0);
    await new Promise(setImmediate);
  }
  assert.deepEqual(calls.find((call) => call.turn_messages)?.turn_messages?.map((member) => member.text), [
    'Còn size 43 không', 'Màu bullet nha', 'Bull ơi trả lời em với',
  ]);
});

test('where staff go first CQA weighs what they wrote by hand, and no message is dropped here', async (t) => {
  for (const staffFirst of [true, false]) {
    await t.test(staffFirst ? 'where staff go first' : 'elsewhere the turn goes down as before', async (t) => {
      configureTestChatbot(t);
      t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: new Date() });
      const calls: Array<{ schema_version: string; manual_reply_at?: string; turn_messages?: Array<{ text: string }> }> = [];
      let answerByHand = async () => {};
      t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
        if (!url.endsWith('/api/internal/chatbot/personal-zalo')) return new Response(null, { status: 204 });
        calls.push(JSON.parse(String(request.body)));
        if (calls.length > 1) return new Response(null, { status: 204 });
        await answerByHand();
        return Response.json({ conversation_defer: {
          mode: 'chatbot', idle_ms: 20_000, max_wait_ms: 420_000, ...(staffFirst ? { call_names: [] } : {}),
        } }, { status: 202 });
      });
      const { listener } = await connectFixture(t, { ownId: '10001' });
      answerByHand = () => listener.message(selfMessage('7200001', 'Dạ còn ạ'));
      await listener.message(directMessage('521'));
      t.mock.timers.tick(1_000);
      const event = directMessage('522');
      event.data.content = 'Ship về quận 7 nha';
      await listener.message(event);
      // Staff write once more while the turn is being collected.
      if (staffFirst) await listener.message(selfMessage('7200002', 'Dạ được ạ'));
      t.mock.timers.tick(212_000);
      for (const deadline = performance.now() + 3_000; calls.length < 2 && performance.now() < deadline;) {
        t.mock.timers.tick(0);
        await new Promise(setImmediate);
      }
      const last = calls.at(-1)!;
      assert.equal(calls.length, 2);
      assert.equal(last.turn_messages?.at(-1)?.text, 'Ship về quận 7 nha');
      assert.ok(last.manual_reply_at);
      // Elsewhere only an Internbot draft can still come of it.
      assert.equal(last.schema_version, staffFirst ? 'personal-zalo-chatbot-v3' : 'personal-zalo-internbot-v1');
    });
  }
});

test('a message staff wrote after, before CQA saw it, still waits for CQA to weigh it', async (t) => {
  configureTestChatbot(t);
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: new Date() });
  const calls: Array<{ schema_version: string; text: string; manual_reply_at?: string; turn_messages?: unknown[] }> = [];
  let release = () => {};
  const first = new Promise<void>((resolve) => { release = resolve; });
  t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    if (!url.endsWith('/api/internal/chatbot/personal-zalo')) return new Response(null, { status: 204 });
    const payload = JSON.parse(String(request.body));
    calls.push(payload);
    if (calls.length === 1) {
      await first;
      return new Response(null, { status: 204 });
    }
    if (payload.turn_messages) return new Response(null, { status: 204 });
    return Response.json({ conversation_defer: { mode: 'chatbot', idle_ms: 210_000, max_wait_ms: 420_000, call_names: ['bot'] } }, { status: 202 });
  });
  const { listener } = await connectFixture(t, { ownId: '10001' });
  const until = async (count: number) => {
    for (const deadline = performance.now() + 3_000; calls.length < count && performance.now() < deadline;) {
      t.mock.timers.tick(0);
      await new Promise(setImmediate);
    }
    assert.equal(calls.length, count);
  };
  const answering = listener.message(directMessage('541'));
  await until(1);
  const event = directMessage('542');
  event.data.content = 'Nón bị nứt rồi';
  await listener.message(event);
  await listener.message(selfMessage('7400001', 'Dạ còn ạ'));
  release();
  await answering;
  await until(2);
  assert.equal(calls[1]!.schema_version, 'personal-zalo-internbot-v1');
  for (let i = 0; i < 200; i++) await new Promise(setImmediate);
  t.mock.timers.tick(212_000);
  await until(3);
  assert.equal(calls[2]!.schema_version, 'personal-zalo-chatbot-v3');
  assert.equal(calls[2]!.text, 'Nón bị nứt rồi');
  assert.ok(calls[2]!.manual_reply_at);
});

test('a direct text that is too long is a turn of its own and leaves the collected one alone', async (t) => {
  configureTestChatbot(t);
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: new Date() });
  const calls: Array<{ message_id: string; text_too_long?: boolean; turn_messages?: Array<{ message_id: string }> }> = [];
  t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    if (!url.endsWith('/api/internal/chatbot/personal-zalo')) return new Response(null, { status: 204 });
    const payload = JSON.parse(String(request.body));
    calls.push(payload);
    if (payload.turn_messages || payload.text_too_long) return new Response(null, { status: 204 });
    return Response.json({ conversation_defer: {
      mode: 'chatbot', idle_ms: 20_000, max_wait_ms: 420_000, immediate_keywords: ['xong'],
    } }, { status: 202 });
  });
  const { listener } = await connectFixture(t, { ownId: '10001' });
  const send = (id: string, content: string) => {
    const event = directMessage(id);
    event.data.content = content;
    return listener.message(event);
  };
  await send('601', 'Ghi giúp anh quy định đổi trả');
  t.mock.timers.tick(2_000);
  await send('602', 'x'.repeat(2_500));
  assert.deepEqual(calls.map((call) => [call.message_id, Boolean(call.text_too_long), Boolean(call.turn_messages)]), [
    ['601', false, false], ['602', true, false],
  ]);
  await send('603', 'xong');
  assert.deepEqual(calls.find((call) => call.turn_messages)?.turn_messages?.map((member) => member.message_id), ['601']);
});

test('direct order confirmation records successful delivery after the signed send check', async (t) => {
  configureTestChatbot(t);
  const deliveryReceipt = '123e4567-e89b-42d3-a456-426614174000';
  const reply = 'Nhắn XÁC NHẬN để xác nhận.';
  const sent: string[] = [];
  let displayedAt = 0;
  let sendReturnedAt = 0;
  const sendMessage = async (text: string, threadId: string) => {
    assert.equal(threadId, '20002');
    sent.push(text);
    displayedAt = Date.now();
    await new Promise((resolve) => setTimeout(resolve, 10));
    sendReturnedAt = Date.now();
  };
  const acknowledgments: { request_id: string; delivery_sent_at: string }[] = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const body = JSON.parse(String(request.body));
    if (body.delivery_part) {
      assert.equal(body.delivery_token, deliveryToken);
      assert.deepEqual(sent, []);
      return Response.json({ allowed: true });
    }
    if (body.delivery_receipt) {
      assert.deepEqual(sent, [reply]);
      assert.equal(body.delivery_receipt, deliveryReceipt);
      assert.equal(body.thread_id, '20002');
      assert.equal(body.message_id, '41000');
      const sentAt = Date.parse(body.delivery_sent_at);
      assert.ok(sentAt >= Date.parse(body.sent_at) && sentAt <= displayedAt && sentAt < sendReturnedAt);
      acknowledgments.push(body);
      return new Response(null, { status: acknowledgments.length === 1 ? 503 : 204 });
    }
    return directReply({ reply, delivery_receipt: deliveryReceipt });
  });
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });

  await listener.message(directMessage('41000'));

  assert.deepEqual(sent, [reply]);
  assert.equal(acknowledgments.length, 2);
  assert.equal(acknowledgments[0]?.delivery_sent_at, acknowledgments[1]?.delivery_sent_at);
  assert.notEqual(acknowledgments[0]?.request_id, acknowledgments[1]?.request_id);
});

test('a new group text is signed with sender identity and replies to the originating group', async (t) => {
  configureTestChatbot(t);
  const deliveryReceipt = '123e4567-e89b-42d3-a456-426614174000';
  let sent!: { text: string; threadId: string; type: number };
  const sendMessage = async (text: string, threadId: string, type: number) => {
    sent = { text, threadId, type };
  };
  const fetchMock = t.mock.method(globalThis, 'fetch', async (url: string, request: RequestInit) => {
    if (url.endsWith('/thread-access')) return Response.json({ allowed: true });
    const payload = JSON.parse(String(request.body));
    return payload.delivery_receipt
      ? new Response(null, { status: 204 })
      : Response.json({ reply: 'Chào cả nhóm', delivery_token: deliveryToken, delivery_receipt: deliveryReceipt });
  });
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });

  await listener.message(groupMessage('41001'));

  assert.deepEqual(sent, { text: 'Chào cả nhóm', threadId: '50005', type: 1 });
  assert.equal(fetchMock.mock.callCount(), 3);
  const request = fetchMock.mock.calls[0]?.arguments[1] as RequestInit;
  const accessRequest = fetchMock.mock.calls[1]?.arguments[1] as RequestInit;
  const receiptRequest = fetchMock.mock.calls[2]?.arguments[1] as RequestInit;
  const payload = JSON.parse(String(request.body));
  const accessPayload = JSON.parse(String(accessRequest.body));
  const receiptPayload = JSON.parse(String(receiptRequest.body));
  assert.equal(payload.thread_type, 'group');
  assert.equal(payload.thread_id, '50005');
  assert.equal(payload.sender_id, '20002');
  assert.equal(accessPayload.thread_id, payload.thread_id);
  assert.equal(accessPayload.sender_id, payload.sender_id);
  assert.equal(accessPayload.message_id, payload.message_id);
  assert.equal(accessPayload.delivery_token, deliveryToken);
  assert.equal(accessPayload.delivery_part, 'text');
  assert.equal(accessPayload.delivery_digest, createHash('sha256').update(sent.text).digest('hex'));
  assert.equal(accessPayload.sent_at, payload.sent_at);
  assert.equal(receiptPayload.delivery_receipt, deliveryReceipt);
  assert.equal(receiptPayload.text, payload.text);
  assert.equal(receiptPayload.sent_at, payload.sent_at);
  assert.notEqual(receiptPayload.request_id, payload.request_id);
});

test('a live group tag of the connected account reaches CQA without a configured name', async (t) => {
  configureTestChatbot(t);
  const fetchMock = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }));
  const { listener } = await connectFixture(t, { ownId: '10001' });
  const tag = '@Tài khoản hỗ trợ';
  for (const [msgId, question] of [['41004', 'FF399 còn hàng không?'], ['41005', '']]) {
    const message = groupMessage(msgId);
    await listener.message({
      ...message,
      data: {
        ...message.data,
        content: `${tag} ${question}`.trim(),
        mentions: [{ uid: '10001', pos: 0, len: tag.length, type: 0 }],
      },
    });
  }

  assert.equal(fetchMock.mock.callCount(), 2);
  const payloads = fetchMock.mock.calls.map((call) => JSON.parse(String((call.arguments[1] as RequestInit).body)));
  assert.deepEqual(payloads.map((payload) => [payload.bot_mentioned, payload.text.trim()]), [
    [true, 'FF399 còn hàng không?'],
    [true, ''],
  ]);
});

test('a group message is stored with the people it tags, live and from history', async (t) => {
  const { listener, store, account } = await connectFixture(t, { ownId: '10001' });
  const tagged = (msgId: string, content: unknown, mentions: unknown, extra = {}) => {
    const message = groupMessage(msgId);
    return { ...message, data: { ...message.data, content, mentions, ...extra } };
  };
  await listener.message(tagged('42001', 'nhờ @Cao Trinh và @Bbi - Châu xem', [
    { uid: '30002', pos: 18, len: 11, type: 0 }, { uid: '30001', pos: 4, len: 10, type: 0 },
    { uid: '-1', pos: 0, len: 4, type: 1 }, { uid: '30003', pos: 0, len: 3, type: 0 }, { uid: '30004', pos: 90, len: 5, type: 0 }, null,
  ]));
  await listener.oldMessages([
    tagged('42002', '@Cao Trinh', [{ uid: '30001', pos: 0, len: 10, type: 0 }]),
    tagged('42003', { title: '@Cao Trinh đậm', action: 'rtf' }, [{ uid: '30001', pos: 0, len: 10, type: 0 }]),
    tagged('42004', 'không tag ai', undefined),
  ]);
  const stored = Object.values((await store.getAccount(account.id))!.threads)
    .flatMap((thread) => Object.values(thread.messages));
  const mentions = Object.fromEntries(stored.map((message) => [message.externalId, message.rawData.zalo_mentions]));
  const trinh = { user_id: '30001', tag: '@Cao Trinh' };
  assert.deepEqual(mentions, {
    42001: [trinh, { user_id: '30002', tag: '@Bbi - Châu' }], 42002: [trinh], 42003: [trinh], 42004: undefined,
  });
});

test('a failed Zalo group send never acknowledges delivery', async (t) => {
  configureTestChatbot(t);
  const deliveryReceipt = '123e4567-e89b-42d3-a456-426614174000';
  const sendMessage = t.mock.fn(async () => { throw new Error('SDK send failed'); });
  const fetchMock = t.mock.method(globalThis, 'fetch', async (url: string) =>
    url.endsWith('/thread-access')
      ? Response.json({ allowed: true })
      : Response.json({ reply: 'Không gửi được', delivery_token: deliveryToken, delivery_receipt: deliveryReceipt }));
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });

  await listener.message(groupMessage('41002'));

  assert.equal(sendMessage.mock.callCount(), 1);
  assert.equal(fetchMock.mock.callCount(), 2);
});

test('an empty legacy approval does not authorize a signed group reply', async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const fetchMock = t.mock.method(globalThis, 'fetch', async (url: string) =>
    url.endsWith('/thread-access')
      ? new Response(null, { status: 200 })
      : Response.json({ reply: 'Phản hồi', delivery_token: deliveryToken }));
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });
  await listener.message(groupMessage('41004'));
  assert.equal(fetchMock.mock.callCount(), 2);
  assert.equal(sendMessage.mock.callCount(), 0);
});

test('revoking a group after reply generation prevents sending and acknowledging it', async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const fetchMock = t.mock.method(globalThis, 'fetch', async (url: string) =>
    url.endsWith('/thread-access')
      ? new Response(null, { status: 204 })
      : Response.json({ reply: 'Đã tạo phản hồi', delivery_token: deliveryToken, delivery_receipt: '123e4567-e89b-42d3-a456-426614174000' }));
  const { listener, store, account } = await connectFixture(t, { ownId: '10001', sendMessage });
  await listener.message(groupMessage('41003'));
  assert.equal(sendMessage.mock.callCount(), 0);
  assert.equal(fetchMock.mock.callCount(), 2);
  assert.equal((await store.getAccount(account.id))?.chatbotTurns?.['41003'], undefined);
});

test('a manual group reply cancels pending bot replies for every sender in that group', { timeout: 2000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });
  let startedCount = 0;
  let notifyStarted!: () => void;
  let finishRequests!: (response: Response) => void;
  const started = new Promise<void>((resolve) => { notifyStarted = resolve; });
  const pending = new Promise<Response>((resolve) => { finishRequests = resolve; });
  t.mock.method(globalThis, 'fetch', async () => {
    startedCount++;
    if (startedCount === 2) notifyStarted();
    return (await pending).clone();
  });

  const first = listener.message(groupMessage('42001', '20002'));
  const second = listener.message(groupMessage('42002', '20003'));
  await started;
  await listener.message({
    ...groupMessage('42003', '10001'),
    isSelf: true,
    data: { ...groupMessage('42003', '10001').data, content: 'Nhân viên đang hỗ trợ' },
  });
  finishRequests(Response.json({
    reply: 'Tin bot đang chờ',
    delivery_receipt: '123e4567-e89b-42d3-a456-426614174000',
  }));
  await Promise.all([first, second]);

  assert.equal(sendMessage.mock.callCount(), 0);
  assert.equal(startedCount, 2, 'cancelled replies must not create delivery receipts');
});

test('busy group senders keep separate latest-follow-up slots', { timeout: 2000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });
  let finishFirst!: (response: Response) => void;
  let notifyFirst!: () => void;
  const firstStarted = new Promise<void>((resolve) => { notifyFirst = resolve; });
  const firstPending = new Promise<Response>((resolve) => { finishFirst = resolve; });
  const processed: Array<{ messageId: string; senderId: string }> = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const body = JSON.parse(String(request.body));
    processed.push({ messageId: body.message_id, senderId: body.sender_id });
    if (body.message_id === '43001') {
      notifyFirst();
      return firstPending;
    }
    return new Response(null, { status: 204 });
  });

  const first = listener.message(groupMessage('43001', '20002'));
  await firstStarted;
  await listener.message(groupMessage('43002', '20003'));
  await listener.message(groupMessage('43003', '20002'));
  finishFirst(new Response(null, { status: 204 }));
  await first;

  assert.deepEqual(processed, [
    { messageId: '43001', senderId: '20002' },
    { messageId: '43002', senderId: '20003' },
    { messageId: '43003', senderId: '20002' },
  ]);
});

for (const change of ['manual reply', 'socket close', 'credentials rotation'] as const) {
  test(`suppresses in-flight chatbot reply after ${change}`, { timeout: 2000 }, async (t) => {
    configureTestChatbot(t);
    if (change === 'socket close') t.mock.timers.enable({ apis: ['setTimeout'] });
    const sendMessage = t.mock.fn(async () => ({}));
    const { account, listener, store } = await connectFixture(t, { ownId: '10001', sendMessage });
    let requestStarted!: () => void;
    let finishRequest!: (response: Response) => void;
    const started = new Promise<void>((resolve) => { requestStarted = resolve; });
    const pending = new Promise<Response>((resolve) => { finishRequest = resolve; });
    t.mock.method(globalThis, 'fetch', async () => {
      requestStarted();
      return pending;
    });
    const incoming = directMessage('50001');
    const processing = listener.message(incoming);
    await started;

    if (change === 'manual reply') {
      await listener.message({
        ...incoming, isSelf: true, data: { ...incoming.data, msgId: '50002', uidFrom: '10001', content: 'Nhân viên đã trả lời' },
      });
    } else if (change === 'socket close') {
      await listener.close(1008);
    } else {
      await store.saveAccount({
        tenantId: account.tenantId,
        channelId: account.channelId,
        importEndpoint: account.importEndpoint,
        importSecret: 'rotated-import-secret',
      }, account.id);
    }

    finishRequest(directReply({ reply: 'Tin bot đang chờ' }));
    await processing;
    assert.equal(sendMessage.mock.callCount(), 0);
  });
}

test('preserves every follow-up while the conversation is busy', { timeout: 2000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });
  let requestStarted!: () => void;
  let finishRequest!: (response: Response) => void;
  const started = new Promise<void>((resolve) => { requestStarted = resolve; });
  const pending = new Promise<Response>((resolve) => { finishRequest = resolve; });
  const processed: string[] = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    processed.push(JSON.parse(String(request.body)).message_id);
    if (processed.length === 1) {
      requestStarted();
      return pending;
    }
    return new Response(null, { status: 204 });
  });
  const processing = listener.message(directMessage('60001'));
  await started;
  await listener.message(directMessage('60002'));
  await listener.message(directMessage('60003'));
  finishRequest(new Response(null, { status: 204 }));
  await processing;
  assert.deepEqual(processed, ['60001', '60002', '60003']);
  assert.equal(sendMessage.mock.callCount(), 0);
});

test('paces sends across two channel records for the same Zalo account', { timeout: 6500 }, async (t) => {
  configureTestChatbot(t);
  const sendTimes: number[] = [];
  const sendMessage = async () => { sendTimes.push(Date.now()); };
  const { listener, login, pool, store, account } = await connectFixture(t, { ownId: '10001', sendMessage });
  const secondListener = new TestListener();
  login.mock.mockImplementation(async () => ({
    listener: secondListener,
    getOwnId: () => '10001',
    getUserInfo: async () => ({}),
    getGroupInfo: async () => ({}),
    sendMessage,
  }));
  const secondAccount = await store.saveAccount({
    tenantId: account.tenantId, channelId: 'second-channel',
    importEndpoint: account.importEndpoint, importSecret: account.importSecret,
  });
  await pool.reconnect(secondAccount.id, session);
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) =>
    deliveryAuthorization(request) ?? directReply({ reply: 'Chào bạn' }));
  await Promise.all([listener.message(directMessage('70001')), secondListener.message(directMessage('70002', '20003'))]);
  assert.equal(sendTimes.length, 2);
  assert.ok(sendTimes[1]! - sendTimes[0]! >= 3000);
});

test('bot suppresses an inbound echo after the original turn has finished', { timeout: 2000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });
  const fetchMock = t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) =>
    deliveryAuthorization(request) ?? directReply({ reply: 'Phản hồi của bot' }));
  await listener.message(directMessage('80001'));
  const echo = directMessage('80002');
  await listener.message({ ...echo, data: { ...echo.data, content: ' Phản hồi của bot ' } });
  assert.equal(fetchMock.mock.callCount(), 2);
  assert.equal(sendMessage.mock.callCount(), 1);
});

test('a flood cancels a pending reply and the gateway still stores all inbound messages', { timeout: 4000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const { account, listener, store } = await connectFixture(t, { ownId: '10001', sendMessage });
  let notifyStarted!: () => void;
  let finishRequest!: (response: Response) => void;
  const started = new Promise<void>((resolve) => { notifyStarted = resolve; });
  const pending = new Promise<Response>((resolve) => { finishRequest = resolve; });
  const fetchMock = t.mock.method(globalThis, 'fetch', async () => {
    notifyStarted();
    return pending;
  });
  const first = listener.message(directMessage('90001'));
  await started;
  for (let n = 2; n <= 7; n++) await listener.message(directMessage(String(90000 + n)));
  finishRequest(directReply({ reply: 'Phản hồi đang chờ' }));
  await first;
  assert.equal(fetchMock.mock.callCount(), 1);
  assert.equal(sendMessage.mock.callCount(), 0);
  assert.equal((await store.getAccount(account.id))?.threads['user:20002']?.messageOrder.length, 7);
});

const knowledgeImageBase64 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jHioAAAAASUVORK5CYII=';
const knowledgeImage = {
  filename: 'kb-image.png', media_type: 'image/png', width: 1, height: 1, data_base64: knowledgeImageBase64,
};
const secondImageToken = 'second-delivery-token-at-least-16';
const secondKnowledgeImage = {
  ...knowledgeImage, filename: 'product-side.png', delivery_token: secondImageToken,
};

function selfMessage(msgId: string, content: unknown, msgType = 'webchat') {
  const incoming = directMessage(msgId);
  return { ...incoming, isSelf: true, data: { ...incoming.data, uidFrom: '10001', content, msgType } };
}

test('sends text then one photo and ignores both early and delayed bot echoes', { timeout: 9000 }, async (t) => {
  configureTestChatbot(t);
  const messages: unknown[] = [];
  let listener!: TestListener;
  const sendMessage = async (message: unknown, threadId: string, type: number) => {
    assert.equal(threadId, '20002');
    assert.equal(type, 0);
    messages.push(message);
    if (messages.length === 1) {
      await listener.message(selfMessage('80002', message));
      return { message: { msgId: 80002 }, attachment: [] };
    }
    if (messages.length === 2) {
      return { message: null, attachment: [{ msgId: 80003 }] };
    }
    return { message: { msgId: 80005 }, attachment: [] };
  };
  ({ listener } = await connectFixture(t, { ownId: '10001', sendMessage }));
  let turns = 0;
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const authorization = deliveryAuthorization(request);
    if (authorization) return authorization;
    if (++turns === 1) return directReply({ reply: 'Hướng dẫn', images: [knowledgeImage] });
    await listener.message(selfMessage('80003', { description: '', href: 'attachment' }, 'chat.photo'));
    return directReply({ reply: 'Tin tiếp theo' });
  });

  await listener.message(directMessage('80001'));
  await listener.message(directMessage('80004'));
  const data = Buffer.from(knowledgeImageBase64, 'base64');
  assert.deepEqual(messages, [
    'Hướng dẫn',
    { msg: '', attachments: [{ filename: 'kb-image.png', data, metadata: { totalSize: data.length, width: 1, height: 1 } }] },
    'Tin tiếp theo',
  ]);
});

test('sends every selected product photo in order with its own delivery authorization', { timeout: 9000 }, async (t) => {
  configureTestChatbot(t);
  const messages: unknown[] = [];
  const authorizedTokens: string[] = [];
  const sendMessage = async (message: unknown) => {
    messages.push(message);
    return typeof message === 'string'
      ? { message: { msgId: 81002 }, attachment: [] }
      : { message: null, attachment: [{ msgId: 81003 + messages.length }] };
  };
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage });
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const payload = JSON.parse(String(request.body));
    if (payload.delivery_part) {
      authorizedTokens.push(payload.delivery_token);
      return Response.json({ allowed: true });
    }
    return directReply({ reply: 'Giày LS2 Goby Man', images: [knowledgeImage, secondKnowledgeImage] });
  });

  await listener.message(directMessage('81001'));

  const data = Buffer.from(knowledgeImageBase64, 'base64');
  assert.deepEqual(messages, [
    'Giày LS2 Goby Man',
    { msg: '', attachments: [{ filename: 'kb-image.png', data, metadata: { totalSize: data.length, width: 1, height: 1 } }] },
    { msg: '', attachments: [{ filename: 'product-side.png', data, metadata: { totalSize: data.length, width: 1, height: 1 } }] },
  ]);
  assert.deepEqual(authorizedTokens, [deliveryToken, deliveryToken, secondImageToken]);
});

test('sends the SePay report to the original direct chat without persisting its image bytes', { timeout: 9000 }, async (t) => {
  configureTestChatbot(t);
  const report = { ...knowledgeImage, filename: 'bao-cao-sepay.png', delivery_token: secondImageToken, ephemeral: true };
  const data = Buffer.from(report.data_base64, 'base64');
  const messages: unknown[] = [];
  const authorized: string[] = [];
  const messageID = '83001';
  const turnKey = `user:20002:20002:${messageID}`;
  const { account, listener, store } = await connectFixture(t, { ownId: '10001',
    sendMessage: async (outbound: unknown, threadId: string, type: number) => {
      assert.equal(threadId, '20002');
      assert.equal(type, 0);
      messages.push(outbound);
      return typeof outbound === 'string' ? { message: { msgId: 83002 }, attachment: [] }
        : { message: null, attachment: [{ msgId: 83003 }] };
    },
  });
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const payload = JSON.parse(String(request.body));
    if (!payload.delivery_part) {
      assert.equal(payload.ephemeral_images, true);
      return directReply({ reply: 'Báo cáo SePay', images: [report] });
    }
    const stored = (await store.getAccount(account.id))?.chatbotTurns?.[turnKey];
    assert.equal(stored?.reply?.reply, 'Báo cáo SePay');
    assert.equal(stored?.reply?.images, undefined);
    if (payload.delivery_part === 'image') {
      assert.equal(payload.delivery_digest, createHash('sha256').update(data).digest('hex'));
    }
    authorized.push(payload.delivery_token);
    return Response.json({ allowed: true });
  });

  await listener.message(directMessage(messageID));

  assert.deepEqual(authorized, [deliveryToken, secondImageToken]);
  assert.deepEqual(messages, [
    'Báo cáo SePay',
    { msg: 'Báo cáo dòng tiền SePay', attachments: [{ filename: report.filename, data, metadata: { totalSize: data.length, width: 1, height: 1 } }] },
  ]);
  const stored = (await store.getAccount(account.id))?.chatbotTurns?.[turnKey];
  assert.equal(stored?.reply?.images, undefined);
});

test('skips a denied product photo and still sends a later authorized photo', { timeout: 9000 }, async (t) => {
  configureTestChatbot(t);
  const deniedToken = 'denied-delivery-token-at-least-16';
  const messages: unknown[] = [];
  const authorizedTokens: string[] = [];
  const { listener } = await connectFixture(t, { ownId: '10001', sendMessage: async (outbound: unknown) => {
    messages.push(outbound);
    return typeof outbound === 'string'
      ? { message: { msgId: 82002 }, attachment: [] }
      : { message: null, attachment: [{ msgId: 82003 + messages.length }] };
  } });
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const payload = JSON.parse(String(request.body));
    if (payload.delivery_part) {
      authorizedTokens.push(payload.delivery_token);
      return Response.json({ allowed: payload.delivery_token !== deniedToken });
    }
    return directReply({ reply: 'Giày LS2 Goby Man', images: [
      { ...knowledgeImage, delivery_token: deniedToken },
      secondKnowledgeImage,
    ] });
  });

  await listener.message(directMessage('82001'));

  const data = Buffer.from(knowledgeImageBase64, 'base64');
  assert.deepEqual(messages, [
    'Giày LS2 Goby Man',
    { msg: '', attachments: [{ filename: 'product-side.png', data, metadata: { totalSize: data.length, width: 1, height: 1 } }] },
  ]);
  assert.deepEqual(authorizedTokens, [deliveryToken, deniedToken, secondImageToken]);
});

test('a manual photo during bot upload wins even when both images have empty captions', { timeout: 6000 }, async (t) => {
  configureTestChatbot(t);
  let listener!: TestListener;
  const sendMessage = t.mock.fn(async (message: unknown) => {
    if (typeof message === 'string') return { message: { msgId: 90002 }, attachment: [] };
    await listener.message(directMessage('90003'));
    await listener.message(selfMessage('90004', { description: '', href: 'manual' }, 'chat.photo'));
    await listener.message(selfMessage('90005', { description: '', href: 'bot' }, 'chat.photo'));
    return { message: null, attachment: [{ msgId: 90005 }] };
  });
  ({ listener } = await connectFixture(t, { ownId: '10001', sendMessage }));
  const fetch = t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const body = JSON.parse(String(request.body));
    if (body.schema_version === 'personal-zalo-internbot-v1') return new Response(null, { status: 400 });
    return deliveryAuthorization(request) ?? directReply({ reply: 'Hướng dẫn', images: [knowledgeImage] });
  });

  await listener.message(directMessage('90001'));
  assert.equal(sendMessage.mock.callCount(), 2);
  const schemas = fetch.mock.calls.map((call) => JSON.parse(String(call.arguments[1]?.body)).schema_version);
  assert.deepEqual(schemas, [
    'personal-zalo-chatbot-v3', 'personal-zalo-chatbot-v3', 'personal-zalo-chatbot-v3', 'personal-zalo-internbot-v1',
  ], 'the queued turn can be observed by Internbot but cannot trigger a legacy chatbot reply');
});

test('a manual photo before attachment delivery suppresses the bot photo', { timeout: 5000 }, async (t) => {
  configureTestChatbot(t);
  let listener!: TestListener;
  const sendMessage = t.mock.fn(async () => {
    await listener.message(selfMessage('91002', { description: '', href: 'manual' }, 'chat.photo'));
    return { message: { msgId: 91003 }, attachment: [] };
  });
  ({ listener } = await connectFixture(t, { ownId: '10001', sendMessage }));
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) =>
    deliveryAuthorization(request) ?? directReply({ reply: 'Hướng dẫn', images: [knowledgeImage] }));

  await listener.message(directMessage('91001'));
  assert.equal(sendMessage.mock.callCount(), 1);
});

test('a fourth direct conversation waits durably for a free chatbot slot', { timeout: 3000 }, async (t) => {
  configureTestChatbot(t);
  const { listener } = await connectFixture(t, { ownId: '10001' });
  let release!: () => void;
  const blocked = new Promise<void>((resolve) => { release = resolve; });
  let started = 0;
  let fourthStarted!: () => void;
  const fourth = new Promise<void>((resolve) => { fourthStarted = resolve; });
  const fetch = t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) => {
    const id = JSON.parse(String(request.body)).message_id;
    started++;
    if (id === '92004') fourthStarted();
    else await blocked;
    return new Response(null, { status: 204 });
  });

  const active = ['92001', '92002', '92003'].map((id, index) =>
    listener.message(directMessage(id, String(21001 + index))));
  while (started < 3) await new Promise((resolve) => setTimeout(resolve, 1));
  await listener.message(directMessage('92004', '21004'));
  assert.equal(fetch.mock.callCount(), 3);
  release();
  await fourth;
  await Promise.all(active);
  assert.equal(fetch.mock.callCount(), 4);
});

test('an ambiguous CQA response is retained for operator attention without a Zalo retry', async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  t.mock.method(globalThis, 'fetch', async () => new Response('failed', { status: 500 }));
  const { listener, pool } = await connectFixture(t, { ownId: '10001', sendMessage });

  await listener.message(directMessage('93001'));

  assert.equal(sendMessage.mock.callCount(), 0);
  assert.equal((await pool.healthSnapshot()).unknownChatbotTurns, 1);
});

test('a disconnect before a queued image never replays the already sent text', { timeout: 5000 }, async (t) => {
  configureTestChatbot(t);
  let textSent!: () => void;
  const sent = new Promise<void>((resolve) => { textSent = resolve; });
  const sendMessage = t.mock.fn(async (outbound: unknown) => {
    if (typeof outbound === 'string') textSent();
    return typeof outbound === 'string' ? { message: { msgId: 94002 }, attachment: [] } : {};
  });
  const { account: connectedAccount, listener, pool, store } = await connectFixture(t, { ownId: '10001', sendMessage });
  t.mock.method(globalThis, 'fetch', async (_url: string, request: RequestInit) =>
    deliveryAuthorization(request) ?? directReply({ reply: 'Một lần', images: [knowledgeImage] }));

  const processing = listener.message(directMessage('94001'));
  await sent;
  await listener.close(1008);
  await processing;

  assert.equal(sendMessage.mock.callCount(), 1);
  assert.equal((await pool.healthSnapshot()).failedChatbotTurns, 1);
  const retained = (await store.listChatbotTurns(connectedAccount.id))[0]?.[1];
  assert.equal(retained?.reply?.reply, 'Một lần');
  assert.equal(retained?.reply?.images, undefined);
});

const internbotGroup = '80008';
const internbotText = 'Internbot · Phản hồi đề xuất';

function internbotReply(groupId = internbotGroup, images?: unknown[]): Response {
  return Response.json({ internbot_delivery: { group_id: groupId, text: internbotText, token: deliveryToken, images } });
}

test('an Internbot draft from a direct chat sends text and authorized images only to the supervisor group',
  { timeout: 6000 }, async (t) => {
    configureTestChatbot(t);
    const imageToken = 'image-delivery-token-at-least-16';
    const sendMessage = t.mock.fn(async (_outbound: unknown, _threadId: string, _type: number) => ({}));
    const { listener } = await connectFixture(t, { ownId: '10001', groupIds: [internbotGroup], sendMessage });
    const authorizations: Array<{ part: string; digest: string; token: string }> = [];
    t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
      const payload = JSON.parse(String(init.body));
      assert.equal(payload.thread_id, '20002');
      if (url.endsWith('/internbot/delivery')) {
        assert.equal(payload.supervisor_group_id, internbotGroup);
        authorizations.push({ part: payload.delivery_part, digest: payload.delivery_digest, token: payload.delivery_token });
        return new Response(null, { status: 200 });
      }
      assert.equal(url.endsWith('/personal-zalo'), true);
      assert.equal(payload.supports_internbot, true);
      return internbotReply(internbotGroup, [{ ...knowledgeImage, delivery_token: imageToken }]);
    });

    await listener.message(directMessage('95001'));

    assert.deepEqual(sendMessage.mock.calls.map(({ arguments: [, threadId, type] }) => [threadId, type]),
      [[internbotGroup, 1], [internbotGroup, 1]]);
    assert.deepEqual(authorizations, [
      { part: 'text', digest: createHash('sha256').update(internbotText).digest('hex'), token: deliveryToken },
      { part: 'image', digest: createHash('sha256').update(Buffer.from(knowledgeImageBase64, 'base64')).digest('hex'), token: imageToken },
    ]);
  });

test('a manual response in a customer group does not suppress its pending Internbot draft', async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async (_outbound: unknown, _threadId: string, _type: number) => ({}));
  const { listener } = await connectFixture(t, { ownId: '10001', groupIds: [internbotGroup], sendMessage });
  let started!: () => void;
  const requestStarted = new Promise<void>((resolve) => { started = resolve; });
  let release!: () => void;
  const releaseRequest = new Promise<void>((resolve) => { release = resolve; });
  const turnSchemas: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body));
    if (url.endsWith('/internbot/delivery')) return new Response(null, { status: 200 });
    assert.equal(url.endsWith('/personal-zalo'), true);
    turnSchemas.push(body.schema_version);
    if (body.message_id === '95101') {
      started();
      await releaseRequest;
      return internbotReply();
    }
    return new Response(null, { status: 204 });
  });

  const first = listener.message(groupMessage('95101'));
  await requestStarted;
  await listener.message(groupMessage('95102'));
  await listener.message({ ...groupMessage('95103', '10001'), isSelf: true });
  release();
  await first;

  assert.deepEqual(turnSchemas, ['personal-zalo-chatbot-v2', 'personal-zalo-internbot-v1']);
  assert.deepEqual(sendMessage.mock.calls.map((call) => call.arguments), [[internbotText, internbotGroup, 1]]);
});

test('Internbot stops delivery when the supervisor group is no longer present, is the source, or CQA denies sending', async (t) => {
  configureTestChatbot(t);
  const groupIds = [internbotGroup];
  const sendMessage = t.mock.fn(async () => ({}));
  const { listener } = await connectFixture(t, { ownId: '10001', groupIds, sendMessage });
  let approvals = 0;
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    if (url.endsWith('/internbot/delivery')) {
      approvals++;
      return new Response(null, { status: 204 });
    }
    const body = JSON.parse(String(init.body));
    return internbotReply(body.message_id === '95202' ? body.thread_id : internbotGroup);
  });

  await listener.message(groupMessage('95201'));
  await listener.message(groupMessage('95202'));
  groupIds.length = 0;
  await listener.message(groupMessage('95203'));

  assert.equal(approvals, 1);
  assert.equal(sendMessage.mock.callCount(), 0);
});

test('Internbot order drafts and results go to the supervisor and legacy source routing is rejected', async (t) => {
  configureTestChatbot(t);
  const sourceGroup = '50005';
  const confirmation = 'Giả lập sửa đơn ĐH0123';
  const outcome = 'Đã chuẩn bị thao tác giả lập. Cloudify chưa thay đổi.';
  const sendMessage = t.mock.fn(async (_outbound: unknown, _threadId: string, _type: number) => ({}));
  const { listener } = await connectFixture(t, { ownId: '10001', groupIds: [sourceGroup, internbotGroup], sendMessage });
  const checked: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    const body = JSON.parse(String(init.body));
    if (url.endsWith('/internbot/delivery')) {
      assert.equal(body.supervisor_group_id, internbotGroup);
      assert.equal(body.delivery_part, 'text');
      const expected = body.message_id === '95601' ? confirmation : outcome;
      assert.equal(body.delivery_digest, createHash('sha256').update(expected).digest('hex'));
      checked.push(body.message_id);
      return new Response(null, { status: 200 });
    }
    if (body.message_id === '95603') {
      return Response.json({ internbot_delivery: { group_id: sourceGroup, source_order: true, text: confirmation, token: deliveryToken } });
    }
    return Response.json({
      internbot_delivery: { group_id: internbotGroup, text: body.message_id === '95601' ? confirmation : outcome, token: deliveryToken },
    });
  });
  await listener.message(groupMessage('95601'));
  await listener.message(groupMessage('95602'));
  await listener.message(groupMessage('95603'));
  assert.deepEqual(checked, ['95601', '95602']);
  assert.deepEqual(sendMessage.mock.calls.map((call) => call.arguments),
    [[confirmation, internbotGroup, 1], [outcome, internbotGroup, 1]]);
});

test('a confirmed Internbot work send retries only its receipt after restart', { timeout: 10000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async (_part: unknown) => ({}));
  const { account, stateFile, listener, pool, store } = await connectFixture(t, {
    ownId: '10001', groupIds: [internbotGroup], sendMessage,
  });
  let receiptAvailable = false;
  let receiptConfirmed = false;
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    if (!url.endsWith('/internbot/delivery')) {
      return Response.json({ internbot_delivery: {
        group_id: internbotGroup, text: internbotText, token: deliveryToken, work_event_receipt: true,
        images: [{ ...knowledgeImage, delivery_token: 'work-image-token-12345' }],
      } });
    }
    const payload = JSON.parse(String(init.body));
    if (!payload.confirm_work_events) return new Response(null, { status: 200 });
    assert.equal(payload.delivery_digest, createHash('sha256').update(internbotText).digest('hex'));
    if (!receiptAvailable) return new Response(null, { status: 503 });
    receiptConfirmed = true;
    return new Response(null, { status: 200 });
  });

  await listener.message(directMessage('95300'));
  assert.equal(sendMessage.mock.callCount(), 2);
  assert.equal(typeof sendMessage.mock.calls[1]?.arguments[0], 'object');
  const [[, pending]] = await store.listChatbotTurns(account.id);
  assert.equal(pending.status, 'internbot_receipt');
  await pool.shutdown(1000);

  receiptAvailable = true;
  const restartedStore = new GatewayStore(stateFile);
  await restartedStore.init();
  const restartedPool = new ZaloAccountPool(restartedStore);
  t.after(() => restartedPool.shutdown(1000));
  await restartedPool.bootstrapReconnects();
  for (let attempt = 0; attempt < 100 && (await restartedStore.listChatbotTurns(account.id)).length; attempt++) {
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  assert.equal(receiptConfirmed, true);
  assert.equal(sendMessage.mock.callCount(), 2);
  assert.equal((await restartedStore.listChatbotTurns(account.id)).length, 0);
});

test('Internbot refreshes a stale event bundle without sending the already reported work', async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async (_text: string, _threadId: string, _type: number) => ({}));
  const { listener } = await connectFixture(t, { ownId: '10001', groupIds: [internbotGroup], sendMessage });
  let drafts = 0;
  const remaining = 'Cập nhật việc #T222 — Ảnh mới';
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    if (url.endsWith('/internbot/delivery')) {
      const payload = JSON.parse(String(init.body));
      return new Response(null, { status: payload.delivery_token === deliveryToken && !payload.confirm_work_events ? 409 : 200 });
    }
    drafts++;
    return Response.json({ internbot_delivery: {
      group_id: internbotGroup, text: drafts === 1 ? 'Cập nhật #T111 và #T222' : remaining,
      token: drafts === 1 ? deliveryToken : 'work-delivery-token-remaining-222', work_event_receipt: true,
    } });
  });

  await listener.message(directMessage('95302'));
  assert.equal(drafts, 2);
  assert.deepEqual(sendMessage.mock.calls.map(({ arguments: args }) => args), [[remaining, internbotGroup, 1]]);
});

test('an ambiguous Internbot Zalo send is retained separately from legacy drafts and is never replayed', async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => { throw new Error('transport ended during delivery'); });
  const { account, listener, store } = await connectFixture(t, { ownId: '10001', groupIds: [internbotGroup], sendMessage });
  t.mock.method(globalThis, 'fetch', async (url: string) => url.endsWith('/internbot/delivery') ?
    new Response(null, { status: 200 }) : internbotReply());

  const message = groupMessage('95301');
  await listener.message(message);
  await listener.message(message);

  const [[, retained]] = await store.listChatbotTurns(account.id);
  assert.equal(sendMessage.mock.callCount(), 1);
  assert.equal(retained.status, 'unknown');
  assert.equal(retained.reply, undefined);
  assert.equal(retained.internbotReply?.groupId, internbotGroup);
});

test('a session-close notice goes to the chat and its echo is not a manual reply', { timeout: 10_000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async (_text: string, _threadId: string, _type: number) => ({ message: { msgId: '7000001' } }));
  const { account, listener, pool } = await connectFixture(t, { ownId: '10001', sendMessage });
  const idleSince = Date.now() - 1_000;

  assert.equal(await pool.sendSessionNotice(account.id, { threadType: 'user', threadId: '20002', text: 'Hẹn gặp lại', idleSince }), 'sent');
  assert.deepEqual(sendMessage.mock.calls[0]?.arguments, ['Hẹn gặp lại', '20002', 0]);
  // The echo arrives with a different id than the receipt (as when it beats sendMessage).
  await listener.message({
    ...directMessage('7000002'), isSelf: true,
    data: { ...directMessage('7000002').data, uidFrom: '10001', content: 'Hẹn gặp lại' },
  });
  assert.equal(await pool.sendSessionNotice(account.id, { threadType: 'user', threadId: '20002', text: 'Lần hai', idleSince }), 'sent');

  assert.equal(await pool.sendSessionNotice(account.id, { threadType: 'group', threadId: '50005', text: 'Nhóm', idleSince }), 'sent');
  assert.deepEqual(sendMessage.mock.calls[2]?.arguments, ['Nhóm', '50005', 1]);
});

test('a delayed notice asks CQA again after the rate limiter wait, right before the send', { timeout: 15_000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async (_text: string, _threadId: string, _type: number) => ({ message: { msgId: '7000101' } }));
  const { account, pool } = await connectFixture(t, { ownId: '10001', sendMessage });
  const recheckToken = 'signed-notice-recheck-token-0001';
  const digest = (text: string) => createHash('sha256').update(text, 'utf8').digest('hex');
  let verdict: 'allow' | 'deny' | 'error' = 'allow';
  const checks: Record<string, unknown>[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.equal(url, 'http://app:8080/api/internal/chatbot/personal-zalo/session-notice');
    checks.push(JSON.parse(String(init.body)));
    if (verdict === 'error') return new Response(null, { status: 401 });
    return verdict === 'allow' ? Response.json({ allowed: true }) : new Response(null, { status: 204 });
  });

  assert.equal(await pool.sendSessionNotice(account.id, {
    threadType: 'group', threadId: '50005', text: 'Nhân viên sẽ trả lời', recheck: { token: recheckToken, textDigest: digest('Nhân viên sẽ trả lời') },
  }), 'sent');
  assert.equal(checks.length, 1);
  assert.equal(checks[0].notice_token, recheckToken);
  assert.equal(checks[0].thread_type, 'group');
  assert.equal(checks[0].thread_id, '50005');
  assert.equal(checks[0].text_digest, digest('Nhân viên sẽ trả lời'));

  // The second notice waits for the send interval; the group's access
  // changes in CQA meanwhile, and the check made after the wait sees it.
  const waiting = pool.sendSessionNotice(account.id, {
    threadType: 'group', threadId: '50005', text: 'Nhân viên sẽ trả lời', recheck: { token: recheckToken, textDigest: digest('Nhân viên sẽ trả lời') },
  });
  await new Promise((resolve) => setTimeout(resolve, 1_000));
  assert.equal(checks.length, 1, 'no check before the limiter wait ends');
  verdict = 'deny';
  assert.equal(await waiting, 'skipped_access');
  assert.equal(checks.length, 2);

  // A check that cannot run (CQA down, auth failure, missing route) is not
  // a "no": nothing is sent and CQA retries the notice. One attempt each.
  verdict = 'error';
  assert.equal(await pool.sendSessionNotice(account.id, {
    threadType: 'user', threadId: '20002', text: 'Hẹn gặp lại', recheck: { token: recheckToken, textDigest: digest('Hẹn gặp lại') },
  }), 'check_unavailable');
  assert.equal(checks.length, 3);
  assert.equal(sendMessage.mock.callCount(), 1);
});

test('a delayed notice is not sent once CQA stopped waiting, nor on a malformed yes', { timeout: 15_000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({ message: { msgId: '7000201' } }));
  const { account, pool } = await connectFixture(t, { ownId: '10001', sendMessage });
  const digest = createHash('sha256').update('Nhân viên sẽ trả lời', 'utf8').digest('hex');
  const recheck = { token: 'signed-notice-recheck-token-0002', textDigest: digest };
  let checks = 0;
  t.mock.method(globalThis, 'fetch', async () => {
    checks++;
    return checks === 1 ? Response.json({ allowed: true }) : new Response('{"allowed":', { status: 200 });
  });
  const input = { threadType: 'group' as const, threadId: '50005', text: 'Nhân viên sẽ trả lời', recheck };
  assert.equal(await pool.sendSessionNotice(account.id, input), 'sent');

  // The next notice waits in the limiter; CQA's request closes meanwhile.
  let closed = false;
  const waiting = pool.sendSessionNotice(account.id, input, () => closed);
  closed = true;
  assert.equal(await waiting, 'unavailable');
  assert.equal(checks, 1, 'a notice CQA no longer waits for is not checked or sent');

  assert.equal(await pool.sendSessionNotice(account.id, input), 'check_unavailable');
  assert.equal(sendMessage.mock.callCount(), 1);
});

test('a session-close notice is skipped after a manual reply or while the chat is busy', { timeout: 5_000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const { account, listener, pool, store } = await connectFixture(t, { ownId: '10001', sendMessage });
  const idleSince = Date.now() - 1_000;
  await listener.message({
    ...directMessage('7100001'), isSelf: true,
    data: { ...directMessage('7100001').data, uidFrom: '10001', content: 'Nhân viên trả lời tay' },
  });
  assert.equal(await pool.sendSessionNotice(account.id, { threadType: 'user', threadId: '20002', text: 'Hẹn gặp lại', idleSince }), 'skipped_manual');
  assert.equal(await pool.sendSessionNotice(account.id, { threadType: 'user', threadId: '20002', text: 'Hẹn gặp lại', idleSince: Date.now() + 1 }), 'sent');

  // The durable guard is also consulted when this process has no in-memory
  // activity for the thread (as after a gateway restart).
  await store.noteManualChatbotReply(account.id, 'group', '50005');
  assert.equal(await pool.sendSessionNotice(account.id, {
    threadType: 'group', threadId: '50005', text: 'Hẹn gặp lại', idleSince,
  }), 'skipped_manual');

  let requestStarted!: () => void;
  let finishRequest!: (response: Response) => void;
  const started = new Promise<void>((resolve) => { requestStarted = resolve; });
  const pending = new Promise<Response>((resolve) => { finishRequest = resolve; });
  t.mock.method(globalThis, 'fetch', async () => {
    requestStarted();
    return pending;
  });
  const processing = listener.message(directMessage('7100002', '20003'));
  await started;
  assert.equal(await pool.sendSessionNotice(account.id, { threadType: 'user', threadId: '20003', text: 'Hẹn gặp lại' }), 'skipped_busy');
  finishRequest(new Response(null, { status: 204 }));
  await processing;
  assert.equal(sendMessage.mock.callCount(), 1);
});

test('no goodbye while a turn is being collected, though other notices still go out', { timeout: 5_000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const { account, listener, pool, store } = await connectFixture(t, { ownId: '10001', sendMessage });
  t.mock.method(globalThis, 'fetch', async () => Response.json(
    { conversation_defer: { mode: 'chatbot', idle_ms: 210_000, max_wait_ms: 420_000 } }, { status: 202 }));
  await listener.message(directMessage('7300001', '20003'));
  const turns = await store.listChatbotTurns(account.id);
  assert.deepEqual(turns.map(([, turn]) => turn.status), ['collecting']);
  const health = await pool.healthSnapshot();
  assert.equal(health.queuedChatbotTurns, 1);

  const goodbye = { threadType: 'user' as const, threadId: '20003', text: 'Hẹn gặp lại' };
  assert.equal(await pool.sendSessionNotice(account.id, goodbye), 'skipped_busy');
  assert.equal(sendMessage.mock.callCount(), 0);
  // Someone else's chat is not held back by it.
  assert.equal(await pool.sendSessionNotice(account.id, { ...goodbye, threadId: '20004' }), 'sent');
  // The word that staff will answer cannot wait for the whole turn.
  assert.equal(await pool.sendSessionNotice(account.id, { ...goodbye, text: 'Nhân viên sẽ trả lời', whileCollecting: true }), 'sent');
});

test("in a group only the turn of the person it is about holds a goodbye back", { timeout: 5_000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const { account, listener, pool, store } = await connectFixture(t, { ownId: '10001', sendMessage });
  t.mock.method(globalThis, 'fetch', async () => Response.json(
    { conversation_defer: { mode: 'chatbot', idle_ms: 210_000, max_wait_ms: 420_000 } }, { status: 202 }));
  await listener.message(groupMessage('7300002', '20003'));
  assert.deepEqual((await store.listChatbotTurns(account.id)).map(([, turn]) => turn.status), ['collecting']);

  const goodbye = { threadType: 'group' as const, threadId: '50005', text: 'Hẹn gặp lại' };
  assert.equal(await pool.sendSessionNotice(account.id, goodbye), 'skipped_busy');
  assert.equal(await pool.sendSessionNotice(account.id, { ...goodbye, senderId: '20003' }), 'skipped_busy');
  assert.equal(await pool.sendSessionNotice(account.id, { ...goodbye, senderId: '20004' }), 'sent');
});

test('a manual reply arriving during the durable notice guard wins the race', { timeout: 5_000 }, async (t) => {
  configureTestChatbot(t);
  const sendMessage = t.mock.fn(async () => ({}));
  const { account, listener, pool, store } = await connectFixture(t, { ownId: '10001', sendMessage });
  const originalLookup = store.manualChatbotReplyAt.bind(store);
  let lookupStarted!: () => void;
  let releaseLookup!: () => void;
  const started = new Promise<void>((resolve) => { lookupStarted = resolve; });
  const release = new Promise<void>((resolve) => { releaseLookup = resolve; });
  t.mock.method(store, 'manualChatbotReplyAt', async (...args: Parameters<typeof originalLookup>) => {
    const snapshot = await originalLookup(...args);
    lookupStarted();
    await release;
    return snapshot;
  });

  const notice = pool.sendSessionNotice(account.id, {
    threadType: 'user', threadId: '20002', text: 'Hẹn gặp lại', idleSince: Date.now() - 1_000,
  });
  await started;
  await listener.message({
    ...directMessage('7200001'), isSelf: true,
    data: { ...directMessage('7200001').data, uidFrom: '10001', content: 'Nhân viên vừa trả lời' },
  });
  releaseLookup();

  assert.equal(await notice, 'skipped_manual');
  assert.equal(sendMessage.mock.callCount(), 0);
});
