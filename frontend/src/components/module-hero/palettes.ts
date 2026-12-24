/**
 * The two colors of each module: the light behind its title and the ground of
 * its scene. Kept apart from the 3D code so the title can show them at once.
 */
export const palettes = {
  login: ['#ec6a5e', '#f7b267'],
  tenants: ['#f2a65a', '#e8705f'],
  dashboard: ['#5b8def', '#7ad0e0'],
  channels: ['#35b6c4', '#6c8cf5'],
  messages: ['#4a9ff5', '#f58fa8'],
  'service-quality': ['#f2788f', '#f7b267'],
  'chat-memory': ['#ef7fa9', '#8ccf7e'],
  'agent-memory': ['#8d7bf0', '#5cc8e8'],
  'ops-reports': ['#3fae8e', '#f2c14e'],
  journal: ['#4a86e8', '#f2b84b'],
  jobs: ['#f0954a', '#5fb7c9'],
  'activity-logs': ['#b58a5e', '#7fb77a'],
  'cost-logs': ['#e9b23d', '#58b98a'],
  notifications: ['#f5b53d', '#ef7d6b'],
  mcp: ['#4fb8a8', '#8b83f0'],
  'ai-engines': ['#7a6cf0', '#4fd0d8'],
  'ai-agents': ['#5a86f2', '#b07cf0'],
  'my-assistants': ['#f09a6b', '#8a9cf5'],
  'sales-missions': ['#e8605a', '#6fb4e8'],
  recommendations: ['#f4b740', '#ee7f9b'],
  knowledge: ['#5c9e72', '#e0a458'],
  crm: ['#e96d72', '#7fc4a0'],
  dropship: ['#4fa3e0', '#f29b52'],
  users: ['#6a8cf0', '#f0a07a'],
  settings: ['#7d8fa6', '#e8785a'],
} satisfies Record<string, [string, string]>

export type SceneName = keyof typeof palettes
