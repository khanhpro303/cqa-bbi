import { banks, type Bank, type BankId } from 'vnlogos'

const logoFiles = import.meta.glob<string>([
  '../../node_modules/vnlogos/logos/banks/*.{png,svg}',
  '!../../node_modules/vnlogos/logos/banks/*-mono.{png,svg}',
], {
  eager: true,
  import: 'default',
  query: '?url&no-inline',
})

const banksById = new Map(banks.map(bank => [bank.id, bank]))
const banksByGateway = new Map<string, Bank>()
const gatewayAliases: Record<string, BankId> = {
  mb: 'mbb',
  militarybank: 'mbb',
  vietin: 'ctg',
  maritimebank: 'msb',
  lienvietpostbank: 'lpb',
  sacom: 'stb',
}

function normalizeGateway(value: string) {
  return value.normalize('NFD').replace(/\p{Diacritic}/gu, '').toLowerCase()
    .replace(/đ/g, 'd').replace(/[^a-z0-9]/g, '')
}

for (const bank of banks) {
  banksByGateway.set(bank.id, bank)
  banksByGateway.set(normalizeGateway(bank.name), bank)
}

for (const [alias, id] of Object.entries(gatewayAliases)) {
  const bank = banksById.get(id)
  if (bank) banksByGateway.set(alias, bank)
}

export function resolveSePayBank(gateway: string) {
  const name = gateway.trim()
  const bank = banksByGateway.get(normalizeGateway(name))
  const logoFile = bank?.logos.color?.file
  return {
    key: bank?.id ?? `gateway:${name.toLowerCase()}`,
    name: bank?.name ?? name,
    logo: logoFile ? logoFiles[`../../node_modules/vnlogos/logos/${logoFile}`] : undefined,
  }
}
