// Logos of the outside systems a name can mention, shown beside the name.
// KiotViet and Goship have no logo file in the app yet.
const LOGOS: Array<[RegExp, string]> = [
  [/\bSePay\b/, '/assets/sepay-blue.svg'],
  [/\bGoogle Drive\b/, '/assets/brand/google-drive-logo.svg'],
  [/\bTelegram\b/, '/assets/brand/telegram-logo.svg'],
  [/\bZalo\b/, '/assets/brand/zalo-logo.svg'],
]
// Those a sentence names besides (ProviderText.vue). A Fanpage wears the mark it has on Kênh chat.
const IN_TEXT: Array<[RegExp, string]> = [
  ...LOGOS,
  [/\b(?:Messenger|Fanpages?|Facebook Page)\b/i, '/assets/brand/messenger-logo.svg'],
  [/\bInstagram\b/, '/assets/brand/instagram-logo.webp'],
  [/\bShopee\b/, '/assets/brand/shopee-logo.svg'],
  [/\bPancake\b/, '/assets/brand/pancake-mark.svg'],
  [/\bClaude\b/, '/assets/brand/claude-logo.svg'],
  [/\bChatGPT\b/, '/assets/brand/openai-logo.svg'],
]

export function providerLogo(name: string): string {
  return LOGOS.find(([pattern]) => pattern.test(name))?.[1] || ''
}

export interface TextPart { text: string; logo?: string }

/** A sentence cut at the outside systems it names. Each logo comes once, with the first mention. */
export function providerParts(text: string): TextPart[] {
  const named = IN_TEXT
    .map(([pattern, logo]) => ({ logo, match: pattern.exec(text) }))
    .flatMap(({ logo, match }) => match ? [{ logo, start: match.index, text: match[0] }] : [])
    .sort((a, b) => a.start - b.start)
  const parts: TextPart[] = []
  let at = 0
  for (const { logo, start, text: name } of named) {
    if (start > at) parts.push({ text: text.slice(at, start) })
    parts.push({ text: name, logo })
    at = start + name.length
  }
  if (at < text.length) parts.push({ text: text.slice(at) })
  return parts
}
