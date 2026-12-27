import { afterEach, describe, it, expect, vi } from 'vitest'
import { streamPlanning } from './planning'
vi.mock('./api/helpers', () => ({
  getAuthHeaders: () => ({}),
  handleJSONResponse: async (r: Response) => {
    if (!r.ok) throw new Error('HTTP error')
    return r.json()
  },
}))
afterEach(() => vi.unstubAllGlobals())
function reply(chunks: string[]) {
  const encoder = new TextEncoder()
  vi.stubGlobal(
    'fetch',
    vi.fn(
      async () =>
        new Response(
          new ReadableStream({
            start(c) {
              for (const part of chunks) c.enqueue(encoder.encode(part))
              c.close()
            },
          }),
          { status: 200 }
        )
    )
  )
}
describe('planning stream completion', () => {
  it('rejects silent EOF without a terminal event and never retries', async () => {
    reply([
      'data: {"type":"tool_result","data":{"name":"get_candles","ok":true}}\n\n',
    ])
    await expect(
      streamPlanning({}, new AbortController().signal, () => {})
    ).rejects.toThrow('ended without a result')
    expect(fetch).toHaveBeenCalledTimes(1)
  })
  it('accepts a CRLF terminal frame split across chunks', async () => {
    reply(['data: {"type":"done","data":{"ok":true}}\r', '\n\r\n'])
    const events: string[] = []
    await streamPlanning({}, new AbortController().signal, (e) =>
      events.push(e.type)
    )
    expect(events).toEqual(['done'])
  })
  it('accepts a terminal event without a space after the data colon', async () => {
    reply(['data:{"type":"outcome","data":{"drafts":0}}\n\n'])
    const onEvent = vi.fn()
    await streamPlanning({}, new AbortController().signal, onEvent)
    expect(onEvent).toHaveBeenCalledExactlyOnceWith({
      type: 'outcome',
      data: { drafts: 0 },
    })
    expect(fetch).toHaveBeenCalledTimes(1)
  })
  it('joins data fields once per event across split CRLF and CR lines', async () => {
    reply([
      ': heartbeat\r\nevent: message\r\ndata: {"type":"assistant",\r',
      '\ndata: "data":{"message":"hello"}}\r\n\r',
      '\ndata: {"type":"done","data":{"ok":true}}\r\r',
    ])
    const onEvent = vi.fn()
    await streamPlanning({}, new AbortController().signal, onEvent)
    expect(onEvent.mock.calls).toEqual([
      [{ type: 'assistant', data: { message: 'hello' } }],
      [{ type: 'done', data: { ok: true } }],
    ])
  })
  it('does not dispatch an unterminated event at EOF', async () => {
    reply(['data: {"type":"done","data":{"ok":true}}\r', '\n'])
    const onEvent = vi.fn()
    await expect(
      streamPlanning({}, new AbortController().signal, onEvent)
    ).rejects.toThrow('ended without a result')
    expect(onEvent).not.toHaveBeenCalled()
  })
  it('surfaces a timeout error without making a second paid request', async () => {
    reply([
      'data: {"type":"error","data":{"message":"Planning reached its time limit"}}\n\n',
      'data: {"type":"done","data":{"ok":false}}\n\n',
    ])
    const events: unknown[] = []
    await streamPlanning({}, new AbortController().signal, (e) =>
      events.push(e)
    )
    expect(events[0]).toMatchObject({
      type: 'error',
      data: { message: 'Planning reached its time limit' },
    })
    expect(fetch).toHaveBeenCalledTimes(1)
  })
})
