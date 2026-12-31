export interface StaffOption {
  id: string
  name: string
  avatar?: string
  /** CQA account. The records of one account are one person, whatever they are called. */
  user_id?: string
  /** The bot knows them here without a link: the channel's own record, or their own Zalo. */
  known?: boolean
}
export interface StaffLink { kind: string; target_id: string; verified_at?: string; expires_at: string }
export interface StaffPerson { key: string; id: string; name: string; avatar?: string }

/** Staff the bot of a channel does not recognise yet: with no link at all, and with a code they have not sent. */
export function unlinkedStaff(staff: StaffOption[], links: StaffLink[], now = Date.now()): { unlinked: StaffPerson[]; waiting: StaffPerson[] } {
  const staffLinks = links.filter((link) => link.kind === 'staff')
  const verified = new Set(staffLinks.filter((link) => link.verified_at).map((link) => link.target_id))
  const invited = new Set(staffLinks.filter((link) => !link.verified_at && Date.parse(link.expires_at) > now).map((link) => link.target_id))

  const records = new Map<string, StaffOption[]>()
  for (const option of staff) {
    const key = option.user_id ? `user:${option.user_id}` : `record:${option.id}`
    records.set(key, [...(records.get(key) || []), option])
  }
  const unlinked: StaffPerson[] = []
  const waiting: StaffPerson[] = []
  for (const [key, options] of records) {
    if (options.some((option) => option.known || verified.has(option.id))) continue
    const pending = options.find((option) => invited.has(option.id))
    const { id, name } = pending || options[0]
    ;(pending ? waiting : unlinked).push({ key, id, name, avatar: options.find((option) => option.avatar)?.avatar })
  }
  return { unlinked, waiting }
}
