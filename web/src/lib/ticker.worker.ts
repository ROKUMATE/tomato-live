// Browsers slow the timers of a hidden tab down to one a minute. Those of a worker keep
// their time.
onmessage = (e: MessageEvent<number>) => {
  setInterval(() => postMessage(null), e.data)
}
