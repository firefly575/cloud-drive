// Bridge between the native Android launcher's hardware/gesture back key and
// the web app. Components register handlers with a priority; the highest
// priority handler that returns true consumes the back press. If nothing
// consumes it, the native shell treats it as "exit the app".
const handlers = []

export function registerBackHandler(fn, priority = 0) {
  const entry = { fn, priority }
  handlers.push(entry)
  handlers.sort((a, b) => b.priority - a.priority)
  return () => {
    const i = handlers.indexOf(entry)
    if (i >= 0) handlers.splice(i, 1)
  }
}

export function runBackHandlers() {
  for (const h of handlers) {
    try {
      if (h.fn()) return true
    } catch (e) {
      /* a broken handler must not block the others */
    }
  }
  return false
}

export function installBackBridge() {
  window.__fireflyBack = () => runBackHandlers()
}
