import type { GroupMembershipSnapshot } from './group-memberships.js';

// People this Zalo account can already see without them ever writing to it.
// CQA lists them so an admin can link one to a staff or customer profile. This
// is read-only: it never changes who may chat with the bot.
export const contactSources = ['request_received', 'request_sent', 'friend', 'group_member'] as const;
export type ContactSource = typeof contactSources[number];
export type ContactSourceStatus = 'ready' | 'partial' | 'unavailable';

export interface Contact {
  id: string;
  name: string;
  avatar?: string;
  sources: ContactSource[];
}

export interface ContactSnapshot {
  account_external_id: string;
  captured_at: string;
  sources: Partial<Record<ContactSource, ContactSourceStatus>>;
  contacts: Contact[];
}

export interface ContactQuery {
  search?: string;
  id?: string;
  sources?: ContactSource[];
  limit: number;
}

type Profile = Record<string, unknown>;
type AccountContactSource = Exclude<ContactSource, 'group_member'>;

export interface ContactAPI {
  getAllFriends(): Promise<unknown>;
  getFriendRecommendations(): Promise<unknown>;
  getSentFriendRequest(): Promise<unknown>;
}

const zaloID = /^\d{1,64}$/;
const contactReadBudgetMs = 8_000;
// zca-js FriendRecommendationsType: 1 is a suggestion by Zalo, 2 a received request.
const receivedFriendRequest = 2;
// Zalo answers with this error when the account has no pending sent request.
const noSentRequestCode = 112;

// Each source turns one Zalo reply into raw profiles. A new source of people is
// one more entry here. The list order is the order people are shown in: whoever
// just asked to connect is most likely the person being linked.
const accountSources: [AccountContactSource, (api: ContactAPI) => Promise<Profile[]>][] = [
  ['request_received', async (api) => {
    const items = (await api.getFriendRecommendations() as { recommItems?: unknown } | null)?.recommItems;
    return profiles(items)
      .map((item) => item.dataInfo as Profile | undefined)
      .filter((info): info is Profile => info?.recommType === receivedFriendRequest)
      .sort((a, b) => (Number(b.recommTime) || 0) - (Number(a.recommTime) || 0));
  }],
  ['request_sent', async (api) => {
    try {
      const requests = await api.getSentFriendRequest();
      if (!requests || typeof requests !== 'object') throw new Error('invalid_zalo_contacts_response');
      return profiles(Object.values(requests));
    } catch (error) {
      if ((error as { code?: unknown } | null)?.code === noSentRequestCode) return [];
      throw error;
    }
  }],
  ['friend', async (api) => profiles(await api.getAllFriends())],
];

function profiles(value: unknown): Profile[] {
  if (!Array.isArray(value)) throw new Error('invalid_zalo_contacts_response');
  return value.filter((item): item is Profile => Boolean(item) && typeof item === 'object');
}

function text(value: unknown): string {
  return typeof value === 'string' ? value.trim() : '';
}

function profileName(profile: Profile): string {
  const shown = text(profile.displayName);
  const own = text(profile.zaloName);
  // A saved nickname can hide the name the person uses on Zalo. Show both.
  const name = shown && own && searchable(shown) !== searchable(own) ? `${shown} (${own})` : shown || own;
  return Array.from(name).slice(0, 255).join('');
}

async function withinBudget<T>(operation: Promise<T>): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    return await Promise.race([operation, new Promise<never>((_, reject) => {
      timer = setTimeout(() => reject(new Error('zalo_contacts_timeout')), contactReadBudgetMs);
      timer.unref();
    })]);
  } finally {
    clearTimeout(timer);
  }
}

// One source failing must not hide the people the others found.
export async function readAccountContacts(api: ContactAPI, accountExternalID: string): Promise<ContactSnapshot> {
  const capturedAt = new Date().toISOString();
  const reads = await Promise.allSettled(accountSources.map(([, read]) => withinBudget(read(api))));
  const sources: ContactSnapshot['sources'] = {};
  const contacts = new Map<string, Contact>();
  accountSources.forEach(([source], index) => {
    const read = reads[index]!;
    sources[source] = read.status === 'fulfilled' ? 'ready' : 'unavailable';
    if (read.status !== 'fulfilled') return;
    for (const profile of read.value) {
      const id = text(profile.userId);
      if (!zaloID.test(id) || id === accountExternalID) continue;
      const known = contacts.get(id);
      const name = profileName(profile);
      const avatar = text(profile.avatar);
      if (known) {
        if (!known.sources.includes(source)) known.sources.push(source);
        known.name ||= name;
        if (avatar) known.avatar ??= avatar;
      } else {
        contacts.set(id, { id, name, ...(avatar && { avatar }), sources: [source] });
      }
    }
  });
  if (Object.values(sources).every((status) => status === 'unavailable')) throw new Error('zalo_contacts_unavailable');
  return { account_external_id: accountExternalID, captured_at: capturedAt, sources, contacts: [...contacts.values()] };
}

export function groupContacts(snapshot: GroupMembershipSnapshot): ContactSnapshot {
  const group = snapshot.groups[0];
  // A stale or hidden member list has no members to offer.
  if (!group?.members) throw new Error('zalo_contacts_unavailable');
  return {
    account_external_id: snapshot.account_external_id,
    captured_at: group.captured_at,
    sources: { group_member: group.status === 'ready' ? 'ready' : 'partial' },
    contacts: group.members
      .filter(({ id }) => id !== snapshot.account_external_id)
      .map((member) => ({ ...member, sources: ['group_member'] })),
  };
}

// Vietnamese names are often typed without marks: "duc" must find "Đức".
export function searchable(value: string): string {
  return value.normalize('NFD').replace(/\p{M}/gu, '').replace(/đ/gi, 'd').toLowerCase();
}

export function findContacts(snapshot: ContactSnapshot, query: ContactQuery): ContactSnapshot & { total: number } {
  const words = searchable(query.search ?? '').split(/\s+/).filter(Boolean);
  const matched = snapshot.contacts.filter((contact) => {
    if (query.sources && !query.sources.some((source) => contact.sources.includes(source))) return false;
    if (query.id) return contact.id === query.id;
    const name = searchable(contact.name);
    return words.every((word) => name.includes(word)) || contact.id === query.search?.trim();
  });
  return { ...snapshot, contacts: matched.slice(0, query.limit), total: matched.length };
}
