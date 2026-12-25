const MINUTE = 60_000

/** The big number: whole minutes, never 0 before the order is there. */
export const minutesLeft = (etaSeconds: number): number => Math.max(1, Math.ceil(etaSeconds / 60))

/** Minutes over the promise. Less than one minute counts as on time. */
export function minutesLate(at: string, promised: string): number {
  const over = Date.parse(at) - Date.parse(promised)
  return over < MINUTE ? 0 : Math.ceil(over / MINUTE)
}

/** "8:50 pm", in the reader's own time zone. */
export function clock(at: string | number): string {
  const d = new Date(at)
  return `${bareClock(at)} ${d.getHours() < 12 ? 'am' : 'pm'}`
}

/** "8:50", where the half of the day is clear. */
export function bareClock(at: string | number): string {
  const d = new Date(at)
  return `${d.getHours() % 12 || 12}:${String(d.getMinutes()).padStart(2, '0')}`
}

/** "5 s ago". now is the server's time. */
export function ago(at: string, now: number): string {
  const seconds = Math.max(0, Math.round((now - Date.parse(at)) / 1000))
  if (seconds < 60) return `${seconds} s ago`
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min ago`
  return `${Math.floor(seconds / 3600)} h ago`
}
