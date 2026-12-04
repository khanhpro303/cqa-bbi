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
  setting?: { lockViewMember?: unknown };
}

interface GroupMembershipAPI {
  getAllGroups(): Promise<{ gridVerMap?: unknown }>;
  getGroupInfo(ids: string[]): Promise<{ gridInfoMap?: Record<string, GroupInfo> }>;
  getGroupMembersInfo(ids: string[]): Promise<{ profiles?: Record<string, unknown> }>;
}

const memberProfileBatchSize = 40;
const membershipReadBudgetMs = 10_000;
const versionedZaloID = /^(\d{1,64})(?:_\d+)?$/;

async function withinBudget<T>(operation: Promise<T>, deadline: number): Promise<T> {
  const remaining = deadline - Date.now();
  if (remaining <= 0) throw new Error('group_membership_timeout');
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

function profileAvatar(profile: unknown): string {
  if (!profile || typeof profile !== 'object') return '';
  const values = profile as Record<string, unknown>;
  for (const key of ['avatar', 'avatar_25']) {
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
    const complete = info.hasMoreMember === 0 && candidates.ids.length === total;
    const group: GroupMembership = {
      group_id: groupID,
      total,
      captured_at: capturedAt,
      status: complete ? 'ready' : 'partial',
    };

    if (members && !restricted) {
      group.members = [...candidates.trusted].map((id) => ({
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

export function staleGroupMemberships(snapshot: GroupMembershipSnapshot): GroupMembershipSnapshot {
  return {
    account_external_id: snapshot.account_external_id,
    groups: snapshot.groups.map(({ group_id, total, captured_at }) => ({
      group_id, total, captured_at, status: 'stale',
    })),
  };
}
