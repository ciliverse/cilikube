import { apiGet, getToken } from '@/lib/api'
import { validInvestigation, type Investigation, type InvestigationTarget } from '@/lib/aiEvidence'

export type AiStatus = {
  enabled: boolean
  ready: boolean
  provider: string
  model: string
}

export type AiResourceRef = {
  kind: string
  namespace?: string
  name: string
  href: string
  console?: string
  label?: string
}

export type AiChatMessage = {
  role: 'user' | 'assistant'
  content: string
  clusterId?: string
  clusterName?: string
  namespace?: string
  at?: string
  investigation?: Investigation
  resources?: AiResourceRef[]
  tools?: { name: string; ok?: boolean; content?: string }[]
}

export type AiStreamHandlers = {
  onToolCall?: (name: string, args: unknown) => void
  onToolResult?: (name: string, ok: boolean, content: string) => void
  onResources?: (items: AiResourceRef[]) => void
  onInvestigation?: (report: Investigation) => void
  onMessage?: (content: string) => void
  onError?: (message: string) => void
  onDone?: () => void
}

export function getAiStatus() {
  return apiGet<AiStatus>('/api/v1/ai/status')
}

/** SSE chat — uses fetch so Authorization header works. */
export async function streamAiChat(
  messages: { role: string; content: string }[],
  opts: {
    clusterId: string; token: string | null; namespace?: string; skillId?: string
    language?: string; signal?: AbortSignal; investigate?: InvestigationTarget
  },
  handlers: AiStreamHandlers,
): Promise<void> {
  if (!opts.token || opts.token !== getToken() || !opts.clusterId) throw new Error('Account or cluster unavailable')
  const qs = new URLSearchParams({ clusterId: opts.clusterId })
  const url = '/api/v1/ai/chat?' + qs
  const language = (opts.language || 'en').toLowerCase().startsWith('zh') ? 'zh' : 'en'

  const res = await fetch(url, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${opts.token}`,
    },
    body: JSON.stringify({
      messages: messages.slice(-39),
      investigate: opts.investigate,
      namespace: opts.namespace || '',
      skill_id: opts.skillId || '',
      language,
    }),
    signal: opts.signal,
  })

  if (!res.ok) {
    let msg = `AI chat failed (${res.status})`
    try {
      const j = await res.json()
      msg = j?.message || j?.error || msg
    } catch {
      /* ignore */
    }
    handlers.onError?.(msg)
    return
  }

  const reader = res.body?.getReader()
  if (!reader) {
    handlers.onError?.('No response stream')
    return
  }

  const decoder = new TextDecoder()
  let buf = ''
  let receivedReport = false

  while (true) {
    const { done, value } = await reader.read()
    if (opts.signal?.aborted || getToken() !== opts.token) {
      await reader.cancel()
      return
    }
    if (done) break
    buf += decoder.decode(value, { stream: true })
    const chunks = buf.split(/\r?\n\r?\n/)
    buf = chunks.pop() || ''
    for (const chunk of chunks) {
      const lines = chunk.split(/\r?\n/)
      let eventName = 'message'
      let dataLine = ''
      for (const line of lines) {
        if (line.startsWith('event:')) eventName = line.slice(6).trim()
        if (line.startsWith('data:')) dataLine += line.slice(5).trim()
      }
      if (!dataLine) continue
      let data: any = {}
      try {
        data = JSON.parse(dataLine)
      } catch {
        continue
      }
      if (opts.investigate && !['investigation', 'message', 'done', 'error'].includes(eventName)) {
        await reader.cancel()
        throw new Error('Unexpected investigation event')
      }
      switch (eventName) {
        case 'tool_call':
          handlers.onToolCall?.(data.name, data.arguments)
          break
        case 'tool_result':
          handlers.onToolResult?.(data.name, Boolean(data.ok), String(data.content || ''))
          break
        case 'investigation':
          if (!opts.investigate || receivedReport || !validInvestigation(data, opts.clusterId, opts.investigate)) {
            await reader.cancel()
            throw new Error('Unexpected investigation target')
          }
          receivedReport = true
          handlers.onInvestigation?.(data)
          break
        case 'resources':
          handlers.onResources?.(data.items || [])
          break
        case 'message':
          if (opts.investigate && !receivedReport) {
            await reader.cancel()
            throw new Error('Missing investigation evidence')
          }
          handlers.onMessage?.(String(data.content || ''))
          break
        case 'error':
          handlers.onError?.(String(data.message || 'AI error'))
          await reader.cancel()
          return
        case 'done':
          await reader.cancel()
          if (opts.investigate && !receivedReport) throw new Error('Missing investigation evidence')
          handlers.onDone?.()
          return
      }
    }
  }
  if (opts.investigate) throw new Error('Incomplete investigation stream')
  handlers.onDone?.()
}
