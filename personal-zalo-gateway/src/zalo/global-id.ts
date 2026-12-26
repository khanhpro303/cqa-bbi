// Zalo gives every account its own IDs for the same person and the same group.
// Only the global ID, which Zalo returns beside them, is the same everywhere.
const globalID = /^[A-Za-z0-9_-]{8,128}$/;

// Whether someone seen as `uid` is the owner of one of our accounts. The global
// IDs decide when both are known. Until then only the same number counts.
export function isAccountOwner(account: { accountExternalId: string; zaloGlobalId?: string }, uid: string, globalId = ''): boolean {
  if (globalId && account.zaloGlobalId) return account.zaloGlobalId === globalId;
  return account.accountExternalId !== '' && account.accountExternalId === uid;
}

export function zaloGlobalId(record: unknown): string {
  const value = record && typeof record === 'object' ? (record as { globalId?: unknown }).globalId : undefined;
  return typeof value === 'string' && globalID.test(value) ? value : '';
}
