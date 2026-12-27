/** What POST /ai-agents/test answers. */
interface Brief { id: string, key: string, name: string }
export interface ConsoleResult {
  silent?: boolean
  agent?: Brief
  reason?: string
  router_reason?: string
  routed?: boolean
  candidates?: Brief[]
  reply?: string
  runtime?: string
  session_id?: string
  tool_calls?: { name: string, skus?: string[], status: 'ok' | 'error' | 'blocked' }[]
  usage?: {
    provider: string
    model: string
    input_tokens: number
    output_tokens: number
    estimated: boolean
    cost_usd: number
    cost_source?: 'reported' | 'estimated' | 'unavailable'
  }
  meter?: {
    feedback: boolean
    elapsed_ms: number
    model_rounds: number
    usage_rounds: number
    tool_calls: number
    tool_call_limit: number
    last_input_tokens?: number
  }
}
