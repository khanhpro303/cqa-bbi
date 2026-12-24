export type Provider = 'google' | 'facebook'

const hosts: Record<Provider, string> = { google: 'accounts.google.com', facebook: 'www.facebook.com' }

/** The page where a provider asks the user to confirm. Throws for any other address. */
export function providerRedirect(provider: Provider, address: string): string {
  const url = new URL(address)
  if (url.protocol !== 'https:' || url.hostname !== hosts[provider] || url.port || url.username || url.password) {
    throw new Error('invalid_provider_redirect')
  }
  return url.href
}
