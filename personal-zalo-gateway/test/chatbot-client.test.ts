import assert from 'node:assert/strict';
import { createHmac } from 'node:crypto';
import test from 'node:test';
import {
  acknowledgePersonalZaloChatbotDelivery,
  authorizePersonalZaloChatbotDelivery,
  buildChatbotRequest,
  chatbotEndpoint,
  isChatbotEligibleMessage,
  requestPersonalZaloChatbotReply,
  requestPersonalZaloChatbotTurn,
} from '../src/chatbot/cqa-chatbot-client.js';
import { fitsInternbotTurn } from '../src/chatbot/internbot-turn.js';
import type { GatewayAccountRecord, IncomingGatewayMessage } from '../src/types.js';

const account: GatewayAccountRecord = {
  id: 'account-1',
  tenantId: 'tenant-1',
  channelId: 'channel-1',
  importEndpoint: 'http://app:8080/prefix/api/internal/imports/personal-zalo',
  importSecret: 'test-secret',
  accountExternalId: '10001',
  zaloUid: '10001',
  status: 'connected',
  displayName: 'Tư vấn',
  createdAt: '2026-11-26T00:00:00.000Z',
  updatedAt: '2026-11-26T00:00:00.000Z',
  threads: {},
};
const deployment = {
  baseUrl: 'http://app:8080/internal-prefix/',
  secret: 'chatbot-deployment-secret-32-bytes!',
};
const deliveryToken = 'test-delivery-token-at-least-16';

function message(now: number): IncomingGatewayMessage {
  return {
    senderUid: '20002',
    senderName: 'Khách hàng',
    content: 'Xin chào',
    contentType: 'text',
    msgId: '30003',
    timestamp: now,
    isSelf: false,
    threadId: '20002',
    threadType: 'user',
    rawData: { message_type: 'webchat' },
    sourceContentIsString: true,
    sourceTimestampIsValid: true,
  };
}

test('buildChatbotRequest derives endpoint, scopes identity and signs the exact body', () => {
  const now = Date.parse('2026-11-26T06:00:00.000Z');
  assert.equal(
    chatbotEndpoint(deployment.baseUrl),
    'http://app:8080/internal-prefix/api/internal/chatbot/personal-zalo',
  );
  assert.equal(chatbotEndpoint('file:///tmp/cqa'), null);

  const request = buildChatbotRequest(account, message(now), deployment, now);
  assert.ok(request);
  const payload = JSON.parse(request.body);
  assert.equal(payload.schema_version, 'personal-zalo-chatbot-v3');
  assert.equal(payload.account_external_id, '10001');
  assert.equal(payload.thread_id, '20002');
  assert.equal(payload.thread_type, 'user');
  assert.equal(payload.sender_id, '20002');
  assert.equal(payload.message_id, '30003');
  assert.equal(payload.text, 'Xin chào');
  assert.equal(payload.multiple_images, true);
  const expected = createHmac('sha256', account.importSecret)
    .update(request.timestamp)
    .update('.')
    .update(request.requestId)
    .update('.')
    .update(request.body)
    .digest('hex');
  assert.equal(request.signature, expected);
  const expectedDeploymentSignature = createHmac('sha256', deployment.secret)
    .update(request.timestamp)
    .update('.')
    .update(request.requestId)
    .update('.')
    .update(request.body)
    .digest('hex');
  assert.equal(request.chatbotSignature, expectedDeploymentSignature);
  assert.equal(request.body.includes(deployment.secret), false);
});

test('chatbot eligibility rejects replay-prone and non-customer events', () => {
  const now = Date.now();
  const eligible = message(now);
  assert.equal(isChatbotEligibleMessage(eligible, now), true);

  const invalid = [
    { ...eligible, isSelf: true },
    { ...eligible, threadType: 'group' as const, threadId: eligible.senderUid },
    { ...eligible, threadId: '99999' },
    { ...eligible, msgId: '' },
    { ...eligible, timestamp: now - 120_001 },
    { ...eligible, threadType: 'group' as const, threadId: '99999', content: 'x'.repeat(2_001) },
    { ...eligible, content: 'Bạn và An đã trở thành bạn bè' },
    { ...eligible, rawData: { message_type: 'chat.photo' } },
    { ...eligible, sourceContentIsString: false },
    { ...eligible, sourceTimestampIsValid: false },
  ];
  for (const candidate of invalid) {
    assert.equal(isChatbotEligibleMessage(candidate, now), false);
  }

  const photo: IncomingGatewayMessage = {
    ...eligible,
    content: '',
    contentType: 'image',
    rawData: { message_type: 'chat.photo' },
    sourceContentIsString: false,
    attachments: [{ type: 'image', url: 'https://photo.zdn.vn/order.jpg#preview' }],
  };
  assert.equal(isChatbotEligibleMessage(photo, now), true);
  assert.equal(isChatbotEligibleMessage({ ...photo, attachments: [] }, now), false);
  assert.equal(isChatbotEligibleMessage({
    ...photo,
    attachments: [{ type: 'image', url: 'http://photo.zdn.vn/order.jpg' }],
  }, now), false);
});

test('a 1:1 text that is too long goes to CQA cut and marked, a group one does not', () => {
  const now = Date.now();
  const long = { ...message(now), content: `  ${'x'.repeat(1_999)}😀 phần cuối` };
  assert.equal(isChatbotEligibleMessage(long, now), true);
  const request = buildChatbotRequest(account, long, deployment, now);
  assert.ok(request);
  const payload = JSON.parse(request.body);
  assert.equal(payload.text, `${'x'.repeat(1_999)}……`);
  assert.ok(payload.text.length > 2_000);
  assert.equal(payload.text_too_long, true);
  const short = buildChatbotRequest(account, { ...long, content: 'x'.repeat(2_000) }, deployment, now);
  assert.ok(short);
  assert.equal('text_too_long' in JSON.parse(short.body), false);
  assert.equal(buildChatbotRequest(account, { ...long, threadType: 'group', threadId: '99999' }, deployment, now), null);
});

test('an image-only turn sends bounded signed image references without fake text', () => {
  const now = Date.now();
  const photo: IncomingGatewayMessage = {
    ...message(now),
    content: '',
    contentType: 'image',
    rawData: { message_type: 'chat.photo' },
    sourceContentIsString: false,
    attachments: [
      { type: 'image', url: 'https://photo.zdn.vn/order.jpg#preview' },
      { type: 'image', url: 'https://photo.zdn.vn/order.jpg' },
      { type: 'image', url: 'https://photo.zdn.vn/second.jpg' },
      { type: 'file', url: 'https://file.zdn.vn/ignored.pdf' },
      { type: 'image', url: 'https://photo.zdn.vn/third.jpg' },
      { type: 'image', url: 'https://photo.zdn.vn/fourth.jpg' },
      { type: 'image', url: 'https://photo.zdn.vn/fifth.jpg' },
    ],
  };
  const request = buildChatbotRequest(account, photo, deployment, now);
  assert.ok(request);
  const payload = JSON.parse(request.body);
  assert.equal(payload.text, '');
  assert.deepEqual(payload.image_attachments, [
    { url: 'https://photo.zdn.vn/order.jpg' },
    { url: 'https://photo.zdn.vn/second.jpg' },
    { url: 'https://photo.zdn.vn/third.jpg' },
    { url: 'https://photo.zdn.vn/fourth.jpg' },
  ]);
  assert.deepEqual(payload.source_attachments, [
    { message_id: '30003', type: 'image', url: 'https://photo.zdn.vn/order.jpg' },
    { message_id: '30003', type: 'image', url: 'https://photo.zdn.vn/second.jpg' },
    { message_id: '30003', type: 'file', url: 'https://file.zdn.vn/ignored.pdf' },
    { message_id: '30003', type: 'image', url: 'https://photo.zdn.vn/third.jpg' },
    { message_id: '30003', type: 'image', url: 'https://photo.zdn.vn/fourth.jpg' },
    { message_id: '30003', type: 'image', url: 'https://photo.zdn.vn/fifth.jpg' },
  ]);
  const authorized = buildChatbotRequest(account, photo, deployment, now, {
    kind: 'direct_authorization',
    token: deliveryToken,
    part: 'text',
    digest: 'a'.repeat(64),
  });
  assert.ok(authorized);
  assert.equal(JSON.parse(authorized.body).image_attachments, undefined);
  assert.equal(JSON.parse(authorized.body).source_attachments, undefined);
});

test('a file-only turn sends a bounded source reference without exposing raw metadata as text', () => {
  const now = Date.now();
  const file: IncomingGatewayMessage = {
    ...message(now),
    content: '[Tệp đính kèm: don-hang.pdf]',
    contentType: 'file',
    rawData: { message_type: 'chat.file' },
    sourceContentIsString: false,
    attachments: [{
      type: 'file', url: 'https://file-stal-1.dlfl.vn/order.pdf#temporary', name: '../don-hang.pdf',
    }],
  };
  assert.equal(isChatbotEligibleMessage(file, now), true);
  const request = buildChatbotRequest(account, file, deployment, now);
  assert.ok(request);
  const payload = JSON.parse(request.body);
  assert.equal(payload.text, '[Tệp đính kèm: don-hang.pdf]');
  assert.equal(payload.image_attachments, undefined);
  assert.deepEqual(payload.source_attachments, [{
    message_id: '30003', type: 'file', url: 'https://file-stal-1.dlfl.vn/order.pdf', name: 'don-hang.pdf',
  }]);
});

test('a native video-only turn reaches Chatbot and Internbot as its original clip', () => {
  const now = Date.now();
  const video: IncomingGatewayMessage = {
    ...message(now),
    content: '',
    contentType: 'video',
    rawData: { message_type: 'chat.video.msg' },
    sourceContentIsString: false,
    attachments: [{ type: 'video', url: 'https://video.zdn.vn/original.mp4#temporary' }],
  };
  assert.equal(isChatbotEligibleMessage(video, now), true);
  const request = buildChatbotRequest(account, video, deployment, now, undefined, true, [video], true, 'internbot');
  assert.ok(request);
  const payload = JSON.parse(request.body);
  const expected = [{ message_id: '30003', type: 'video', url: 'https://video.zdn.vn/original.mp4' }];
  assert.deepEqual(payload.source_attachments, expected);
  assert.deepEqual(payload.turn_messages[0].source_attachments, expected);
  assert.equal(payload.image_attachments, undefined);
});

test('turn collection rejects attachment references that would overflow the signed request', () => {
  const now = Date.now();
  const media = (msgId: string, suffix: string): IncomingGatewayMessage => ({
    ...message(now), msgId, attachments: [{
      type: 'file', url: `https://file-stal-1.dlfl.vn/${'x'.repeat(2_000)}-${suffix}`,
    }],
  });
  const members = Array.from({ length: 5 }, (_, index) => media(String(30_000 + index), String(index)));
  assert.equal(fitsInternbotTurn(members, media('30006', 'sixth')), false);
  assert.equal(fitsInternbotTurn(members.slice(0, 2), media('30006', 'third')), true);
});

test('a collected Internbot turn keeps four unique photos with the anchor first', () => {
  const now = Date.now();
  const photo = (msgId: string, timestamp: number, urls: string[]): IncomingGatewayMessage => ({
    ...message(timestamp),
    msgId,
    content: '',
    contentType: 'image',
    rawData: { message_type: 'chat.photo' },
    sourceContentIsString: false,
    attachments: urls.map((url) => ({ type: 'image', url })),
  });
  const earlier = photo('30001', now - 1_000, [
    'https://photo.zdn.vn/earlier-1.jpg',
    'https://photo.zdn.vn/earlier-2.jpg',
    'https://photo.zdn.vn/earlier-3.jpg',
  ]);
  const anchor = photo('30003', now, [
    'https://photo.zdn.vn/anchor-1.jpg',
    'https://photo.zdn.vn/anchor-2.jpg',
  ]);
  const excess = photo('30002', now - 500, ['https://photo.zdn.vn/excess.jpg']);
  const request = buildChatbotRequest(
    account, anchor, deployment, now, undefined, true, [earlier, excess, anchor], true, 'internbot',
  );
  assert.ok(request);
  const payload = JSON.parse(request.body);
  assert.deepEqual(payload.image_attachments, [
    { url: 'https://photo.zdn.vn/anchor-1.jpg' },
    { url: 'https://photo.zdn.vn/anchor-2.jpg' },
  ]);
  assert.deepEqual(payload.turn_messages[0].image_attachments, [
    { url: 'https://photo.zdn.vn/earlier-1.jpg' },
    { url: 'https://photo.zdn.vn/earlier-2.jpg' },
  ]);
  assert.deepEqual(payload.source_attachments, [
    { message_id: '30003', type: 'image', url: 'https://photo.zdn.vn/anchor-1.jpg' },
    { message_id: '30003', type: 'image', url: 'https://photo.zdn.vn/anchor-2.jpg' },
  ]);
  assert.deepEqual(payload.turn_messages[0].source_attachments, [
    { message_id: '30001', type: 'image', url: 'https://photo.zdn.vn/earlier-1.jpg' },
    { message_id: '30001', type: 'image', url: 'https://photo.zdn.vn/earlier-2.jpg' },
    { message_id: '30001', type: 'image', url: 'https://photo.zdn.vn/earlier-3.jpg' },
  ]);
  assert.deepEqual(payload.turn_messages[1].source_attachments, [{
    message_id: '30002', type: 'image', url: 'https://photo.zdn.vn/excess.jpg',
  }]);
  assert.deepEqual(payload.turn_messages[2].source_attachments, payload.source_attachments);
  assert.deepEqual(payload.turn_messages.map((member: { message_id: string }) => member.message_id), ['30001', '30002', '30003']);
  assert.equal(payload.turn_messages[2].image_attachments, undefined);

  const longPath = 'x'.repeat(1_900);
  const longURL = (id: string) => `https://photo.zdn.vn/${longPath}-${id}.jpg`;
  const longEarlier = { ...earlier, content: 'a'.repeat(2_000), attachments: [
    { type: 'image', url: longURL('earlier-1') },
    { type: 'image', url: longURL('earlier-2') },
  ] };
  const longText = { ...message(now - 500), msgId: '30002', content: 'c'.repeat(1_980) };
  const longAnchor = { ...anchor, content: 'b'.repeat(2_000), attachments: [
    { type: 'image', url: longURL('anchor-1') },
    { type: 'image', url: longURL('anchor-2') },
  ] };
  const maxRequest = buildChatbotRequest(
    account, longAnchor, deployment, now, undefined, true,
    [longEarlier, longText, longAnchor], true, 'internbot',
  );
  assert.ok(maxRequest);
  const maxPayload = JSON.parse(maxRequest.body);
  assert.equal(maxPayload.internbot_turn_messages, undefined);
  assert.equal(maxPayload.turn_messages.length, 3);
  assert.ok(Buffer.byteLength(maxRequest.body) < 32 * 1024);
});

test('a fresh group text carries separate group and sender identities', () => {
  const now = Date.now();
  const groupMessage: IncomingGatewayMessage = {
    ...message(now),
    threadType: 'group',
    threadId: '50005',
    senderUid: '20002',
  };
  assert.equal(isChatbotEligibleMessage(groupMessage, now), true);

  const request = buildChatbotRequest(account, groupMessage, deployment, now);
  assert.ok(request);
  const payload = JSON.parse(request.body);
  assert.equal(payload.schema_version, 'personal-zalo-chatbot-v2');
  assert.equal(payload.thread_type, 'group');
  assert.equal(payload.thread_id, '50005');
  assert.equal(payload.sender_id, '20002');
  assert.equal(payload.multiple_images, undefined);
});

test('group tags wake only the addressed account and do not act as configured names', () => {
  const now = Date.now();
  const group: IncomingGatewayMessage = {
    ...message(now),
    threadType: 'group',
    threadId: '50005',
    content: '😀 @Bull kiểm tra giúp',
    mentions: [{ uid: '20003', pos: 3, len: 5 }],
  };
  const other = buildChatbotRequest(account, group, deployment, now);
  assert.ok(other);
  const otherPayload = JSON.parse(other.body);
  assert.equal(otherPayload.bot_mentioned, undefined);
  assert.equal(otherPayload.text, group.content);
  assert.equal(otherPayload.group_wake_text.replace(/\s+/g, ' '), '😀 kiểm tra giúp');

  const namedQuestion = '@Tư vấn hỏi đơn của @Lan';
  const botAndOther = buildChatbotRequest(account, { ...group, content: namedQuestion, mentions: [
    { uid: '10001', pos: 0, len: '@Tư vấn'.length },
    { uid: '20003', pos: namedQuestion.indexOf('@Lan'), len: '@Lan'.length },
  ] }, deployment, now);
  assert.ok(botAndOther);
  const botPayload = JSON.parse(botAndOther.body);
  assert.equal(botPayload.bot_mentioned, true);
  assert.equal(botPayload.text, 'hỏi đơn của @Lan');
  assert.deepEqual(botPayload.mentions, [{ user_id: '20003', display_name: 'Lan' }]);

  const onlyTag = { ...group, content: '@Tên tài khoản' };
  for (const uid of ['-1', '100010', group.threadId]) {
    const mentions = [{ uid, pos: 0, len: onlyTag.content.length }];
    assert.equal(buildChatbotRequest(account, { ...onlyTag, mentions }, deployment, now), null);
  }

  const plainText = buildChatbotRequest(account, { ...group, mentions: undefined }, deployment, now);
  assert.ok(plainText);
  assert.equal(JSON.parse(plainText.body).text, group.content);
  assert.equal(JSON.parse(plainText.body).bot_mentioned, undefined);
});

test('Internbot separates native Zalo tags from the group question', () => {
  const now = Date.now();
  const tag = '@Bbi Hậu';
  const question = 'hàng kí gửi gì e nhỉ';
  const group: IncomingGatewayMessage = {
    ...message(now), threadType: 'group', threadId: '50005',
    content: `${tag} ${question}`,
    mentions: [{ uid: '20003', pos: 0, len: tag.length }],
  };
  const request = buildChatbotRequest(account, group, deployment, now, undefined, true);
  assert.ok(request);
  const payload = JSON.parse(request.body);
  assert.equal(payload.text, group.content);
  assert.equal(payload.internbot_text, `[tag Zalo: "${tag}"] ${question}`);
  assert.deepEqual(payload.mentions, [{ user_id: '20003', display_name: 'Bbi Hậu' }]);

  const otherTag = '@Lan';
  const prefix = `${tag} 😀 kiểm tra hàng của `;
  const mixed = buildChatbotRequest(account, {
    ...group, content: `${prefix}${otherTag} giúp em`, mentions: [
      { uid: '20004', pos: prefix.length, len: otherTag.length },
      ...group.mentions!,
    ],
  }, deployment, now);
  assert.ok(mixed);
  assert.equal(JSON.parse(mixed.body).internbot_text,
    `[tag Zalo: "${tag}"] 😀 kiểm tra hàng của [tag Zalo: "${otherTag}"] giúp em`);
  assert.deepEqual(JSON.parse(mixed.body).mentions, [
    { user_id: '20003', display_name: 'Bbi Hậu' },
    { user_id: '20004', display_name: 'Lan' },
  ]);

  const aboutPerson = buildChatbotRequest(account, { ...group, content: `${tag} phụ trách kho nào?` }, deployment, now);
  assert.ok(aboutPerson);
  assert.equal(JSON.parse(aboutPerson.body).internbot_text, `[tag Zalo: "${tag}"] phụ trách kho nào?`);

  const typed = buildChatbotRequest(account, { ...group, mentions: undefined }, deployment, now);
  assert.ok(typed);
  assert.equal(JSON.parse(typed.body).internbot_text, undefined);
  assert.equal(JSON.parse(typed.body).mentions, undefined);
});

test('native person mentions stay attached to each collected turn member', () => {
  const now = Date.now();
  const firstTag = '@Bbi - Châu';
  const secondTag = '@Bbi - Hậu';
  const group = (msgId: string, timestamp: number, tag: string, uid: string): IncomingGatewayMessage => ({
    ...message(timestamp),
    msgId,
    threadType: 'group',
    threadId: '50005',
    content: `${tag} kiểm tra giúp`,
    mentions: [{ uid, pos: 0, len: tag.length }],
  });
  const first = group('30001', now - 500, firstTag, '20003');
  const anchor = group('30002', now, secondTag, '20004');
  const request = buildChatbotRequest(
    account, anchor, deployment, now, undefined, true, [first, anchor], true, 'internbot',
  );
  assert.ok(request);
  const payload = JSON.parse(request.body);
  assert.deepEqual(payload.mentions, [{ user_id: '20004', display_name: 'Bbi - Hậu' }]);
  assert.deepEqual(payload.turn_messages.map((member: { mentions?: unknown }) => member.mentions), [
    [{ user_id: '20003', display_name: 'Bbi - Châu' }],
    [{ user_id: '20004', display_name: 'Bbi - Hậu' }],
  ]);
  assert.deepEqual(payload.internbot_turn_messages, payload.turn_messages);
});

test('a collected turn says whom each of its messages calls', () => {
  const now = Date.now();
  const group = (msgId: string, timestamp: number, tag: string, uid: string): IncomingGatewayMessage => ({
    ...message(timestamp),
    msgId,
    threadType: 'group',
    threadId: '50005',
    content: `${tag} kiểm tra giúp`,
    mentions: tag ? [{ uid, pos: 0, len: tag.length }] : undefined,
  });
  const chatter = group('30001', now - 900, '', '');
  const colleague = group('30002', now - 600, '@Lan', '20004');
  const bot = group('30003', now - 300, '@Bot', account.accountExternalId!);
  const build = (members: IncomingGatewayMessage[]) => {
    const request = buildChatbotRequest(
      account, members.at(-1)!, deployment, now, undefined, false, members, true, 'chatbot',
    );
    assert.ok(request);
    const { turn_calls: calls, ...conversation } = JSON.parse(request.body);
    return { calls, conversation, bytes: Buffer.byteLength(JSON.stringify(conversation)) };
  };
  // A tagged colleague may have the bot's name: that text goes without the tag.
  const lan = { message_id: '30002', wake_text: 'kiểm tra giúp' };
  const tagged = { message_id: '30003', bot_mentioned: true };
  assert.deepEqual(build([chatter, colleague, bot]).calls, [lan, tagged]);
  assert.deepEqual(build([bot, { ...chatter, timestamp: now }]).calls, [tagged]);
  assert.deepEqual(build([chatter, colleague]).calls, [lan]);
  assert.equal(build([chatter]).calls, undefined);

  // The calls take no room from the conversation: it is trimmed only once it
  // outgrows 32 KiB by itself, and the turn still says whom it calls.
  const cap = 32 * 1024;
  const long = (length: number) => build([...Array.from({ length: 6 }, (_, i) => ({
    ...colleague, msgId: `3001${i}`, content: `@Lan ${'"'.repeat(length)}`,
  })), bot]);
  let length = 900;
  while (long(length + 1).conversation.internbot_turn_messages) length++;
  const full = long(length);
  const trimmed = long(length + 1);
  assert.ok(full.bytes <= cap && full.bytes > cap - 50, `${full.bytes}`);
  assert.ok(trimmed.bytes < cap);
  assert.deepEqual([full.calls.length, trimmed.calls.length], [7, 7]);
});

test('a group delivery receipt preserves the original identity and is independently signed', async (t) => {
  t.after(() => {
    delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  });
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = deployment.baseUrl;
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = deployment.secret;
  const now = Date.now();
  const tag = '@Bbi - Châu';
  const groupMessage = {
    ...message(now), threadType: 'group' as const, threadId: '50005', content: `${tag} kiểm tra giúp`,
    mentions: [{ uid: '20003', pos: 0, len: tag.length }],
  };
  const deliveryReceipt = '123e4567-e89b-42d3-a456-426614174000';
  const initial = buildChatbotRequest(account, groupMessage, deployment, now);
  const receipt = buildChatbotRequest(account, groupMessage, deployment, now + 1, {
    kind: 'delivery_receipt', receipt: deliveryReceipt, sentAt: now + 1,
  });
  assert.ok(initial);
  assert.ok(receipt);
  const initialBody = JSON.parse(initial.body);
  const { delivery_sent_at: sentAt, ...receiptBody } = JSON.parse(receipt.body);
  assert.equal(sentAt, new Date(now + 1).toISOString());
  const {
    supports_internbot, supports_internbot_collection, supports_turn_collection, sender_name, source_name, mentions,
    internbot_text, ...originalTurn
  } = initialBody;
  assert.notEqual(receipt.requestId, initial.requestId);
  assert.deepEqual(
    { ...receiptBody, request_id: initialBody.request_id, delivery_receipt: undefined },
    { ...originalTurn, delivery_receipt: undefined },
  );
  assert.equal(supports_internbot, true);
  assert.equal(supports_internbot_collection, true);
  assert.equal(supports_turn_collection, true);
  assert.equal(sender_name, 'Khách hàng');
  assert.equal(source_name, undefined);
  assert.deepEqual(mentions, [{ user_id: '20003', display_name: 'Bbi - Châu' }]);
  assert.equal(receiptBody.mentions, undefined);
  assert.equal(receiptBody.internbot_text, undefined);
  assert.equal(receiptBody.delivery_receipt, deliveryReceipt);
  assert.notEqual(receipt.signature, initial.signature);

  const fetchMock = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }));
  await acknowledgePersonalZaloChatbotDelivery(account, groupMessage, deliveryReceipt, now + 1);
  assert.equal(fetchMock.mock.callCount(), 1);
  const request = fetchMock.mock.calls[0]?.arguments[1] as RequestInit;
  const body = JSON.parse(String(request.body));
  assert.equal(body.text, groupMessage.content);
  assert.equal(body.sent_at, new Date(groupMessage.timestamp).toISOString());
  assert.equal(body.delivery_receipt, deliveryReceipt);
  assert.equal(body.delivery_sent_at, new Date(now + 1).toISOString());
  const headers = request.headers as Record<string, string>;
  assert.equal(headers['X-CQA-Signature']?.length, 64);
  assert.equal(headers['X-CQA-Chatbot-Signature']?.length, 64);
});

test('CQA 204, failures and oversized replies do not produce a reply', async (t) => {
  t.after(() => {
    delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  });
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = deployment.baseUrl;
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = deployment.secret;
  const now = Date.now();
  const currentMessage = message(now);

  const fetchMock = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }));
  assert.equal(await requestPersonalZaloChatbotReply(account, currentMessage), null);

  fetchMock.mock.mockImplementation(async () => new Response('failed', { status: 500 }));
  assert.equal(await requestPersonalZaloChatbotReply(account, currentMessage), null);

  fetchMock.mock.mockImplementation(async () => new Response(JSON.stringify({ reply: 'x'.repeat(2_001) }), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  }));
  assert.equal(await requestPersonalZaloChatbotReply(account, currentMessage), null);
  assert.equal(fetchMock.mock.callCount(), 3);
  assert.equal(fetchMock.mock.calls[0]?.arguments[1]?.redirect, 'error');
  const headers = fetchMock.mock.calls[0]?.arguments[1]?.headers as Record<string, string>;
  assert.equal(headers['X-CQA-Chatbot-Signature']?.length, 64);
  assert.equal(JSON.stringify(headers).includes(deployment.secret), false);
});

test('CQA binds shared collection to the reported chatbot mode', async (t) => {
  t.after(() => {
    delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  });
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = deployment.baseUrl;
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = deployment.secret;
  t.mock.method(globalThis, 'fetch', async () => Response.json({
    conversation_defer: { mode: 'chatbot', idle_ms: 20_000, max_wait_ms: 420_000 },
  }, { status: 202 }));
  assert.deepEqual(await requestPersonalZaloChatbotTurn(account, message(Date.now())), {
    outcome: 'conversation_defer', mode: 'chatbot', idleMs: 20_000, maxWaitMs: 420_000,
  });
});

test('direct delivery authorization is freshly signed and binds the exact outbound digest', async (t) => {
  t.after(() => {
    delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  });
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = deployment.baseUrl;
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = deployment.secret;
  const digest = 'a'.repeat(64);
  const fetchMock = t.mock.method(globalThis, 'fetch', async () => Response.json({ allowed: true }));

  assert.equal(await authorizePersonalZaloChatbotDelivery(account, message(Date.now()), deliveryToken, 'text', digest), 'allowed');
  const request = fetchMock.mock.calls[0]?.arguments[1] as RequestInit;
  const body = JSON.parse(String(request.body));
  assert.equal(body.schema_version, 'personal-zalo-chatbot-v3');
  assert.equal(body.delivery_token, deliveryToken);
  assert.equal(body.delivery_part, 'text');
  assert.equal(body.delivery_digest, digest);
  assert.equal(body.multiple_images, undefined);
  assert.equal((request.headers as Record<string, string>)['X-CQA-Chatbot-Signature']?.length, 64);
});

test('chatbot request stays disabled without a strong deployment secret and trusted base URL', async (t) => {
  t.after(() => {
    delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  });
  const fetchMock = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }));
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = 'http://app:8080';
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = 'too-short';
  assert.equal(await requestPersonalZaloChatbotReply(account, message(Date.now())), null);
  assert.equal(fetchMock.mock.callCount(), 0);
});

test('decodes all bounded CQA images with per-image delivery tokens and preserves text when media is invalid', async (t) => {
  t.after(() => {
    delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  });
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = deployment.baseUrl;
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = deployment.secret;
  const incoming = message(Date.now());
  const text = 'Xem hướng dẫn đính kèm';
  const base64 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jHioAAAAASUVORK5CYII=';
  const image = { filename: 'kb-image.png', media_type: 'image/png', width: 1, height: 1, data_base64: base64 };
  const secondToken = 'second-delivery-token-at-least-16';
  const second = { ...image, filename: 'product-side.png', delivery_token: secondToken };
  const mock = t.mock.method(globalThis, 'fetch', async () => Response.json({ reply: text, delivery_token: deliveryToken, images: [image, second] }));

  assert.deepEqual(await requestPersonalZaloChatbotReply(account, incoming), {
    reply: text, deliveryToken, images: [
      { filename: image.filename, width: 1, height: 1, data: Buffer.from(base64, 'base64') },
      { filename: second.filename, width: 1, height: 1, data: Buffer.from(base64, 'base64'), deliveryToken: secondToken },
    ],
  });

  const receipt = '123e4567-e89b-42d3-a456-426614174000';
  mock.mock.mockImplementation(async () => Response.json({ reply: text, delivery_receipt: receipt, images: [image] }));
  const group = { ...incoming, threadId: '50005', threadType: 'group' } as const;
  assert.equal(await requestPersonalZaloChatbotReply(account, group), null, 'an unsigned group reply must never be delivered');
  mock.mock.mockImplementation(async () => Response.json({ reply: text, delivery_token: deliveryToken, delivery_receipt: receipt, images: [image] }));
  assert.deepEqual(await requestPersonalZaloChatbotReply(account, group), { reply: text, deliveryToken, deliveryReceipt: receipt });

  const oversized = Buffer.alloc((1 << 20) + 1);
  Buffer.from(base64, 'base64').copy(oversized);
  for (const badImage of [
    { ...image, filename: '../kb-image.png' },
    { ...image, filename: 'kb-image.png\n' },
    { ...image, media_type: 'image/jpeg' },
    { ...image, width: 1.5 },
    { ...image, width: 20_000_001 },
    { ...image, data_base64: base64.slice(0, -1) + '!' },
    { ...image, data_base64: Buffer.from('hello world').toString('base64') },
    { ...image, data_base64: oversized.toString('base64') },
    { ...image, delivery_token: 'short' },
  ]) {
    mock.mock.mockImplementation(async () => Response.json({ reply: text, delivery_token: deliveryToken, images: [badImage] }));
    assert.deepEqual(await requestPersonalZaloChatbotReply(account, incoming), { reply: text, deliveryToken });
  }
  mock.mock.mockImplementation(async () => Response.json({ reply: text, delivery_token: deliveryToken }));
  assert.deepEqual(await requestPersonalZaloChatbotReply(account, incoming), { reply: text, deliveryToken });
});

test('abandons a CQA response above the wire size limit', async (t) => {
  t.after(() => {
    delete process.env.PERSONAL_ZALO_CHATBOT_BASE_URL;
    delete process.env.PERSONAL_ZALO_CHATBOT_SECRET;
  });
  process.env.PERSONAL_ZALO_CHATBOT_BASE_URL = deployment.baseUrl;
  process.env.PERSONAL_ZALO_CHATBOT_SECRET = deployment.secret;
  let cancelled = false;
  const body = new ReadableStream<Uint8Array>({
    start(stream) {
      stream.enqueue(new Uint8Array((64 << 20) + 1));
    },
    cancel() {
      cancelled = true;
    },
  });
  t.mock.method(globalThis, 'fetch', async () => new Response(body));
  assert.equal(await requestPersonalZaloChatbotReply(account, message(Date.now())), null);
  assert.equal(cancelled, true);
});

test('buildChatbotRequest says when staff last wrote by hand in a 1:1 chat', () => {
  const now = Date.now();
  const manualReplyAt = new Date(now - 60_000).toISOString();
  const answered = { ...account, manualChatbotRepliesAt: { 'user:20002': manualReplyAt, 'group:50005': manualReplyAt } };
  const read = (record: GatewayAccountRecord, incoming = message(now)) => JSON.parse(buildChatbotRequest(record, incoming, deployment, now)!.body);
  assert.equal(read(answered).manual_reply_at, manualReplyAt);
  assert.equal(read(account).manual_reply_at, undefined);
  assert.equal(read({ ...answered, manualChatbotRepliesAt: { 'user:90009': manualReplyAt } }).manual_reply_at, undefined);
  assert.equal(read(answered, { ...message(now), threadType: 'group', threadId: '50005' }).manual_reply_at, undefined);
});

test('buildChatbotRequest sends the thread so far, staff replies included', () => {
  const now = Date.parse('2026-11-26T06:00:00.000Z');
  const at = (minutes: number) => new Date(now - minutes * 60_000).toISOString();
  const record = (id: string, minutes: number, extra: Partial<GatewayAccountRecord['threads'][string]['messages'][string]>) => ({
    externalId: id, senderType: 'customer' as const, senderName: 'Khách hàng', content: '', contentType: 'text',
    attachments: [], sentAt: at(minutes), rawData: { sender_uid: '20002' }, ...extra,
  });
  const messages = {
    old: record('old', 25 * 60, { content: 'tin hôm qua' }),
    legacyOldPhoto: record('legacyOldPhoto', 11, {
      contentType: 'image',
      content: JSON.stringify({ description: 'ảnh cũ', thumb: 'https://photo.zdn.vn/old.jpg' }),
    }),
    q: record('q', 10, { content: 'Mũ FF399 size L còn không?' }),
    staff: record('staff', 8, { senderType: 'agent', senderName: 'Tư vấn', content: 'Dạ còn ạ, giá 1.2tr', rawData: { sender_uid: '10001' } }),
    gone: record('gone', 7, { content: 'đã thu hồi', deletedAt: at(6) }),
    photo: record('photo', 6, {
      contentType: 'image', content: JSON.stringify({ description: 'ảnh phiếu xuất kho' }),
      attachments: [{ type: 'image', url: 'https://photo.zdn.vn/context.jpg' }],
    }),
    photoNoCaption: record('photoNoCaption', 5, {
      contentType: 'image', content: JSON.stringify({ thumb: 'https://photo.zdn.vn/no-caption.jpg' }),
      attachments: [],
    }),
    otherPhoto: record('otherPhoto', 4.75, {
      contentType: 'image', content: JSON.stringify({ description: 'ảnh của người khác' }),
      attachments: [{ type: 'image', url: 'https://photo.zdn.vn/other-sender.jpg' }],
      rawData: { sender_uid: '90009' },
    }),
    rich: record('rich', 4.5, { contentType: 'rich', content: '{"a":1}' }),
    long: record('long', 4, { content: 'a'.repeat(600) }),
    '30003': record('30003', 0, { content: 'Xin chào' }),
  };
  const withThread: GatewayAccountRecord = {
    ...account,
    threads: { 'user:20002': {
      externalId: '20002', threadType: 'user', externalUserId: '20002', customerName: 'Khách hàng', lastMessageAt: at(0),
      metadata: {}, messages,
      messageOrder: [
        'staff', 'long', '30003', 'q', 'gone', 'photo', 'photoNoCaption', 'otherPhoto', 'rich', 'legacyOldPhoto', 'old',
      ],
      pending: false,
    } },
  };
  const payload = JSON.parse(buildChatbotRequest(withThread, message(now), deployment, now)!.body);
  assert.deepEqual(payload.recent_messages.map((m: { message_id: string }) => m.message_id),
    ['legacyOldPhoto', 'q', 'staff', 'photo', 'photoNoCaption', 'otherPhoto', 'long']);
  assert.equal(payload.recent_messages[0].image_attachments, undefined);
  assert.deepEqual(payload.recent_messages[2], {
    message_id: 'staff', sender_id: '10001', sender_name: 'Tư vấn', from_account: true,
    text: 'Dạ còn ạ, giá 1.2tr', sent_at: at(8),
  });
  assert.equal(payload.recent_messages[3].text, 'ảnh phiếu xuất kho');
  assert.deepEqual(payload.recent_messages[3].image_attachments, [{ url: 'https://photo.zdn.vn/context.jpg' }]);
  assert.equal(payload.recent_messages[4].text, '[ảnh]');
  assert.deepEqual(payload.recent_messages[4].image_attachments, [{ url: 'https://photo.zdn.vn/no-caption.jpg' }]);
  assert.equal(payload.recent_messages[5].text, 'ảnh của người khác');
  assert.equal(payload.recent_messages[5].image_attachments, undefined);
  assert.equal(payload.recent_messages[6].text.length, 501);

  // The context stays small enough for CQA's request limit, newest kept.
  const longImageURL = (id: number) => `https://photo.zdn.vn/${'x'.repeat(1_900)}-${id}.jpg`;
  const many = Object.fromEntries(Array.from({ length: 40 }, (_, i) =>
    [`m${i}`, record(`m${i}`, 60 - i, i >= 36 ? {
      content: 'ữ'.repeat(490), contentType: 'image',
      attachments: [{ type: 'image', url: longImageURL(i) }],
    } : { content: 'ữ'.repeat(490) })]));
  const big = { ...withThread, threads: { 'user:20002': { ...withThread.threads['user:20002']!, messages: many, messageOrder: Object.keys(many) } } };
  const bigRequest = buildChatbotRequest(big, { ...message(now), content: 'ữ'.repeat(2_000) }, deployment, now)!;
  const recent = JSON.parse(bigRequest.body).recent_messages;
  assert.ok(recent.length >= 3 && recent.at(-1).message_id === 'm39');
  assert.ok(Buffer.byteLength(bigRequest.body) < 16 << 10);

  // A thread with nothing before the current message sends no context.
  assert.equal(JSON.parse(buildChatbotRequest(account, message(now), deployment, now)!.body).recent_messages, undefined);
});

test('catalog image trial projects only recent same-customer and account-sent images for the matching tenant', (t) => {
  const previousCatalogTenantID = process.env.CATALOG_IMAGE_TENANT_ID;
  t.after(() => {
    if (previousCatalogTenantID === undefined) delete process.env.CATALOG_IMAGE_TENANT_ID;
    else process.env.CATALOG_IMAGE_TENANT_ID = previousCatalogTenantID;
  });

  const now = Date.parse('2026-11-26T06:00:00.000Z');
  const at = (minutes: number) => new Date(now - minutes * 60_000).toISOString();
  const imageRecord = (
    id: string,
    minutes: number,
    senderType: 'customer' | 'agent',
    senderUID: string,
  ) => ({
    externalId: id,
    senderType,
    senderName: senderType === 'agent' ? 'Tư vấn' : 'Khách hàng',
    content: JSON.stringify({ description: id }),
    contentType: 'image',
    attachments: [{ type: 'image' as const, url: `https://photo.zdn.vn/${id}.jpg` }],
    sentAt: at(minutes),
    rawData: { sender_uid: senderUID },
  });
  const messages = {
    sameCustomer: imageRecord('same-customer', 40, 'customer', '20002'),
    staff: imageRecord('staff-photo', 120, 'agent', '10001'),
    boundary: imageRecord('six-hours', 360, 'customer', '20002'),
    tooOld: imageRecord('too-old', 361, 'customer', '20002'),
    otherCustomer: imageRecord('other-customer', 30, 'customer', '90009'),
  };
  const withThread: GatewayAccountRecord = {
    ...account,
    threads: { 'user:20002': {
      externalId: '20002',
      threadType: 'user',
      externalUserId: '20002',
      customerName: 'Khách hàng',
      lastMessageAt: at(0),
      metadata: {},
      messages,
      messageOrder: Object.keys(messages),
      pending: false,
    } },
  };
  type ProjectedRecentMessage = {
    message_id: string;
    image_attachments?: Array<{ url: string }>;
    catalog_image_attachments?: Array<{ url: string }>;
  };
  const recentByID = (): Map<string, ProjectedRecentMessage> => new Map(
    JSON.parse(buildChatbotRequest(withThread, message(now), deployment, now)!.body)
      .recent_messages.map((entry: ProjectedRecentMessage) => [entry.message_id, entry]),
  );

  delete process.env.CATALOG_IMAGE_TENANT_ID;
  assert.ok([...recentByID().values()].every((entry) => entry.catalog_image_attachments === undefined));

  process.env.CATALOG_IMAGE_TENANT_ID = 'another-tenant';
  assert.ok([...recentByID().values()].every((entry) => entry.catalog_image_attachments === undefined));

  process.env.CATALOG_IMAGE_TENANT_ID = account.tenantId;
  const enabled = recentByID();
  assert.deepEqual(enabled.get('sameCustomer')?.catalog_image_attachments,
    [{ url: 'https://photo.zdn.vn/same-customer.jpg' }]);
  assert.deepEqual(enabled.get('staff')?.catalog_image_attachments,
    [{ url: 'https://photo.zdn.vn/staff-photo.jpg' }]);
  assert.deepEqual(enabled.get('boundary')?.catalog_image_attachments,
    [{ url: 'https://photo.zdn.vn/six-hours.jpg' }]);
  assert.equal(enabled.get('tooOld')?.catalog_image_attachments, undefined);
  assert.equal(enabled.get('otherCustomer')?.catalog_image_attachments, undefined);
  assert.equal(enabled.get('sameCustomer')?.image_attachments, undefined);
  assert.equal(enabled.get('staff')?.image_attachments, undefined);
});
