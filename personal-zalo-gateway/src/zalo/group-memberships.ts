import { zaloGlobalId } from './global-id.js';

export type GroupMembershipStatus = 'ready' | 'partial' | 'stale' | 'unavailable';

export interface GroupMembershipMember {
  id: string;
  name: string;
  avatar?: string;
}

export interface GroupMembership {
  group_id: string;
  total: number | null;
  captured_at: string;
  status: GroupMembershipStatus;
  avatar?: string;
  members?: GroupMembershipMember[];
}

export interface GroupMembershipSnapshot {
  account_external_id: string;
  groups: GroupMembership[];
}

interface GroupInfo {
  groupId?: unknown;
  totalMember?: unknown;
  memberIds?: unknown;
  currentMems?: unknown;
  memVerList?: unknown;
  hasMoreMember?: unknown;
  avt?: unknown;
  fullAvt?: unknown;
  setting?: { lockViewMember?: unknown };
}

interface GroupMembershipAPI {
  getAllGroups(): Promise<{ gridVerMap?: unknown }>;
  getGroupInfo(ids: string[]): Promise<{ gridInfoMap?: Record<string, GroupInfo> }>;
  getGroupMembersInfo(ids: string[]): Promise<{ profiles?: Record<string, unknown> }>;
}

const memberProfileBatchSize = 40;
export const membershipReadBudgetMs = 10_000;
const memberNamesBudgetMs = 3_000;
const memberProfilesBudgetMs = 4_000;
// The backend reads at most this many members of one group.
const maxListedMembers = 1_000;
const versionedZaloID = /^(\d{1,64})(?:_\d+)?$/;

async function withinBudget<T>(operation: Promise<T>, deadline: number): Promise<T> {
  const remaining = deadline - Date.now();
  if (remaining <= 0) {
    // It has already started. Nobody waits for it, but it can still fail.
    operation.catch(() => undefined);
    throw new Error('group_membership_timeout');
  }
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([
      operation,
      new Promise<never>((_, reject) => {
        timer = setTimeout(() => reject(new Error('group_membership_timeout')), remaining);
        timer.unref();
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}

function normalizeZaloID(value: unknown): string | undefined {
  if (typeof value !== 'string') return;
  return versionedZaloID.exec(value)?.[1];
}

function normalizedIDs(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return [...new Set(value.flatMap((item) => {
    const id = normalizeZaloID(item);
    return id ? [id] : [];
  }))];
}

function profileName(profile: unknown): string {
  if (!profile || typeof profile !== 'object') return '';
  const values = profile as Record<string, unknown>;
  for (const key of ['displayName', 'dName', 'zaloName', 'display_name', 'zalo_name']) {
    const value = values[key];
    if (typeof value === 'string' && value.trim()) return value.trim().slice(0, 255);
  }
  return '';
}

function profileAvatar(profile: unknown, keys = ['avatar', 'avatar_25']): string {
  if (!profile || typeof profile !== 'object') return '';
  const values = profile as Record<string, unknown>;
  for (const key of keys) {
    const value = values[key];
    if (typeof value === 'string' && value.trim()) return value.trim();
  }
  return '';
}

function memberCandidates(info: GroupInfo): { ids: string[]; trusted: Set<string>; currentProfiles: Map<string, unknown> } {
  const current = Array.isArray(info.currentMems) ? info.currentMems : [];
  const currentIDs = normalizedIDs(current.map((member) =>
    member && typeof member === 'object' ? (member as { id?: unknown }).id : undefined));
  const trusted = new Set([...normalizedIDs(info.memberIds), ...currentIDs]);
  const currentProfiles = new Map<string, unknown>();
  for (const member of current) {
    if (!member || typeof member !== 'object') continue;
    const values = member as Record<string, unknown>;
    const id = normalizeZaloID(values.id);
    if (id) currentProfiles.set(id, values);
  }
  return {
    ids: [...new Set([...trusted, ...normalizedIDs(info.memVerList)])],
    trusted,
    currentProfiles,
  };
}

// Zalo names a group's members in memVerList and usually leaves memberIds and
// currentMems empty, so all three count. Together they vouch for the whole group
// only when they list exactly as many people as it has.
function listsEveryone(info: GroupInfo, ids: string[]): boolean {
  return info.hasMoreMember === 0 && ids.length === info.totalMember;
}

export async function readGroupMemberships(
  api: GroupMembershipAPI,
  accountExternalID: string,
  groupIDs: string[],
  details: boolean,
  members = false,
): Promise<GroupMembershipSnapshot> {
  const capturedAt = new Date().toISOString();
  const deadline = Date.now() + membershipReadBudgetMs;
  const roster = await withinBudget(api.getAllGroups(), deadline);
  if (!roster?.gridVerMap || typeof roster.gridVerMap !== 'object' || Array.isArray(roster.gridVerMap)) {
    throw new Error('group_roster_unavailable');
  }
  const visible = groupIDs.filter((id) => Object.hasOwn(roster.gridVerMap as object, id));
  const response = visible.length > 0
    ? await withinBudget(api.getGroupInfo(visible), deadline)
    : { gridInfoMap: {} };
  const groups: GroupMembership[] = [];

  for (const groupID of groupIDs) {
    if (!visible.includes(groupID)) {
      groups.push({ group_id: groupID, total: null, captured_at: capturedAt, status: 'unavailable' });
      continue;
    }
    const info = response?.gridInfoMap?.[groupID];
    if (!info || info.groupId !== groupID) {
      groups.push({ group_id: groupID, total: null, captured_at: capturedAt, status: 'unavailable' });
      continue;
    }
    const total = Number.isSafeInteger(info.totalMember) && Number(info.totalMember) >= 0
      ? Number(info.totalMember)
      : null;
    if (total === null) {
      groups.push({ group_id: groupID, total: null, captured_at: capturedAt, status: 'unavailable' });
      continue;
    }
    const restricted = info.setting?.lockViewMember === 1;
    const candidates = restricted ? { ids: [], trusted: new Set<string>(), currentProfiles: new Map<string, unknown>() } : memberCandidates(info);
    const complete = listsEveryone(info, candidates.ids);
    const group: GroupMembership = {
      group_id: groupID,
      total,
      captured_at: capturedAt,
      status: complete ? 'ready' : 'partial',
    };
    const photo = profileAvatar(info, ['avt', 'fullAvt']);
    if (photo) group.avatar = photo;

    if (members && !restricted) {
      const listed = complete && total <= maxListedMembers ? candidates.ids : [...candidates.trusted];
      group.members = listed.map((id) => ({
        id,
        name: profileName(candidates.currentProfiles.get(id)),
      }));
      if (info.hasMoreMember !== 0 || group.members.length !== total) group.status = 'partial';
    }

    if (details && !restricted && candidates.ids.length > 0) {
      const profiles = new Map<string, unknown>();
      try {
        for (let offset = 0; offset < candidates.ids.length; offset += memberProfileBatchSize) {
          if (Date.now() >= deadline) throw new Error('group_membership_timeout');
          const batch = candidates.ids.slice(offset, offset + memberProfileBatchSize);
          const result = await withinBudget(api.getGroupMembersInfo(batch), deadline);
          for (const [rawID, profile] of Object.entries(result?.profiles ?? {})) {
            const id = normalizeZaloID(rawID);
            if (id && batch.includes(id)) profiles.set(id, profile);
          }
        }
      } catch {
        group.status = 'partial';
      }
      group.members = candidates.ids
        .filter((id) => candidates.trusted.has(id) || profiles.has(id))
        .map((id) => {
          const profile = profiles.get(id);
          const current = candidates.currentProfiles.get(id);
          const name = profileName(profile) || profileName(current);
          const avatar = profileAvatar(profile) || profileAvatar(current);
          return avatar ? { id, name, avatar } : { id, name };
        });
      if (group.members.length !== candidates.ids.length) group.status = 'partial';
    }
    groups.push(group);
  }
  return { account_external_id: accountExternalID, groups };
}

// Why a group's live member list cannot vouch for who reads a message there.
export type RosterBlock =
  | 'unreadable' // Zalo did not answer, or answered in an unknown shape
  | 'hidden' // the group hides its members from this account
  | 'incomplete'; // Zalo listed fewer people than the group has

export type DeliveryRoster =
  | { status: 'ready'; memberIds: string[] }
  | { status: 'absent' } // the account is not in the group
  | { status: RosterBlock; total?: number; listed?: number };

// readDeliveryRoster lists everyone in a group right before a message meant for
// known people only is sent there. The list is used only when it covers the
// whole group: a caller that checks every ID then knows nobody else reads the
// message.
export async function readDeliveryRoster(
  api: GroupMembershipAPI, groupID: string, deadline = Date.now() + membershipReadBudgetMs,
): Promise<DeliveryRoster> {
  try {
    const roster = await withinBudget(api.getAllGroups(), deadline);
    if (!roster?.gridVerMap || typeof roster.gridVerMap !== 'object' || Array.isArray(roster.gridVerMap)) {
      return { status: 'unreadable' };
    }
    if (!Object.hasOwn(roster.gridVerMap as object, groupID)) return { status: 'absent' };
    const info = (await withinBudget(api.getGroupInfo([groupID]), deadline))?.gridInfoMap?.[groupID];
    if (!info || info.groupId !== groupID || !Number.isSafeInteger(info.totalMember) || Number(info.totalMember) < 1) {
      return { status: 'unreadable' };
    }
    const total = Number(info.totalMember);
    if (info.setting?.lockViewMember === 1) return { status: 'hidden', total };
    const { ids } = memberCandidates(info);
    if (!listsEveryone(info, ids)) return { status: 'incomplete', total, listed: ids.length };
    return { status: 'ready', memberIds: ids };
  } catch {
    return { status: 'unreadable' };
  }
}

// readMemberProfiles reads the name and photo people show on Zalo. A profile
// Zalo leaves out is missing from the result, so a caller can tell "no answer"
// from "no name". Batches read before an outage are kept.
export async function readMemberProfiles(
  api: Pick<GroupMembershipAPI, 'getGroupMembersInfo'>, ids: string[],
): Promise<{ complete: boolean; profiles: Map<string, GroupMembershipMember> }> {
  const deadline = Date.now() + memberProfilesBudgetMs;
  const profiles = new Map<string, GroupMembershipMember>();
  try {
    for (let offset = 0; offset < ids.length; offset += memberProfileBatchSize) {
      const batch = ids.slice(offset, offset + memberProfileBatchSize);
      const result = await withinBudget(api.getGroupMembersInfo(batch), deadline);
      for (const [rawID, profile] of Object.entries(result?.profiles ?? {})) {
        const id = normalizeZaloID(rawID);
        if (!id || !batch.includes(id)) continue;
        const avatar = profileAvatar(profile);
        profiles.set(id, { id, name: profileName(profile), ...(avatar && { avatar }) });
      }
    }
    return { complete: true, profiles };
  } catch {
    return { complete: false, profiles };
  }
}

// readGlobalIds adds each person's global ID to `known`, asking Zalo only about
// the ones it has not answered for yet. An outage leaves them out. Returns
// whether it had to ask, which takes time.
export async function readGlobalIds(
  api: Pick<GroupMembershipAPI, 'getGroupMembersInfo'>, ids: string[], known: Map<string, string>, latest: number,
): Promise<boolean> {
  const deadline = Math.min(latest, Date.now() + memberProfilesBudgetMs);
  const missing = ids.filter((id) => !known.has(id));
  try {
    for (let offset = 0; offset < missing.length; offset += memberProfileBatchSize) {
      const batch = missing.slice(offset, offset + memberProfileBatchSize);
      const result = await withinBudget(api.getGroupMembersInfo(batch), deadline);
      for (const [rawID, profile] of Object.entries(result?.profiles ?? {})) {
        const id = normalizeZaloID(rawID);
        const globalId = zaloGlobalId(profile);
        if (id && batch.includes(id) && globalId) known.set(id, globalId);
      }
    }
  } catch {
    // Someone without a global ID is nobody we know.
  }
  return missing.length > 0;
}

// readMemberNames names accounts for a message to a person. It never decides
// anything: an account Zalo does not name keeps an empty name.
export async function readMemberNames(api: GroupMembershipAPI, ids: string[]): Promise<GroupMembershipMember[]> {
  const names = new Map<string, string>();
  try {
    const result = await withinBudget(
      api.getGroupMembersInfo(ids.slice(0, memberProfileBatchSize)), Date.now() + memberNamesBudgetMs,
    );
    for (const [rawID, profile] of Object.entries(result?.profiles ?? {})) {
      const id = normalizeZaloID(rawID);
      if (id) names.set(id, profileName(profile));
    }
  } catch {
    // The IDs alone still tell which accounts these are.
  }
  return ids.map((id) => ({ id, name: names.get(id) ?? '' }));
}

export function staleGroupMemberships(snapshot: GroupMembershipSnapshot): GroupMembershipSnapshot {
  return {
    account_external_id: snapshot.account_external_id,
    groups: snapshot.groups.map(({ group_id, total, captured_at, avatar }) => ({
      group_id, total, captured_at, status: 'stale', ...(avatar && { avatar }),
    })),
  };
}
