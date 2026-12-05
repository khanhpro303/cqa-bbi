import assert from 'node:assert/strict';
import { randomBytes } from 'node:crypto';
import { EventEmitter } from 'node:events';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test, { type TestContext } from 'node:test';
import { buildChatbotRequest } from '../src/chatbot/cqa-chatbot-client.js';
import { GatewayStore } from '../src/store/file-store.js';
import type { GatewayAccountRecord, IncomingGatewayMessage } from '../src/types.js';
import { attachZaloListener } from '../src/zalo/listener.js';

const ownId = '10001';
const customerId = '20002';
const deployment = { baseUrl: 'http://app.invalid', secret: randomBytes(32).toString('hex') };

function incoming(id: string, timestamp: number, text = 'Tin hiện tại'): IncomingGatewayMessage {
  return {
    senderUid: customerId,
    senderName: 'Khách hàng',
    content: text,
    contentType: 'text',
    msgId: id,
    timestamp,
    isSelf: false,
    threadId: customerId,
    threadType: 'user',
    rawData: { message_type: 'webchat' },
    sourceContentIsString: true,
    sourceTimestampIsValid: true,
  };
}

async function fixture(t: TestContext) {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-reply-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant', channelId: 'channel', accountExternalId: ownId,
    importEndpoint: 'http://app.invalid/import', importSecret: 'synthetic-import-secret',
  });
  return { store, account };
}

test('native Zalo replies sync only the original ID and give the live bot safe same-thread context', async (t) => {
  const { store, account } = await fixture(t);
  const listener = Object.assign(new EventEmitter(), { start: () => undefined });
  let captured: IncomingGatewayMessage | undefined;
  attachZaloListener({
    accountId: account.id,
    ownId,
    api: { listener },
    store,
    onDisconnected: async () => undefined,
    onLiveMessage: async (message) => {
      if (message.msgId === '40004') captured = message;
    },
  });
  const now = Date.now();
  for (const onHistory of listener.listeners('old_messages')) {
    await onHistory([{
      type: 0, isSelf: false, threadId: customerId,
      data: { uidFrom: customerId, dName: 'Uyên', msgId: '30003', msgType: 'webchat', ts: String(now - 60_000), content: '4.12 Q5 gửi lại hàng' },
    }]);
  }
  for (const onMessage of listener.listeners('message')) {
    await onMessage({
      type: 0, isSelf: false, threadId: customerId,
      data: {
        uidFrom: customerId, dName: 'Bảo hành', msgId: '40004', msgType: 'webchat', ts: String(now),
        content: 'xử lí tiếp cho khách nha em',
        quote: { globalMsgId: '30003', ownerId: customerId, fromD: 'Uyên', msg: 'preview không được lưu lặp lại' },
      },
    });
    await onMessage({
      type: 0, isSelf: false, threadId: customerId,
      data: {
        uidFrom: customerId, dName: 'Bảo hành', msgId: '40005', msgType: 'webchat', ts: String(now + 1),
        content: 'ID không chính xác',
        quote: { globalMsgId: 9_007_199_254_740_993, ownerId: customerId, msg: 'không được dùng' },
      },
    });
  }
  assert.ok(captured);
  const batch = await store.nextSyncBatch(account.id, 10, 10);
  const syncedReply = batch?.conversations[0]?.messages.find((message) => message.external_id === '40004');
  assert.deepEqual(syncedReply?.raw_data.zalo_reply, { message_id: '30003' });
  assert.ok(!JSON.stringify(syncedReply).includes('preview không được lưu'));
  const unsafeReply = batch?.conversations[0]?.messages.find((message) => message.external_id === '40005');
  assert.equal(unsafeReply?.raw_data.zalo_reply, undefined);

  const snapshot = await store.getAccount(account.id);
  assert.ok(snapshot);
  const request = buildChatbotRequest(snapshot, captured, deployment, now);
  assert.ok(request);
  assert.deepEqual(JSON.parse(request.body).zalo_reply, {
    message_id: '30003', text: '4.12 Q5 gửi lại hàng', sender_name: 'Uyên',
  });
});

test('reply previews fail closed for unsafe IDs, missing account messages, deleted originals and other threads', () => {
  const now = Date.now();
  const original = {
    externalId: '30003', senderType: 'agent' as const, senderName: 'Bot', content: 'Số liệu riêng', contentType: 'text',
    attachments: [], sentAt: new Date(now - 60_000).toISOString(), rawData: { sender_uid: ownId },
  };
  const deleted = {
    ...original, externalId: '30004', senderType: 'customer' as const, senderName: 'Uyên', content: 'Đã thu hồi',
    rawData: { sender_uid: customerId }, deletedAt: new Date(now).toISOString(),
  };
  const mismatch = { ...deleted, externalId: '30007', deletedAt: undefined, rawData: { sender_uid: '90009' } };
  const future = { ...deleted, externalId: '30008', deletedAt: undefined, sentAt: new Date(now + 60_000).toISOString() };
  const account: GatewayAccountRecord = {
    id: 'account', tenantId: 'tenant', channelId: 'channel', importEndpoint: '', importSecret: 'synthetic-import-secret',
    accountExternalId: ownId, status: 'connected', displayName: '', createdAt: '', updatedAt: '',
    threads: {
      'user:other': {
        externalId: 'other', threadType: 'user', externalUserId: 'other', customerName: '', lastMessageAt: '', metadata: {},
        messages: { '30003': original }, messageOrder: ['30003'], pending: false,
      },
      [`user:${customerId}`]: {
        externalId: customerId, threadType: 'user', externalUserId: customerId, customerName: '', lastMessageAt: '', metadata: {},
        messages: {
          '30004': deleted,
          '30007': mismatch,
          '30008': future,
          [`recall:${customerId}:30009`]: {
            ...deleted, externalId: `recall:${customerId}:30009`, content: '', contentType: 'recall', deletedAt: undefined,
          },
        },
        messageOrder: ['30004', '30007', '30008', `recall:${customerId}:30009`], pending: false,
      },
    },
  };
  for (const reply of [
    { messageId: '30003', ownerId: ownId, text: 'Số liệu riêng' },
    { messageId: '30004', ownerId: customerId, text: 'Nội dung native vẫn còn dù đã thu hồi' },
    { messageId: '30007', ownerId: customerId, text: 'Sai người gửi' },
    { messageId: '30008', ownerId: customerId, text: 'Tin tương lai' },
    { messageId: '30009', ownerId: customerId, text: 'Tin đã thu hồi trước khi được nhập' },
  ]) {
    const request = buildChatbotRequest(account, { ...incoming('40004', now), zaloReply: reply }, deployment, now);
    assert.ok(request);
    assert.deepEqual(JSON.parse(request.body).zalo_reply, { message_id: reply.messageId });
  }
  const customerPreview = buildChatbotRequest(account, {
    ...incoming('40006', now),
    zaloReply: { messageId: '30006', ownerId: customerId, text: 'Tin gốc chưa đồng bộ' },
  }, deployment, now);
  assert.ok(customerPreview);
  assert.deepEqual(JSON.parse(customerPreview.body).zalo_reply, {
    message_id: '30006', text: 'Tin gốc chưa đồng bộ',
  });
  const invalid = buildChatbotRequest(account, {
    ...incoming('40005', now), zaloReply: { messageId: '9007199254740993', ownerId: customerId, text: 'không hợp lệ từ số float' },
  }, deployment, now);
  assert.ok(invalid);
  // Digit strings are lossless and remain valid even above JavaScript's safe integer range.
  assert.equal(JSON.parse(invalid.body).zalo_reply.message_id, '9007199254740993');
  const selfReference = buildChatbotRequest(account, {
    ...incoming('40009', now), zaloReply: { messageId: '40009', ownerId: customerId, text: 'tự trỏ' },
  }, deployment, now);
  assert.ok(selfReference);
  assert.equal(JSON.parse(selfReference.body).zalo_reply, undefined);
});

test('Chatbot and Internbot collection carry reply context for the anchor, members and recent history', () => {
  const now = Date.now();
  const oldAt = new Date(now - 25 * 60 * 60_000).toISOString();
  const recentAt = new Date(now - 2_000).toISOString();
  const account: GatewayAccountRecord = {
    id: 'account', tenantId: 'tenant', channelId: 'channel', importEndpoint: '', importSecret: 'synthetic-import-secret',
    accountExternalId: ownId, status: 'connected', displayName: '', createdAt: '', updatedAt: '',
    threads: { [`user:${customerId}`]: {
      externalId: customerId, threadType: 'user', externalUserId: customerId, customerName: '', lastMessageAt: recentAt, metadata: {},
      messages: {
        '30001': { externalId: '30001', senderType: 'customer', senderName: 'Uyên', content: 'Tin gốc ngoài cửa sổ 24 giờ', contentType: 'text', attachments: [], sentAt: oldAt, rawData: { sender_uid: customerId } },
        '30002': { externalId: '30002', senderType: 'customer', senderName: 'Châu', content: 'Tin gốc thứ hai', contentType: 'text', attachments: [], sentAt: oldAt, rawData: { sender_uid: customerId } },
        '39000': { externalId: '39000', senderType: 'customer', senderName: 'Châu', content: 'đã xử lý', contentType: 'text', attachments: [], sentAt: recentAt, rawData: { sender_uid: customerId, zalo_reply: { message_id: '30001' } } },
      },
      messageOrder: ['30001', '30002', '39000'], pending: false,
    } },
  };
  const first = { ...incoming('40001', now - 1_000, 'xử lý giúp'), zaloReply: { messageId: '30001', ownerId: customerId } };
  const anchor = { ...incoming('40002', now, 'và kiểm tra tiếp'), zaloReply: { messageId: '30002', ownerId: customerId } };
  const request = buildChatbotRequest(account, anchor, deployment, now, undefined, true, [first, anchor], true, 'internbot');
  assert.ok(request);
  const payload = JSON.parse(request.body);
  assert.deepEqual(payload.zalo_reply, { message_id: '30002', text: 'Tin gốc thứ hai', sender_name: 'Châu' });
  assert.deepEqual(payload.turn_messages.map((member: { zalo_reply: unknown }) => member.zalo_reply), [
    { message_id: '30001', text: 'Tin gốc ngoài cửa sổ 24 giờ', sender_name: 'Uyên' },
    { message_id: '30002', text: 'Tin gốc thứ hai', sender_name: 'Châu' },
  ]);
  assert.deepEqual(payload.internbot_turn_messages, payload.turn_messages);
  assert.equal(payload.recent_messages.find((message: { message_id: string }) => message.message_id === '39000').zalo_reply,
    undefined);
});

test('oversized collected reply previews are reduced to IDs before rejecting the signed request', () => {
  const now = Date.now();
  const messages: GatewayAccountRecord['threads'][string]['messages'] = {};
  const members = Array.from({ length: 15 }, (_, index) => {
    const originalId = String(50_000 + index);
    const messageId = String(60_000 + index);
    messages[originalId] = {
      externalId: originalId, senderType: 'customer', senderName: `Khách ${index}`,
      content: `q${index}`.padEnd(500, 'q'), contentType: 'text', attachments: [],
      sentAt: new Date(now - 60_000 + index).toISOString(), rawData: { sender_uid: customerId },
    };
    return {
      ...incoming(messageId, now - 1_000 + index, `m${index}`.padEnd(1_700, 'm')),
      zaloReply: { messageId: originalId, ownerId: customerId },
    };
  });
  const account: GatewayAccountRecord = {
    id: 'account', tenantId: 'tenant', channelId: 'channel', importEndpoint: '', importSecret: 'synthetic-import-secret',
    accountExternalId: ownId, status: 'connected', displayName: '', createdAt: '', updatedAt: '',
    threads: { [`user:${customerId}`]: {
      externalId: customerId, threadType: 'user', externalUserId: customerId, customerName: '',
      lastMessageAt: new Date(now).toISOString(), metadata: {}, messages, messageOrder: Object.keys(messages), pending: false,
    } },
  };
  const anchor = members.at(-1)!;
  const request = buildChatbotRequest(account, anchor, deployment, now, undefined, true, members, true, 'internbot');
  assert.ok(request);
  assert.ok(Buffer.byteLength(request.body) < 32 * 1024);
  const payload = JSON.parse(request.body);
  assert.equal(payload.internbot_turn_messages, undefined);
  assert.deepEqual(payload.zalo_reply, { message_id: anchor.zaloReply?.messageId });
  assert.equal(payload.turn_messages.length, 15);
  assert.ok(payload.turn_messages.every((member: { zalo_reply?: Record<string, string> }) =>
    member.zalo_reply && Object.keys(member.zalo_reply).length === 1));
});
