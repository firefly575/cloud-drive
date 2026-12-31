// Preview cache lives exclusively in this origin's IndexedDB database ("firefly-preview-cache").
// It never touches the browser/OS Downloads folder. System downloads are managed by the browser or shell.

const DB_NAME = 'firefly-preview-cache'
const STORE = 'entries'
const DB_VERSION = 1
const DIRTY_KEY = 'ff_cache_dirty'

function openDB() {
  return new Promise((resolve, reject) => {
    if (typeof indexedDB === 'undefined') {
      reject(new Error('IndexedDB unavailable'))
      return
    }
    const req = indexedDB.open(DB_NAME, DB_VERSION)
    req.onupgradeneeded = () => {
      const db = req.result
      if (!db.objectStoreNames.contains(STORE)) db.createObjectStore(STORE, { keyPath: 'key' })
    }
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

async function withStore(mode, fn) {
  let db
  try {
    db = await openDB()
  } catch (e) {
    return null
  }
  return new Promise((resolve) => {
    let tx
    try {
      tx = db.transaction(STORE, mode)
      const store = tx.objectStore(STORE)
      const out = fn(store)
      tx.oncomplete = () => {
        db.close()
        resolve(out && out.__req ? out.__req.result : out)
      }
      tx.onerror = () => {
        db.close()
        resolve(null)
      }
      tx.onabort = () => {
        db.close()
        resolve(null)
      }
    } catch (e) {
      db.close()
      resolve(null)
    }
  })
}

export function previewCacheEnabled() {
  return localStorage.getItem('ff_preview_cache') !== '0'
}

export function setPreviewCacheEnabled(v) {
  localStorage.setItem('ff_preview_cache', v ? '1' : '0')
}

export function clearCacheOnCloseEnabled() {
  return localStorage.getItem('ff_clear_on_close') !== '0'
}

export function setClearCacheOnClose(v) {
  localStorage.setItem('ff_clear_on_close', v ? '1' : '0')
}

export async function cacheGet(key) {
  if (!previewCacheEnabled()) return null
  const row = await withStore('readonly', (store) => ({ __req: store.get(key) }))
  return row || null
}

export async function cachePut(key, value) {
  if (!previewCacheEnabled()) return
  const row = { key, ...value, ts: Date.now() }
  await withStore('readwrite', (store) => {
    store.put(row)
    return null
  })
}

export async function cacheList() {
  const rows = await withStore('readonly', (store) => ({ __req: store.getAll() }))
  if (!Array.isArray(rows)) return []
  return rows
    .map((r) => ({
      key: r.key,
      name: r.name || '',
      kind: r.kind || 'blob',
      size: r.size || 0,
      ts: r.ts || 0,
    }))
    .sort((a, b) => b.ts - a.ts)
}

export async function cacheStats() {
  const entries = await cacheList()
  return { entries, totalBytes: entries.reduce((s, e) => s + (e.size || 0), 0), count: entries.length }
}

export async function cacheClear() {
  const removed = await withStore('readwrite', (store) => {
    store.clear()
    return null
  })
  // Also drop any old Cache Storage buckets that this app may have created. Never touches downloads.
  try {
    if (typeof caches !== 'undefined') {
      const keys = await caches.keys()
      await Promise.all(keys.filter((k) => k.startsWith('firefly-preview')).map((k) => caches.delete(k)))
    }
  } catch (e) {
    /* ignore */
  }
  return removed !== null
}

/**
 * Deep scan: validate every entry owned by Firefly, remove malformed or stale (> 14 days) entries,
 * and report how much space is reclaimable. Only the Firefly IndexedDB store is touched.
 */
export async function cacheDeepScan({ staleDays = 14 } = {}) {
  const rows = await withStore('readonly', (store) => ({ __req: store.getAll() }))
  if (!Array.isArray(rows)) return { scanned: 0, removed: 0, freedBytes: 0, keptBytes: 0, staleCount: 0 }
  const now = Date.now()
  const cutoff = now - staleDays * 24 * 3600 * 1000
  const removeKeys = []
  let staleCount = 0
  let keptBytes = 0
  let freedBytes = 0
  for (const r of rows) {
    const size = r.size || 0
    const valid = r && typeof r.key === 'string' && r.key.includes(':') && (r.blob || typeof r.text === 'string' || typeof r.kind === 'string')
    if (!valid || !r.ts || r.ts < cutoff) {
      removeKeys.push(r.key)
      freedBytes += size
      if (valid) staleCount++
    } else {
      keptBytes += size
    }
  }
  if (removeKeys.length) {
    await withStore('readwrite', (store) => {
      for (const k of removeKeys) store.delete(k)
      return null
    })
  }
  return { scanned: rows.length, removed: removeKeys.length, freedBytes, keptBytes, staleCount }
}

export function cacheKey(file, kind) {
  return `${file.id}:${file.sha256 || file.updated_at || 0}:${kind}`
}

/** Called on pagehide/beforeunload when "close app clears cache" is enabled. */
export function scheduleAutoClearOnClose() {
  const run = () => {
    if (!clearCacheOnCloseEnabled()) return
    try {
      localStorage.setItem(DIRTY_KEY, '1')
    } catch (e) { /* ignore */ }
    // IndexedDB transactions started during pagehide usually finish; if not, the dirty flag cleans up next launch.
    cacheClear().catch(() => {})
  }
  window.addEventListener('pagehide', run)
  window.addEventListener('beforeunload', run)
}

/** Called once at startup: finish a cleanup that may have been interrupted by closing the page. */
export async function finishPendingAutoClear() {
  if (localStorage.getItem(DIRTY_KEY) === '1') {
    await cacheClear()
    localStorage.removeItem(DIRTY_KEY)
  }
}
