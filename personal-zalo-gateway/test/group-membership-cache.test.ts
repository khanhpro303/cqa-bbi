import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { GatewayStore } from '../src/store/file-store.js';
import { ZaloAccountPool } from '../src/zalo/account-pool.js';

test('connected reads are cached and a temporary outage returns only bounded stale totals', async (context) => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'pzgw-group-cache-'));
  const store = new GatewayStore(path.join(dir, 'state.json'));
  await store.init();
  const saved = await store.saveAccount({
    tenantId: 'tenant-1', channelId: 'channel-1', importEndpoint: 'http://app/import',
    importSecret: 'secret', accountExternalId: '11', displayName: 'Account',
  });
  await store.setAccountRuntime(saved.id, { status: 'connected', zaloUid: '11' });
  let now = Date.now();
  context.mock.method(Date, 'now', () => now);
  let calls = 0;
  let restricted = false;
  const api = {
    getAllGroups: async () => ({ gridVerMap: { '100': 1, '200': 1 } }),
    getGroupInfo: async () => {
      calls += 1;
      return { gridInfoMap: {
        '100': {
          groupId: '100', totalMember: 2, memberIds: ['11', '22'],
          currentMems: [{ id: '11', displayName: 'Account' }, { id: '22', displayName: 'Customer' }],
          memVerList: ['11_0', '22_0'],
          hasMoreMember: 0, setting: { lockViewMember: restricted ? 1 : 0 },
        },
        '200': { groupId: '200', totalMember: 1, memVerList: ['11_0'], hasMoreMember: 0, setting: {} },
      } };
    },
    getGroupMembersInfo: async () => ({ profiles: {
      '11_0': { displayName: 'Account' }, '22_0': { displayName: 'Customer' },
    } }),
  };
  const pool = new ZaloAccountPool(store);
  const instance = { generation: 1, zalo: {}, api, status: 'connected' };
  (pool as unknown as { instances: Map<string, unknown> }).instances.set(saved.id, instance);
  try {
    const first = await pool.getGroupMemberships(saved.id, ['100', '200'], false);
    assert.equal(first.groups[0]?.status, 'ready');
    assert.equal('members' in first.groups[0]!, false);
    assert.equal(calls, 1);
    assert.equal((await pool.getGroupMemberships(saved.id, ['100', '200'], false)).groups[0]?.status, 'ready');
    assert.equal(calls, 1);

    const members = await pool.getGroupMemberships(saved.id, ['100'], false, true);
    assert.deepEqual(members.groups[0]?.members, [{ id: '11', name: 'Account' }, { id: '22', name: 'Customer' }]);
    assert.equal(calls, 2);

    instance.status = 'disconnected';
    const stale = await pool.getGroupMemberships(saved.id, ['100'], true);
    assert.deepEqual(stale.groups[0], {
      group_id: '100', total: 2, captured_at: members.groups[0]?.captured_at, status: 'stale',
    });

    instance.status = 'connected';
    assert.equal((await pool.getGroupMemberships(saved.id, ['100'], true)).groups[0]?.members?.length, 2);
    restricted = true;
    const locked = (await pool.getGroupMemberships(saved.id, ['100'], true)).groups[0];
    assert.equal(locked?.status, 'partial');
    assert.equal(locked?.members, undefined);

    now += 31 * 60_000;
    instance.status = 'disconnected';
    await assert.rejects(pool.getGroupMemberships(saved.id, ['100'], true), /account_not_connected/);
  } finally {
    await pool.shutdown(0);
    await fs.rm(dir, { recursive: true, force: true });
  }
});
