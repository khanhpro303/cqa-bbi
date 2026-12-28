import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test, { type TestContext } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { GatewayStore } from '../src/store/file-store.js';
import { LivePush } from '../src/sync/live-push.js';
import type { IncomingGatewayMessage } from '../src/types.js';

async function setup(t: TestContext, answer: () => Response) {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-live-'));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({ tenantId: 't', channelId: 'c', importEndpoint: 'http://cqa.test/import', importSecret: 's', accountExternalId: '1' });
  const sent: any[] = [];
  t.mock.method(globalThis, 'fetch', async (_url: unknown, init?: RequestInit) => {
    const body = JSON.parse(String(init?.body));
    sent.push(body);
    const refused = answer();
    if (refused.status !== 202) return refused;
    const messages = body.conversations.flatMap((c: any) => c.messages).length;
    return Response.json({ request_id: body.request_id, conversations: body.conversations.length,
      messages_processed: messages, messages_inserted: messages, messages_deduplicated: 0 }, { status: 202 });
  });
  const push = new LivePush(1_000);
  t.after(() => push.stop());
  store.onLiveRecorded = (batch) => push.add(batch);
  const message = (msgId: string, threadId = '20', extra: Partial<IncomingGatewayMessage> = {}): IncomingGatewayMessage => ({
    senderUid: '7', senderName: 'An', content: `tin ${msgId}`, contentType: 'text', msgId, timestamp: Date.now(), isSelf: false,
    threadId, threadType: 'group', groupName: 'Nhóm', ...extra,
  });
  return { store, account, sent, message };
}

test('new messages reach CQA at once, and the scheduled import still has them', async (t) => {
  const { store, account, sent, message } = await setup(t, () => new Response(null, { status: 202 }));
  await store.recordIncomingMessage(account.id, message('1'));
  await store.recordIncomingMessage(account.id, message('2'));
  await store.recordIncomingMessage(account.id, message('3', '30'));
  await store.recordIncomingMessage(account.id, message('1')); // seen before
  await store.recordIncomingMessage(account.id, message('4', '20'), false, true); // history
  await delay(700);
  assert.equal(sent.length, 1);
  assert.equal(sent[0].live, true);
  assert.deepEqual(sent[0].conversations.map((c: any) => [c.conversation.external_id, c.messages.map((m: any) => m.external_id)]),
    [['20', ['1', '2']], ['30', ['3']]]);
  const waiting = await store.nextSyncBatch(account.id, 10, 10);
  assert.equal(waiting?.conversations.flatMap((c) => c.messages).length, 4);
});

test('a channel that refuses is left alone for a while', async (t) => {
  const { store, account, sent, message } = await setup(t, () => Response.json({ error: 'channel_is_inactive' }, { status: 403 }));
  await store.recordIncomingMessage(account.id, message('1'));
  await delay(700);
  await store.recordIncomingMessage(account.id, message('2'));
  await delay(700);
  assert.equal(sent.length, 1);
});
