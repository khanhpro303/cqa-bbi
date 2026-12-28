import assert from 'node:assert/strict';
import test from 'node:test';
import { readDeliveryRoster, readGlobalIds, readGroupMemberships, readMemberNames, staleGroupMemberships } from '../src/zalo/group-memberships.js';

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

test('reads trusted members for a batch without requesting member profiles', async () => {
  const calls: string[][] = [];
  const zalo = {
    getAllGroups: async () => ({ gridVerMap: { '100': 1, '200': 1 } }),
    getGroupInfo: async (ids: string[]) => {
      calls.push(ids);
      return { gridInfoMap: {
        '100': {
          groupId: '100', totalMember: 2, memberIds: ['11', '22'],
          currentMems: [{ id: '22', displayName: 'Khách B' }], hasMoreMember: 0, setting: {},
        },
        '200': {
          groupId: '200', totalMember: 1,
          currentMems: [{ id: '33', zaloName: 'Khách C' }], hasMoreMember: 0, setting: {},
        },
      } };
    },
    getGroupMembersInfo: async () => { throw new Error('must not request profiles'); },
  };

  const result = await readGroupMemberships(zalo, '11', ['100', '200'], false, true);
  assert.deepEqual(calls, [['100', '200']]);
  assert.deepEqual(result.groups.map(({ captured_at: _capturedAt, ...group }) => group), [
    { group_id: '100', total: 2, status: 'ready', members: [{ id: '11', name: '' }, { id: '22', name: 'Khách B' }] },
    { group_id: '200', total: 1, status: 'ready', members: [{ id: '33', name: 'Khách C' }] },
  ]);
});

test('lists a batch from the version list only when it covers the whole group', async () => {
  const production = { totalMember: 3, memberIds: [], currentMems: [], memVerList: ['11_0', '22_9', '33'], hasMoreMember: 0, setting: {} };
  const read = async (info: Record<string, unknown>) => {
    const zalo = api({ ...production, ...info }, { '22_0': { displayName: 'Không được dùng' } });
    const { status, members } = (await readGroupMemberships(zalo, '11', ['100'], false, true)).groups[0]!;
    assert.equal(zalo.calls.length, 0);
    return { status, members };
  };
  assert.deepEqual(await read({}), { status: 'ready', members: [{ id: '11', name: '' }, { id: '22', name: '' }, { id: '33', name: '' }] });

  // Otherwise only the rows Zalo describes itself are listed.
  const described = { memberIds: ['11'], currentMems: [{ id: '11', displayName: 'Đã tin cậy' }] };
  const partial = { status: 'partial', members: [{ id: '11', name: 'Đã tin cậy' }] };
  assert.deepEqual(await read({ ...described, totalMember: 4 }), partial);
  assert.deepEqual(await read({ ...described, totalMember: 2 }), partial);
  assert.deepEqual(await read({ ...described, hasMoreMember: 1 }), partial);
  assert.deepEqual(await read({ setting: { lockViewMember: 1 } }), { status: 'partial', members: undefined });
  const crowd = Array.from({ length: 1001 }, (_, index) => `${1000 + index}_0`);
  assert.deepEqual(await read({ totalMember: 1001, memVerList: crowd }), { status: 'partial', members: [] });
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

test('a delivery roster accepts the version list only when it covers the whole group', async () => {
  const production = { memberIds: [], currentMems: [], hasMoreMember: 0, setting: {} };
  const read = (info: Record<string, unknown>, group = '100') => readDeliveryRoster(api({ ...production, ...info }), group);
  assert.deepEqual(await read({ totalMember: 3, memVerList: ['11_0', '22_9', '33'] }), { status: 'ready', memberIds: ['11', '22', '33'] });
  assert.deepEqual(await read({ totalMember: 3, memVerList: ['11_0', '22_0'] }), { status: 'incomplete', total: 3, listed: 2 });
  assert.deepEqual(await read({ totalMember: 2, memVerList: ['11_0', '22_0', '33_0'] }), { status: 'incomplete', total: 2, listed: 3 });
  assert.deepEqual(await read({ totalMember: 2, memVerList: ['11_0', '22_0'], hasMoreMember: 1 }), { status: 'incomplete', total: 2, listed: 2 });
  assert.deepEqual(await read({ totalMember: 2, memVerList: ['11_0', '22_0'], setting: { lockViewMember: 1 } }), { status: 'hidden', total: 2 });
  assert.deepEqual(await read({ memVerList: ['11_0'] }), { status: 'unreadable' });
  assert.deepEqual(await read({ totalMember: 1, memVerList: ['11_0'] }, '999'), { status: 'absent' });
  const offline = { ...api({}), getAllGroups: async () => { throw new Error('offline'); } };
  assert.deepEqual(await readDeliveryRoster(offline, '100'), { status: 'unreadable' });
  // No time is left, and the call that has started fails later. That must not end the process.
  assert.deepEqual(await readDeliveryRoster(offline, '100', Date.now() - 1), { status: 'unreadable' });
  assert.equal(await readGlobalIds(offline, ['7'], new Map(), Date.now() - 1), true);
  await new Promise((resolve) => setImmediate(resolve));
});

test('member names are best effort and keep every ID', async () => {
  const zalo = api({}, { '22_0': { displayName: 'Anh Tư' } });
  assert.deepEqual(await readMemberNames(zalo, ['22', '33']), [{ id: '22', name: 'Anh Tư' }, { id: '33', name: '' }]);
  zalo.getGroupMembersInfo = async () => { throw new Error('offline'); };
  assert.deepEqual(await readMemberNames(zalo, ['22']), [{ id: '22', name: '' }]);
});

test('each group carries its own photo, also while the roster is stale', async () => {
  const zalo = {
    getAllGroups: async () => ({ gridVerMap: { '100': '1', '200': '1' } }),
    getGroupInfo: async () => ({ gridInfoMap: {
      '100': { groupId: '100', totalMember: 1, avt: 'https://s120.zadn.vn/small.jpg', fullAvt: 'https://s120.zadn.vn/full.jpg' },
      '200': { groupId: '200', totalMember: 1, avt: '  ' },
    } }),
    getGroupMembersInfo: async () => ({ profiles: {} }),
  };
  const snapshot = await readGroupMemberships(zalo, '11', ['100', '200'], false);
  assert.deepEqual(snapshot.groups.map((group) => group.avatar), ['https://s120.zadn.vn/small.jpg', undefined]);
  assert.deepEqual(staleGroupMemberships(snapshot).groups.map((group) => group.avatar), ['https://s120.zadn.vn/small.jpg', undefined]);
});
