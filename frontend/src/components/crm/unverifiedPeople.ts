export type UnverifiedPerson = {
  id: string
  name?: string
  avatar?: string
  zalo_user_id: string
  channel_id: string
  channel_type: string
  groups: Array<{ id: string; name: string; zalo_group_id?: string }>
}

// Only a personal Zalo account can vouch for a member of its groups. People in
// an OA group verify themselves with an activation code.
export const canLinkDirectly = (person: UnverifiedPerson) => person.channel_type === 'personal_zalo_import'
