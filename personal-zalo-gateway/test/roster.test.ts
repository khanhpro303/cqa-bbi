import assert from 'node:assert/strict';
import { createHmac, randomBytes } from 'node:crypto';
import test from 'node:test';
import type { GatewayAccountRecord } from '../src/types.js';
import { captureRoster, probeRoster, pushFriendAdded, pushGroupJoined, pushRosterSnapshot } from '../src/zalo/roster.js';

const account: GatewayAccountRecord = {
  id: 'local-account', tenantId: 'tenant', channelId: 'channel', accountExternalId: '10001',
  importEndpoint: 'https://historical-import.invalid/api/internal/imports/personal-zalo',
  importSecret: 'channel-secret', zaloUid: '10001', displayName: 'Bot', status: 'connected',
  createdAt: '', updatedAt: '', threads: {},
};

type Api = Parameters<typeof captureRoster>[0];

test('roster distinguishes IDs across threads and includes a Zalo group name', async () => {
  const api = {
    getAllFriends: async () => [{ userId: '20001', displayName: 'Bạn' }, { userId: '20001', displayName: 'Bạn' }],
    getAllGroups: async () => ({ gridVerMap: { '20001': '1' } }),
    getGroupInfo: async (ids: string[]) => {
      assert.deepEqual(ids, ['20001']);
      return { gridInfoMap: { '20001': { name: 'Nhóm', globalId: 'GLOBALGROUP20001' } } };
    },
  } as unknown as Api;
  const snapshot = await captureRoster(api, account, new Map(), new Map());
  assert.equal(new Date(snapshot.captured_at).toISOString(), snapshot.captured_at);
  assert.deepEqual(snapshot.entries, [
    { thread_type: 'user', thread_id: '20001', display_name: 'Bạn' },
    { thread_type: 'group', thread_id: '20001', display_name: 'Nhóm', global_id: 'GLOBALGROUP20001' },
  ]);
});

test('roster learns the global ID of every group, a batch at a time', async () => {
  const ids = Array.from({ length: 60 }, (_, index) => String(30_001 + index));
  const silent = new Set(ids.slice(0, 5));
  const asked: string[][] = [];
  const api = {
    getAllFriends: async () => [],
    getAllGroups: async () => ({ gridVerMap: Object.fromEntries(ids.map((id) => [id, '1'])) }),
    getGroupInfo: async (batch: string[]) => {
      asked.push(batch);
      return { gridInfoMap: Object.fromEntries(batch.map((id) => [id, { name: `Nhóm ${id}`, globalId: silent.has(id) ? '' : `GLOBAL${id}` }])) };
    },
  } as unknown as Api;
  const seen = { ...account, threads: { 'group:30060': { customerName: 'Nhóm 30060', globalId: 'GLOBALFROMCHAT' } } } as unknown as GatewayAccountRecord;
  const names = new Map<string, string>();
  const globals = new Map<string, string>();
  const globalIds = async () => (await captureRoster(api, seen, names, globals)).entries.map((entry) => entry.global_id);
  assert.equal((await globalIds()).filter(Boolean).length, 46);
  const second = await globalIds();
  // The rest comes before the groups Zalo gave no global ID for.
  assert.deepEqual(asked[1], [...ids.slice(50, 59), ...silent]);
  assert.deepEqual(second.slice(0, 6), [undefined, undefined, undefined, undefined, undefined, 'GLOBAL30006']);
  assert.equal(second[59], 'GLOBALFROMCHAT');
  silent.clear();
  assert.ok((await globalIds()).every(Boolean));
  await globalIds();
  assert.equal(asked.length, 3, 'a known group is not asked about again');
});

test('only a complete empty response is safe to treat as an empty roster', async () => {
  const api = {
    getAllFriends: async () => [],
    getAllGroups: async () => ({ gridVerMap: {} }),
  } as unknown as Api;
  assert.deepEqual((await captureRoster(api, account, new Map(), new Map())).entries, []);
  await assert.rejects(captureRoster({
    ...api, getAllGroups: async () => ({}) as Awaited<ReturnType<Api['getAllGroups']>>,
  }, account, new Map(), new Map()), /invalid_zalo_roster_response/);
});

test('probe and push each use a fresh request ID and both valid signatures', async (t) => {
  const deployment = { baseUrl: 'http://app:8080', secret: randomBytes(32).toString('hex') };
  const requestIDs = new Set<string>();
  let enabled = false;
  const request = t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.equal(url, 'http://app:8080/api/internal/imports/personal-zalo/roster');
    const headers = new Headers(init.headers);
    const body = String(init.body);
    const payload = JSON.parse(body);
    const requestID = headers.get('X-CQA-Request-Id')!;
    const timestamp = headers.get('X-CQA-Timestamp')!;
    const digest = (key: string) => createHmac('sha256', key).update(`${timestamp}.${requestID}.${body}`).digest('hex');
    assert.equal(headers.get('X-CQA-Signature'), digest(account.importSecret));
    assert.equal(headers.get('X-CQA-Chatbot-Signature'), digest(deployment.secret));
    assert.equal(payload.request_id, requestID);
    assert.equal(payload.account_external_id, account.accountExternalId);
    assert.ok(!requestIDs.has(requestID));
    requestIDs.add(requestID);
    if (payload.check_only) {
      assert.equal(payload.entries, undefined);
      return new Response(null, { status: enabled ? 200 : 204 });
    }
    assert.deepEqual(payload.entries, []);
    return new Response(null, { status: 204 });
  });
  assert.equal(await probeRoster(account, deployment), false);
  enabled = true;
  assert.equal(await probeRoster(account, deployment), true);
  await pushRosterSnapshot(account, { account_external_id: account.accountExternalId, captured_at: new Date().toISOString(), entries: [] }, deployment);
  assert.equal(request.mock.callCount(), 3);
});

test('friend-added delta uses the dedicated endpoint and both valid signatures', async (t) => {
  const deployment = { baseUrl: 'http://app:8080', secret: randomBytes(32).toString('hex') };
  const observedAt = new Date().toISOString();
  const request = t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.equal(url, 'http://app:8080/api/internal/imports/personal-zalo/roster/friend-added');
    const headers = new Headers(init.headers);
    const body = String(init.body);
    const payload = JSON.parse(body);
    const requestID = headers.get('X-CQA-Request-Id')!;
    const timestamp = headers.get('X-CQA-Timestamp')!;
    const digest = (key: string) => createHmac('sha256', key).update(`${timestamp}.${requestID}.${body}`).digest('hex');
    assert.equal(headers.get('X-CQA-Signature'), digest(account.importSecret));
    assert.equal(headers.get('X-CQA-Chatbot-Signature'), digest(deployment.secret));
    assert.deepEqual(payload, {
      request_id: requestID,
      tenant_id: account.tenantId,
      channel_id: account.channelId,
      account_external_id: account.accountExternalId,
      friend_id: '20002',
      observed_at: observedAt,
    });
    return new Response(null, { status: 204 });
  });

  await pushFriendAdded(account, '20002', observedAt, deployment);
  assert.equal(request.mock.callCount(), 1);
  await assert.rejects(pushFriendAdded(account, '20002oops', observedAt, deployment), /invalid_zalo_friend_added/);
  assert.equal(request.mock.callCount(), 1);
});

test('group-joined delta uses the dedicated endpoint and both valid signatures', async (t) => {
  const deployment = { baseUrl: 'http://app:8080', secret: randomBytes(32).toString('hex') };
  const observedAt = new Date().toISOString();
  const request = t.mock.method(globalThis, 'fetch', async (url: string, init: RequestInit) => {
    assert.equal(url, 'http://app:8080/api/internal/imports/personal-zalo/roster/group-joined');
    const headers = new Headers(init.headers);
    const body = String(init.body);
    const payload = JSON.parse(body);
    const requestID = headers.get('X-CQA-Request-Id')!;
    const timestamp = headers.get('X-CQA-Timestamp')!;
    const digest = (key: string) => createHmac('sha256', key).update(`${timestamp}.${requestID}.${body}`).digest('hex');
    assert.equal(headers.get('X-CQA-Signature'), digest(account.importSecret));
    assert.equal(headers.get('X-CQA-Chatbot-Signature'), digest(deployment.secret));
    assert.deepEqual(payload, {
      request_id: requestID,
      tenant_id: account.tenantId,
      channel_id: account.channelId,
      account_external_id: account.accountExternalId,
      group_id: '30003',
      display_name: 'Nhóm mới',
      observed_at: observedAt,
    });
    return new Response(null, { status: 204 });
  });

  await pushGroupJoined(account, '30003', 'Nhóm mới', observedAt, deployment);
  assert.equal(request.mock.callCount(), 1);
  await assert.rejects(pushGroupJoined(account, 'bad-group', undefined, observedAt, deployment), /invalid_zalo_group_joined/);
  await assert.rejects(pushGroupJoined(account, '30003', ' ', observedAt, deployment), /invalid_zalo_group_joined/);
  assert.equal(request.mock.callCount(), 1);
});
