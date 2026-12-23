import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import Fastify from 'fastify';
import { GatewayStore } from '../src/store/file-store.js';

const adminSecret = 'profiles-route-secret-at-least-32-bytes-long';
process.env.PERSONAL_ZALO_GATEWAY_ADMIN_SECRET = adminSecret;
const { registerAccountRoutes } = await import('../src/routes/accounts.js');
const { ZaloAccountPool } = await import('../src/zalo/account-pool.js');

async function connectedAccount() {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-profiles-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant-1', channelId: 'channel-1', importEndpoint: 'http://app/import',
    importSecret: 'secret', accountExternalId: '11', displayName: 'Account',
  });
  await store.setAccountRuntime(account.id, { status: 'connected', zaloUid: '11' });
  return { store, account, cleanup: () => fs.rm(dir, { recursive: true, force: true }) };
}

test('profiles are read from Zalo once, in batches, and survive an outage', async (context) => {
  const { store, account, cleanup } = await connectedAccount();
  let now = Date.now();
  context.mock.method(Date, 'now', () => now);
  const calls: string[][] = [];
  let offline = false;
  const instance = { generation: 1, zalo: {}, status: 'connected', api: {
    getGroupMembersInfo: async (ids: string[]) => {
      calls.push(ids);
      if (offline) throw new Error('offline');
      return { profiles: {
        ...(ids.includes('22') && { '22_0': { displayName: ' Anh Tư ', avatar: 'https://zalo.test/22.jpg' } }),
        '99_0': { displayName: 'Không ai hỏi' },
      } };
    },
  } };
  const pool = new ZaloAccountPool(store);
  (pool as unknown as { instances: Map<string, unknown> }).instances.set(account.id, instance);
  const known = [{ id: '22', name: 'Anh Tư', avatar: 'https://zalo.test/22.jpg' }];
  try {
    const [first, second] = await Promise.all([pool.getProfiles(account.id, ['22', '33']), pool.getProfiles(account.id, ['33', '22'])]);
    assert.deepEqual(first, { account_external_id: '11', profiles: known });
    assert.deepEqual(second.profiles, known);
    // Either of the two may reach Zalo first.
    assert.deepEqual(calls.map((ids) => [...ids].sort()), [['22', '33']]);

    // Only the person Zalo did not describe is asked for again, after a pause.
    await pool.getProfiles(account.id, ['22', '33']);
    assert.equal(calls.length, 1);
    now += 31_000;
    await pool.getProfiles(account.id, ['22', '33']);
    assert.deepEqual(calls[1], ['33']);

    offline = true;
    now += 7 * 60 * 60_000;
    assert.deepEqual((await pool.getProfiles(account.id, ['22'])).profiles, known);
    await pool.getProfiles(account.id, ['22']);
    assert.equal(calls.length, 3);

    offline = false;
    now += 31_000;
    calls.length = 0;
    await pool.getProfiles(account.id, Array.from({ length: 90 }, (_, index) => String(1000 + index)));
    assert.deepEqual(calls.map((ids) => ids.length), [40, 40, 10]);

    instance.status = 'disconnected';
    await assert.rejects(pool.getProfiles(account.id, ['22']), /account_not_connected/);
  } finally {
    await pool.shutdown(0);
    await cleanup();
  }
});

test('profiles route authenticates, validates and forwards unique IDs', async () => {
  const { store, account, cleanup } = await connectedAccount();
  const calls: string[][] = [];
  let failure = '';
  const app = Fastify({ logger: false });
  await registerAccountRoutes(app, { store, syncService: {} as never, pool: {
    getProfiles: async (_id: string, ids: string[]) => {
      if (failure) throw new Error(failure);
      calls.push(ids);
      return { account_external_id: '11', profiles: [] };
    },
  } as never });
  const url = `/api/v1/accounts/${account.id}/profiles`;
  const headers = { authorization: `Bearer ${adminSecret}` };
  const status = async (query: string) => (await app.inject({ url: url + query, headers })).statusCode;
  try {
    assert.equal((await app.inject({ url: `${url}?ids=22` })).statusCode, 401);
    assert.equal((await app.inject({ url: '/api/v1/accounts/missing/profiles?ids=22', headers })).statusCode, 404);
    for (const query of ['', '?ids=', '?ids=x', '?ids=22,', '?ids=22&ids=33',
      `?ids=${Array.from({ length: 101 }, (_, index) => index + 1).join(',')}`]) {
      assert.equal(await status(query), 400, query);
    }
    assert.equal(await status('?ids=22,33,22'), 200);
    assert.deepEqual(calls, [['22', '33']]);
    failure = 'account_not_connected';
    assert.equal(await status('?ids=22'), 409);
    failure = 'secret upstream detail';
    const unavailable = await app.inject({ url: `${url}?ids=22`, headers });
    assert.deepEqual([unavailable.statusCode, unavailable.json()], [503, { error: 'zalo_profiles_unavailable' }]);
  } finally {
    await app.close();
    await cleanup();
  }
});
