/** Calls f every ms, also in a tab that nobody looks at. Returns how to stop it. */
export function every(ms: number, f: () => void): () => void {
  let worker: Worker
  try {
    worker = new Worker(new URL('./ticker.worker.ts', import.meta.url), { type: 'module' })
  } catch {
    const timer = setInterval(f, ms)
    return () => clearInterval(timer)
  }
  let timer: ReturnType<typeof setInterval> | undefined
  worker.onmessage = f
  worker.onerror = () => {
    timer ??= setInterval(f, ms) // its file didn't load
  }
  worker.postMessage(ms)
  return () => {
    worker.terminate()
    clearInterval(timer)
  }
}
