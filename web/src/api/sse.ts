export interface ServerEvent {
  event: string
  data: string
}

/**
 * Reads a text/event-stream in whatever pieces the network delivers: a piece can end in
 * the middle of a line, of a CRLF or of a character. feed returns the events that are
 * complete.
 */
export class EventParser {
  private readonly decoder = new TextDecoder()
  private rest = ''
  private event = ''
  private data: string[] = []

  feed(bytes: Uint8Array): ServerEvent[] {
    this.rest += this.decoder.decode(bytes, { stream: true })
    const out: ServerEvent[] = []
    for (;;) {
      const end = /\r\n|\n|\r/.exec(this.rest)
      // A \r at the very end may be the first half of a \r\n.
      if (!end || (end[0] === '\r' && end.index === this.rest.length - 1)) return out
      const line = this.rest.slice(0, end.index)
      this.rest = this.rest.slice(end.index + end[0].length)
      this.line(line, out)
    }
  }

  private line(line: string, out: ServerEvent[]): void {
    if (line === '') {
      if (this.data.length > 0) out.push({ event: this.event || 'message', data: this.data.join('\n') })
      this.event = ''
      this.data = []
      return
    }
    const colon = line.indexOf(':')
    if (colon === 0) return // a comment: the heartbeat
    const field = colon < 0 ? line : line.slice(0, colon)
    const value = colon < 0 ? '' : line.slice(colon + 1).replace(/^ /, '')
    if (field === 'event') this.event = value
    if (field === 'data') this.data.push(value)
  }
}
