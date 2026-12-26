import { randomUUID } from 'node:crypto';
import { chatbotEndpoint } from '../chatbot/cqa-chatbot-client.js';
import type { PersonalZaloChatbotConfig } from '../config.js';
import { signInternalRequestBody } from '../sync/cqa-client.js';
import type { GatewayAccountRecord, ThreadType } from '../types.js';
import { zaloGlobalId } from './global-id.js';

interface RosterEntry {
  thread_type: ThreadType;
  thread_id: string;
  display_name?: string;
  // Of a group: the same in every account's roster, unlike thread_id.
  global_id?: string;
}

export interface RosterSnapshot {
  account_external_id: string;
  captured_at: string;
  entries: RosterEntry[];
}

interface RosterAPI {
  getAllFriends(count: number, page: number): Promise<unknown>;
  getAllGroups(): Promise<{ gridVerMap?: unknown }>;
  getGroupInfo(ids: string[]): Promise<{ gridInfoMap?: Record<string, { name?: string; globalId?: unknown }> }>;
}

type ProfileNames = Partial<Record<'displayName' | 'zaloName' | 'display_name' | 'zalo_name', string>>;

interface RosterNameAPI extends Pick<RosterAPI, 'getGroupInfo'> {
  getUserInfo(uid: string): Promise<{ changed_profiles?: Record<string, ProfileNames> } | undefined>;
}

const zaloID = /^\d{1,64}$/;
const friendsPageSize = 20_000;
const maxRosterSize = 25_000;

export function normalizeRosterDisplayName(name: unknown, id: string): string | undefined {
  if (typeof name !== 'string') return;
  const normalized = Array.from(name.trim()).slice(0, 255).join('');
  if (normalized && normalized !== id) return normalized;
}

export function cachedRosterThreadName(account: GatewayAccountRecord, type: ThreadType, id: string): string | undefined {
  const name = normalizeRosterDisplayName(account.threads[`${type}:${id}`]?.customerName, id);
  // The conversation store uses this placeholder until it sees a named group message.
  return type === 'group' && name === 'Nhóm' ? undefined : name;
}

export async function lookupRosterDisplayName(api: RosterNameAPI, type: ThreadType, id: string): Promise<string | undefined> {
  if (type === 'group') {
    const groups = await withTimeout(api.getGroupInfo([id]), 3_000);
    return normalizeRosterDisplayName(groups?.gridInfoMap?.[id]?.name, id);
  }
  const users = await withTimeout(api.getUserInfo(id), 3_000);
  const profiles = users?.changed_profiles;
  for (const profile of [profiles?.[id], profiles?.[`${id}_0`]]) {
    for (const value of [profile?.displayName, profile?.zaloName, profile?.display_name, profile?.zalo_name]) {
      const name = normalizeRosterDisplayName(value, id);
      if (name) return name;
    }
  }
}

async function withTimeout<T>(operation: Promise<T>, milliseconds: number): Promise<T> {
  let timeout: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([operation, new Promise<never>((_, reject) => {
      timeout = setTimeout(() => reject(new Error('zalo_roster_timeout')), milliseconds);
      timeout.unref();
    })]);
  } finally {
    clearTimeout(timeout);
  }
}

export async function hasGroupMembership(api: Pick<RosterAPI, 'getAllGroups'>, groupId: string): Promise<boolean> {
  const groups = await withTimeout(api.getAllGroups(), 5_000);
  if (!groups?.gridVerMap || typeof groups.gridVerMap !== 'object' || Array.isArray(groups.gridVerMap)) {
    throw new Error('invalid_zalo_group_roster_response');
  }
  return Object.hasOwn(groups.gridVerMap, groupId);
}

export async function captureRoster(
  api: RosterAPI,
  account: GatewayAccountRecord,
  groupNames: Map<string, string>,
  // '' marks a group Zalo gave no global ID for when last asked.
  groupGlobalIds: Map<string, string>,
): Promise<RosterSnapshot> {
  if (!zaloID.test(account.accountExternalId)) throw new Error('invalid_zalo_roster_account');
  const capturedAt = new Date().toISOString();
  const [firstPage, groups] = await withTimeout(Promise.all([
    api.getAllFriends(friendsPageSize, 1),
    api.getAllGroups(),
  ]), 5_000);
  if (!Array.isArray(firstPage) || !groups?.gridVerMap || typeof groups.gridVerMap !== 'object' || Array.isArray(groups.gridVerMap)) {
    throw new Error('invalid_zalo_roster_response');
  }
  let friends = firstPage;
  if (friends.length === friendsPageSize) {
    const nextPage = await withTimeout(api.getAllFriends(friendsPageSize, 2), 3_000);
    if (!Array.isArray(nextPage)) throw new Error('invalid_zalo_roster_response');
    friends = friends.concat(nextPage);
  }
  const groupIDs = Object.keys(groups.gridVerMap);
  if (friends.length + groupIDs.length > maxRosterSize ||
      friends.some((friend) => typeof friend?.userId !== 'string' || !zaloID.test(friend.userId)) ||
      groupIDs.some((id) => !zaloID.test(id) || id === account.accountExternalId)) {
    throw new Error('invalid_zalo_roster_response');
  }

  const uniqueFriends = new Map<string, RosterEntry>();
  for (const friend of friends) {
    if (friend.userId === account.accountExternalId) continue;
    const name: unknown = friend.displayName || friend.zaloName;
    uniqueFriends.set(friend.userId, { thread_type: 'user', thread_id: friend.userId, display_name: typeof name === 'string' ? name : undefined });
  }
  for (const id of groupIDs) {
    const name = cachedRosterThreadName(account, 'group', id);
    if (name) groupNames.set(id, name);
    const globalId = account.threads[`group:${id}`]?.globalId;
    if (globalId) groupGlobalIds.set(id, globalId);
  }
  // Groups never asked about come first, then those asked longest ago, so a
  // group Zalo keeps leaving out cannot hold up the rest.
  const askedAt = new Map([...groupGlobalIds.keys()].map((id, index) => [id, index]));
  const missing = groupIDs.filter((id) => !groupNames.has(id) || !groupGlobalIds.get(id))
    .sort((a, b) => (askedAt.get(a) ?? -1) - (askedAt.get(b) ?? -1))
    .slice(0, 50);
  if (missing.length > 0) {
    // Details are optional. A group details outage should not hide memberships.
    const info = await withTimeout(api.getGroupInfo(missing), 2_000).catch(() => undefined);
    for (const id of missing) {
      const group = info?.gridInfoMap?.[id];
      const name = normalizeRosterDisplayName(group?.name, id);
      if (name && !groupNames.has(id)) groupNames.set(id, name);
      const globalId = groupGlobalIds.get(id) || zaloGlobalId(group);
      groupGlobalIds.delete(id);
      groupGlobalIds.set(id, globalId);
    }
  }

  return {
    account_external_id: account.accountExternalId,
    captured_at: capturedAt,
    entries: [
      ...uniqueFriends.values(),
      ...groupIDs.map((id): RosterEntry => ({
        thread_type: 'group', thread_id: id, display_name: groupNames.get(id), global_id: groupGlobalIds.get(id) || undefined,
      })),
    ],
  };
}

async function postRoster(
  account: GatewayAccountRecord,
  data: RosterSnapshot | { account_external_id: string; check_only: true } | {
    account_external_id: string;
    friend_id: string;
    display_name?: string;
    observed_at: string;
  } | {
    account_external_id: string;
    group_id: string;
    display_name?: string;
    observed_at: string;
  } | {
    account_external_id: string;
    thread_type: ThreadType;
    thread_id: string;
    display_name: string;
    observed_at: string;
  },
  deployment: PersonalZaloChatbotConfig,
  route = 'roster',
): Promise<Response> {
  const base = chatbotEndpoint(deployment.baseUrl);
  if (!base) throw new Error('invalid_roster_endpoint');
  const endpoint = base.replace(/\/chatbot\/personal-zalo$/, `/imports/personal-zalo/${route}`);
  const requestId = randomUUID();
  const body = JSON.stringify({ request_id: requestId, tenant_id: account.tenantId, channel_id: account.channelId, ...data });
  const now = Date.now();
  const signed = signInternalRequestBody(account.importSecret, body, requestId, now);
  return fetch(endpoint, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-CQA-Request-Id': signed.requestId,
      'X-CQA-Timestamp': signed.timestamp,
      'X-CQA-Signature': signed.signature,
      'X-CQA-Chatbot-Signature': signInternalRequestBody(deployment.secret, body, requestId, now).signature,
    },
    body,
    redirect: 'error',
    signal: AbortSignal.timeout(5_000),
  });
}

export async function pushRosterSnapshot(
  account: GatewayAccountRecord,
  snapshot: RosterSnapshot,
  deployment: PersonalZaloChatbotConfig,
): Promise<void> {
  const { status } = await postRoster(account, snapshot, deployment);
  if (status !== 204) throw new Error(`roster_push_http_${status}`);
}

export async function pushFriendAdded(
  account: GatewayAccountRecord,
  friendId: string,
  observedAt: string,
  deployment: PersonalZaloChatbotConfig,
  displayName?: string,
): Promise<boolean> {
  const observedTime = Date.parse(observedAt);
  if (typeof account.accountExternalId !== 'string' || typeof friendId !== 'string' ||
      !zaloID.test(account.accountExternalId) || !zaloID.test(friendId) ||
      friendId === account.accountExternalId ||
      !Number.isFinite(observedTime) || new Date(observedTime).toISOString() !== observedAt) {
    throw new Error('invalid_zalo_friend_added');
  }
  const response = await postRoster(account, {
    account_external_id: account.accountExternalId,
    friend_id: friendId,
    display_name: normalizeRosterDisplayName(displayName, friendId),
    observed_at: observedAt,
  }, deployment, 'roster/friend-added');
  if (response.status !== 204) throw new Error(`friend_added_push_http_${response.status}`);
  return response.headers.get('X-CQA-Zalo-Needs-Display-Name') === '1';
}

export async function pushGroupJoined(
  account: GatewayAccountRecord,
  groupId: string,
  displayName: string | undefined,
  observedAt: string,
  deployment: PersonalZaloChatbotConfig,
): Promise<boolean> {
  const observedTime = Date.parse(observedAt);
  if (typeof account.accountExternalId !== 'string' || typeof groupId !== 'string' ||
      !zaloID.test(account.accountExternalId) || !zaloID.test(groupId) ||
      groupId === account.accountExternalId ||
      (displayName !== undefined && (typeof displayName !== 'string' || !displayName.trim())) ||
      !Number.isFinite(observedTime) || new Date(observedTime).toISOString() !== observedAt) {
    throw new Error('invalid_zalo_group_joined');
  }
  const response = await postRoster(account, {
    account_external_id: account.accountExternalId,
    group_id: groupId,
    display_name: normalizeRosterDisplayName(displayName, groupId),
    observed_at: observedAt,
  }, deployment, 'roster/group-joined');
  if (response.status !== 204) throw new Error(`group_joined_push_http_${response.status}`);
  return response.headers.get('X-CQA-Zalo-Needs-Display-Name') === '1';
}

export async function pushRosterDisplayName(
  account: GatewayAccountRecord,
  type: ThreadType,
  id: string,
  name: string,
  observedAt: string,
  deployment: PersonalZaloChatbotConfig,
): Promise<void> {
  const { status } = await postRoster(account, {
    account_external_id: account.accountExternalId,
    thread_type: type,
    thread_id: id,
    display_name: name,
    observed_at: observedAt,
  }, deployment, 'roster/display-name');
  if (status !== 204) throw new Error(`roster_display_name_http_${status}`);
}

export async function probeRoster(account: GatewayAccountRecord, deployment: PersonalZaloChatbotConfig): Promise<boolean> {
  const { status } = await postRoster(account, { account_external_id: account.accountExternalId, check_only: true }, deployment);
  if (status === 204) return false;
  if (status !== 200) throw new Error(`roster_probe_http_${status}`);
  return true;
}
