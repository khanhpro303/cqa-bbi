import assert from 'node:assert/strict';
import test from 'node:test';
import { readGroupMemberships, staleGroupMemberships } from '../src/zalo/group-memberships.js';

function api(info: Record<string, unknown>, profiles: Record<string, unknown> = {}) {
  const calls: string[][] = [];
  return {
    calls,
    getAllGroups: async () => ({ gridVerMap: { '100': 1 } }),
    getGroupInfo: async () => ({ gridInfoMap: { '100': { groupId: '100', ...info } } }),
    getGroupMembersInfo: async (ids: string[]) => {
      calls.push(ids);
      return { profiles };
    },
  };
}

test('reads the production member shape from memVerList and hydrates profiles only for details', async () => {
  const zalo = api({
    totalMember: 3,
    memberIds: [],
    currentMems: [],
    memVerList: ['11_0', '22_9', '33'],
    hasMoreMember: 0,
    setting: { lockViewMember: 0 },
  }, {
    '11_0': { displayName: 'Nhân viên A', avatar: ' https://example.test/staff.jpg ' },
    '22_0': { zaloName: 'Khách hàng B' },
    '33_0': { displayName: 'Người C' },
  });

  const totals = await readGroupMemberships(zalo, '11', ['100'], false);
  assert.equal(totals.groups[0]?.status, 'ready');
  assert.equal(totals.groups[0]?.total, 3);
  assert.equal('members' in totals.groups[0]!, false);
  assert.equal(zalo.calls.length, 0);

  const details = await readGroupMemberships(zalo, '11', ['100'], true);
  assert.equal(details.groups[0]?.status, 'ready');
  assert.deepEqual(details.groups[0]?.members, [
    { id: '11', name: 'Nhân viên A', avatar: 'https://example.test/staff.jpg' },
    { id: '22', name: 'Khách hàng B' },
    { id: '33', name: 'Người C' },
  ]);
  assert.deepEqual(zalo.calls, [['11', '22', '33']]);
});

test('marks incomplete profiles partial without inventing members', async () => {
  const zalo = api({ totalMember: 3, memVerList: ['11_0', '22_0'], hasMoreMember: 1, setting: {} }, {
    '11_0': { displayName: 'Một người' },
  });
  const result = await readGroupMemberships(zalo, '11', ['100'], true);
  assert.equal(result.groups[0]?.status, 'partial');
  assert.equal(result.groups[0]?.total, 3);
  assert.deepEqual(result.groups[0]?.members, [{ id: '11', name: 'Một người' }]);
});

test('keeps authoritative IDs without inventing names and verifies version-list fallbacks', async () => {
  const zalo = api({
    totalMember: 2, memberIds: ['11'], currentMems: [{ id: '11', avatar_25: 'https://example.test/current.jpg' }],
    memVerList: ['11_0', '22_0'], hasMoreMember: 0, setting: {},
  }, { '22_0': { displayName: 'Đã xác minh' } });
  const result = await readGroupMemberships(zalo, '11', ['100'], true);
  assert.equal(result.groups[0]?.status, 'ready');
  assert.deepEqual(result.groups[0]?.members, [
    { id: '11', name: '', avatar: 'https://example.test/current.jpg' },
    { id: '22', name: 'Đã xác minh' },
  ]);
});

test('does not expose identities when the group locks member viewing', async () => {
  const zalo = api({
    totalMember: 2,
    memVerList: ['11_0', '22_0'],
    hasMoreMember: 0,
    setting: { lockViewMember: 1 },
  }, { '11_0': { displayName: 'Không được lộ' } });
  const result = await readGroupMemberships(zalo, '11', ['100'], true);
  assert.deepEqual(result.groups[0], {
    group_id: '100', total: 2, captured_at: result.groups[0]?.captured_at, status: 'partial',
  });
  assert.equal(zalo.calls.length, 0);
});

test('returns unavailable for groups outside the connected account roster and stale totals omit identities', async () => {
  const zalo = api({});
  const result = await readGroupMemberships(zalo, '11', ['999'], true);
  assert.equal(result.groups[0]?.status, 'unavailable');
  assert.equal(result.groups[0]?.total, null);
  const stale = staleGroupMemberships({
    account_external_id: '11',
    groups: [{ group_id: '100', total: 3, captured_at: '2026-12-02T00:00:00Z', status: 'ready', members: [{ id: '22', name: 'B' }] }],
  });
  assert.deepEqual(stale.groups[0], {
    group_id: '100', total: 3, captured_at: '2026-12-02T00:00:00Z', status: 'stale',
  });
});
