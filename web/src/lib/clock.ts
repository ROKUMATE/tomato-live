// The server's clock. A phone's own time can be minutes off, and "seen 5 s ago" would
// be wrong with it.
let ahead = 0

/** Every answer of the server says what time it is there, to the second. */
export function learnTime(headers: Headers, received = Date.now()): void {
  const date = Date.parse(headers.get('Date') ?? '')
  if (!Number.isNaN(date)) ahead = date + 500 - received
}

/** A moment of this browser's clock, on the server's. */
export const onServer = (at: number): number => at + ahead

/** The time now on the server, in ms. */
export const serverNow = (): number => Date.now() + ahead
