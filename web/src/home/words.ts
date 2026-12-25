import { ApiError } from '../api/client'

export const REPO = 'https://github.com/ROKUMATE/tomato-live'

/** Why the demo didn't start. */
export function reasonOf(error: unknown): string {
  if (!(error instanceof ApiError)) return 'something went wrong. Try again.'
  if (error.code === 'LOCATION_STORE_UNAVAILABLE') return 'rider locations are not available right now. Wait a few seconds.'
  if (error.code === 'RATE_LIMITED') return 'too many demos at once. Wait a minute.'
  return error.status === 0 ? 'the server doesn’t answer. Wait a few seconds.' : 'the fault is on our side. Wait a few seconds.'
}
