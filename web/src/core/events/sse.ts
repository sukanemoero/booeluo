// Server-sent events over fetch (not EventSource): every event name of the
// job stream (`job.*`, `step.*`, `storage.*`, `metadata.*`, `reset`, `end`)
// reaches one handler, and the resume cursor is ours to control.

export interface SseMessage {
  id: string | null
  event: string
  data: string
}

/** Incremental text/event-stream parser (WHATWG rules for the fields we use). */
export class SseParser {
  private buf = ''
  private data: string[] = []
  private event = ''
  private id: string | null = null
  lastEventId: string | null = null
  retry: number | null = null

  push(chunk: string): SseMessage[] {
    this.buf += chunk
    const out: SseMessage[] = []
    for (;;) {
      const m = /\r\n|\r|\n/.exec(this.buf)
      if (!m) break
      const line = this.buf.slice(0, m.index)
      this.buf = this.buf.slice(m.index + m[0].length)
      const msg = this.line(line)
      if (msg) out.push(msg)
    }
    return out
  }

  private line(line: string): SseMessage | null {
    if (line === '') {
      if (this.data.length === 0) {
        this.event = ''
        this.id = null
        return null
      }
      if (this.id !== null) this.lastEventId = this.id
      const msg = { id: this.id ?? this.lastEventId, event: this.event || 'message', data: this.data.join('\n') }
      this.data = []
      this.event = ''
      this.id = null
      return msg
    }
    if (line.startsWith(':')) return null
    const i = line.indexOf(':')
    const field = i < 0 ? line : line.slice(0, i)
    let value = i < 0 ? '' : line.slice(i + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    switch (field) {
      case 'data':
        this.data.push(value)
        break
      case 'event':
        this.event = value
        break
      case 'id':
        if (!value.includes('\0')) this.id = value
        break
      case 'retry':
        if (/^\d+$/.test(value)) this.retry = Number(value)
        break
    }
    return null
  }
}
