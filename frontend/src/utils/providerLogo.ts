// Logos of the outside systems a name can mention, shown beside the name.
// KiotViet and Goship have no logo file in the app yet.
const LOGOS: Array<[RegExp, string]> = [
  [/\bSePay\b/, '/assets/sepay-blue.svg'],
  [/\bGoogle Drive\b/, '/assets/brand/google-drive-logo.svg'],
  [/\bTelegram\b/, '/assets/brand/telegram-logo.svg'],
  [/\bZalo\b/, '/assets/brand/zalo-logo.svg'],
]

export function providerLogo(name: string): string {
  return LOGOS.find(([pattern]) => pattern.test(name))?.[1] || ''
}
