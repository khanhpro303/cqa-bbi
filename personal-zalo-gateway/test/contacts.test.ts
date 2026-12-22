import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import Fastify from 'fastify';
import { GatewayStore } from '../src/store/file-store.js';
import { findContacts, groupContacts, readAccountContacts, type ContactAPI } from '../src/zalo/contacts.js';

const adminSecret = 'contacts-route-secret-at-least-32-bytes-long';
process.env.PERSONAL_ZALO_GATEWAY_ADMIN_SECRET = adminSecret;
const { registerAccountRoutes } = await import('../src/routes/accounts.js');
const { ZaloAccountPool } = await import('../src/zalo/account-pool.js');

const friends = [
  { userId: '21', displayName: 'Kho Đức', zaloName: 'Trần Đức', avatar: 'https://zalo.test/21.jpg' },
  { userId: '22', displayName: 'Lâm Khải', zaloName: 'Lâm Khải' },
  { userId: '11', displayName: 'Chính tài khoản này' },
  { userId: 'not-an-id', displayName: 'Bỏ qua' },
];

function api(overrides: Partial<ContactAPI> = {}): ContactAPI {
  return {
    getAllFriends: async () => friends,
    getFriendRecommendations: async () => ({ recommItems: [
      { recommItemType: 1, dataInfo: { userId: '31', displayName: 'Lời mời cũ', recommType: 2, recommTime: 10 } },
      { recommItemType: 1, dataInfo: { userId: '32', displayName: 'Lời mời mới', recommType: 2, recommTime: 20 } },
      { recommItemType: 1, dataInfo: { userId: '33', displayName: 'Có thể bạn quen', recommType: 1, recommTime: 30 } },
    ] }),
    getSentFriendRequest: async () => ({ 41: { userId: '41', zaloName: 'Đã mời' }, 22: { userId: '22', zaloName: 'Lâm Khải' } }),
    ...overrides,
  };
}

test('reads friends and friend requests, not Zalo suggestions, and keeps every source of a person', async () => {
  const snapshot = await readAccountContacts(api(), '11');
  assert.deepEqual(snapshot.sources, { request_received: 'ready', request_sent: 'ready', friend: 'ready' });
  assert.deepEqual(snapshot.contacts, [
    { id: '32', name: 'Lời mời mới', sources: ['request_received'] },
    { id: '31', name: 'Lời mời cũ', sources: ['request_received'] },
    { id: '22', name: 'Lâm Khải', sources: ['request_sent', 'friend'] },
    { id: '41', name: 'Đã mời', sources: ['request_sent'] },
    { id: '21', name: 'Kho Đức (Trần Đức)', avatar: 'https://zalo.test/21.jpg', sources: ['friend'] },
  ]);
});

test('one unavailable source does not hide the others, and no sent request is not a failure', async () => {
  const noneSent = Object.assign(new Error('none'), { code: 112 });
  const snapshot = await readAccountContacts(api({
    getFriendRecommendations: async () => { throw new Error('offline'); },
    getSentFriendRequest: async () => { throw noneSent; },
  }), '11');
  assert.deepEqual(snapshot.sources, { request_received: 'unavailable', request_sent: 'ready', friend: 'ready' });
  assert.deepEqual(snapshot.contacts.map(({ id }) => id), ['21', '22']);

  const offline = async () => { throw new Error('offline'); };
  await assert.rejects(readAccountContacts(api({
    getAllFriends: offline, getFriendRecommendations: offline, getSentFriendRequest: offline,
  }), '11'), /zalo_contacts_unavailable/);
  // An unexpected reply is a failure, not an account without friends.
  assert.equal((await readAccountContacts(api({ getAllFriends: async () => ({}) }), '11')).sources.friend, 'unavailable');
});

test('search ignores Vietnamese marks and word order, and matches a Zalo ID only in full', async () => {
  const snapshot = await readAccountContacts(api(), '11');
  const found = (search?: string, limit = 30) => findContacts(snapshot, { search, limit }).contacts.map(({ id }) => id);
  assert.deepEqual(found('duc kho'), ['21']);
  assert.deepEqual(found('TRẦN'), ['21']);
  assert.deepEqual(found('lam khai'), ['22']);
  assert.deepEqual(found('22'), ['22']);
  assert.deepEqual(found('2'), []);
  assert.equal(found('  ').length, 5);
  assert.deepEqual(findContacts(snapshot, { sources: ['request_received', 'request_sent'], limit: 30 }).contacts
    .map(({ id }) => id), ['32', '31', '22', '41']);
  assert.deepEqual(findContacts(snapshot, { id: '41', limit: 1 }).contacts.map(({ id }) => id), ['41']);
  const page = findContacts(snapshot, { limit: 2 });
  assert.deepEqual([page.contacts.length, page.total], [2, 5]);
});

test('group members exclude the account itself, and a hidden member list is unavailable', () => {
  const group = { group_id: '100', total: 3, captured_at: '2026-12-22T00:00:00.000Z', status: 'partial' as const };
  assert.deepEqual(groupContacts({ account_external_id: '11', groups: [{ ...group, members: [
    { id: '11', name: 'Bot' }, { id: '51', name: 'Khách im lặng', avatar: 'https://zalo.test/51.jpg' },
  ] }] }), {
    account_external_id: '11', captured_at: group.captured_at, sources: { group_member: 'partial' },
    contacts: [{ id: '51', name: 'Khách im lặng', avatar: 'https://zalo.test/51.jpg', sources: ['group_member'] }],
  });
  assert.throws(() => groupContacts({ account_external_id: '11', groups: [group] }), /zalo_contacts_unavailable/);
});

test('contacts are read once per account, retried only after a delay, and refused when disconnected', async (context) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-contacts-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const saved = await store.saveAccount({
    tenantId: 'tenant-1', channelId: 'channel-1', importEndpoint: 'http://app/import',
    importSecret: 'secret', accountExternalId: '11', displayName: 'Account',
  });
  await store.setAccountRuntime(saved.id, { status: 'connected', zaloUid: '11' });
  let now = Date.now();
  context.mock.method(Date, 'now', () => now);
  let reads = 0;
  let offline = false;
  const read = async <T>(value: T): Promise<T> => {
    if (offline) throw new Error('offline');
    return value;
  };
  const instance = { generation: 1, zalo: {}, status: 'connected', api: {
    getAllFriends: () => { reads += 1; return read(friends); },
    getFriendRecommendations: () => read({ recommItems: [] }),
    getSentFriendRequest: () => read({}),
  } };
  const pool = new ZaloAccountPool(store);
  (pool as unknown as { instances: Map<string, unknown> }).instances.set(saved.id, instance);
  try {
    const search = (extra = {}) => pool.getContacts(saved.id, { limit: 30, ...extra });
    const [first, second] = await Promise.all([search({ search: 'duc' }), search({ search: 'lam' })]);
    assert.deepEqual([first.contacts[0]?.id, second.contacts[0]?.id, reads], ['21', '22', 1]);
    await search({ refresh: true });
    assert.equal(reads, 1);
    now += 31_000;
    await search();
    assert.equal(reads, 1);
    await search({ refresh: true });
    assert.equal(reads, 2);

    offline = true;
    now += 6 * 60_000;
    await assert.rejects(search(), /zalo_contacts_unavailable/);
    await assert.rejects(search(), /zalo_contacts_unavailable/);
    assert.equal(reads, 3);
    offline = false;
    now += 31_000;
    assert.equal((await search()).total, 2);
    assert.equal(reads, 4);

    instance.status = 'disconnected';
    await assert.rejects(search(), /account_not_connected/);
  } finally {
    await pool.shutdown(0);
    await fs.rm(dir, { recursive: true, force: true });
  }
});

test('contacts route authenticates, validates and forwards the query', async () => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-contacts-route-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant-1', channelId: 'channel-1', importEndpoint: 'http://app/import',
    importSecret: 'secret', accountExternalId: '11', displayName: 'Account',
  });
  const calls: unknown[] = [];
  let failure = '';
  const app = Fastify({ logger: false });
  await registerAccountRoutes(app, { store, syncService: {} as never, pool: {
    getContacts: async (_id: string, query: unknown) => {
      if (failure) throw new Error(failure);
      calls.push(query);
      return { account_external_id: '11', contacts: [], total: 0 };
    },
  } as never });
  const url = `/api/v1/accounts/${account.id}/contacts`;
  const headers = { authorization: `Bearer ${adminSecret}` };
  const status = async (query = '') => (await app.inject({ url: url + query, headers })).statusCode;
  try {
    assert.equal((await app.inject({ url })).statusCode, 401);
    assert.equal((await app.inject({ url: '/api/v1/accounts/missing/contacts', headers })).statusCode, 404);
    for (const query of ['?id=x', '?group_id=1,2', '?limit=0', '?limit=101', '?refresh=true', '?sources=', '?sources=friend,stranger', '?q=a&q=b', `?q=${'a'.repeat(257)}`]) {
      assert.equal(await status(query), 400, query);
    }
    assert.equal(await status('?q=An&group_id=100&sources=friend,request_sent&refresh=1&limit=5'), 200);
    assert.equal(await status('?id=21'), 200);
    assert.deepEqual(calls, [
      { search: 'An', id: undefined, groupId: '100', sources: ['friend', 'request_sent'], refresh: true, limit: 5 },
      { search: undefined, id: '21', groupId: undefined, sources: undefined, refresh: false, limit: 30 },
    ]);
    failure = 'account_not_connected';
    assert.equal(await status(), 409);
    failure = 'secret upstream detail';
    const unavailable = await app.inject({ url, headers });
    assert.equal(unavailable.statusCode, 503);
    assert.deepEqual(unavailable.json(), { error: 'zalo_contacts_unavailable' });
  } finally {
    await app.close();
    await fs.rm(dir, { recursive: true, force: true });
  }
});
