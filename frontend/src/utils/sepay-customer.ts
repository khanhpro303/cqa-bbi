export interface SePayCustomerFields {
  customer_code?: string
  customer_name?: string
  customer_source?: string
  customer_confirmed_at?: string | null
  customer_confirmed_by?: string
  not_customer_reason?: string
  suggested_customer_code?: string
  suggested_customer_name?: string
}

// "S052 - Đen Helmets" already spells the name out; "S052" does not.
export function customerLabel(code: string, name?: string): string {
  const label = name?.trim()
  return !label || code.toLocaleLowerCase('vi').includes(label.toLocaleLowerCase('vi')) ? code : `${label} (${code})`
}
