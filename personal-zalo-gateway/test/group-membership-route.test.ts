import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import Fastify from 'fastify';
import { GatewayStore } from '../src/store/file-store.js';

const adminSecret = 'group-membership-route-secret-at-least-32-bytes';
process.env.PERSONAL_ZALO_GATEWAY_ADMIN_SECRET = adminSecret;
const { registerAccountRoutes } = await import('../src/routes/accounts.js');

test('group membership route authenticates, validates and forwards a bounded request', async () => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-group-route-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const account = await store.saveAccount({
    tenantId: 'tenant-1', channelId: 'channel-1', importEndpoint: 'http://app/import',
    importSecret: 'secret', accountExternalId: '11', displayName: 'Account',
  });
  const calls: unknown[][] = [];
  const app = Fastify({ logger: false });
  await registerAccountRoutes(app, {
    store,
    syncService: {} as never,
    pool: {
      getGroupMemberships: async (...args: unknown[]) => {
        calls.push(args);
        return { account_external_id: '11', groups: [] };
      },
    } as never,
  });
  const url = `/api/v1/accounts/${account.id}/group-memberships`;
  const headers = { authorization: `Bearer ${adminSecret}` };
  try {
    assert.equal((await app.inject({ url: `${url}?ids=100` })).statusCode, 401);
    for (const query of ['', '?ids=x', '?ids=100&ids=200', '?ids=100&details=0', '?ids=100&members=0',
      '?ids=100&details=1&details=1', '?ids=100&members=1&members=1', '?ids=100&details=1&members=1',
      '?ids=100,200&details=1', `?ids=${Array.from({ length: 21 }, (_, i) => i + 1).join(',')}`]) {
      const response = await app.inject({ url: url + query, headers });
      assert.equal(response.statusCode, 400, query);
    }
    assert.equal((await app.inject({ url: `${url}?ids=200,100,100`, headers })).statusCode, 200);
    assert.equal((await app.inject({ url: `${url}?ids=100&details=1`, headers })).statusCode, 200);
    assert.equal((await app.inject({ url: `${url}?ids=200,100&members=1`, headers })).statusCode, 200);
    assert.deepEqual(calls, [
      [account.id, ['100', '200'], false],
      [account.id, ['100'], true],
      [account.id, ['100', '200'], false, true],
    ]);
  } finally {
    await app.close();
    await fs.rm(dir, { recursive: true, force: true });
  }
});
