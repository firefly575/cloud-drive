import { reactive } from 'vue'
import { api, http } from './api'
import { downloadUrl, formatBytes, sleep } from './utils'
import { finishPendingAutoClear } from './cache'

export const state = reactive({
  user: null,
  authChecked: false,
  vault: { unlocked: false, expires_at: 0, busy: false, error: '' },
  caps: { hls: false, ffmpeg: false },
  tasks: [],
  uploadQueueOpen: true,
  refreshTick: 0,
  refreshSharesTick: 0,
  preview: null,
  shareFile: null,
  toast: { show: false, msg: '', type: 'ok' },
  dialogs: {
    vault: false,
    vaultAfter: null,
    confirm: { open: false },
    prompt: { open: false, password: false },
  },
})

// ---------------- Transfer concurrency settings ----------------
function readConcurrency(key, dflt) {
  const n = Number(localStorage.getItem(key))
  if (!Number.isFinite(n)) return dflt
  return Math.min(8, Math.max(1, Math.round(n)))
}
state.transfer = {
  uploadConcurrency: readConcurrency('ff_upload_concurrency', 2),
  downloadConcurrency: readConcurrency('ff_download_concurrency', 2),
}
export function setUploadConcurrency(n) {
  const v = Math.min(8, Math.max(1, Math.round(Number(n) || 1)))
  state.transfer.uploadConcurrency = v
  localStorage.setItem('ff_upload_concurrency', String(v))
  pumpUploads()
  return v
}
export function setDownloadConcurrency(n) {
  const v = Math.min(8, Math.max(1, Math.round(Number(n) || 1)))
  state.transfer.downloadConcurrency = v
  localStorage.setItem('ff_download_concurrency', String(v))
  pumpDownloads()
  return v
}

// ---------------- Toast ----------------
let toastTimer = null
export function toast(msg, type = 'ok', ms = 2800) {
  state.toast.msg = msg
  state.toast.type = type
  state.toast.show = true
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => {
    state.toast.show = false
  }, ms)
}

// ---------------- Confirm / Prompt dialogs ----------------
let confirmResolver = null
export function askConfirm(opts) {
  return new Promise((resolve) => {
    confirmResolver = resolve
    state.dialogs.confirm = {
      open: true,
      title: opts.title || '请确认',
      message: opts.message || '',
      confirmText: opts.confirmText || '确定',
      cancelText: opts.cancelText || '取消',
      danger: !!opts.danger,
    }
  })
}
export function resolveConfirm(value) {
  state.dialogs.confirm.open = false
  const r = confirmResolver
  confirmResolver = null
  if (r) r(value)
}

let promptResolver = null
export function askPrompt(opts) {
  return new Promise((resolve) => {
    promptResolver = resolve
    state.dialogs.prompt = {
      open: true,
      title: opts.title || '输入名称',
      label: opts.label || '',
      value: opts.value || '',
      placeholder: opts.placeholder || '',
      confirmText: opts.confirmText || '确定',
      maxlength: opts.maxlength || 200,
      password: !!opts.password,
    }
  })
}
export function resolvePrompt(value) {
  state.dialogs.prompt.open = false
  const r = promptResolver
  promptResolver = null
  if (r) r(value)
}

// ---------------- Auth ----------------
export async function initAuth() {
  if (state.authChecked) return state.user
  try {
    const r = await api('/api/auth/me')
    state.user = r.user
  } catch (e) {
    state.user = null
  }
  state.authChecked = true
  return state.user
}

export async function login(username, token) {
  const r = await http.post('/api/auth/login', { username, token })
  state.user = r.user
  state.authChecked = true
  await refreshVaultStatus()
  await loadCaps()
  return r.user
}

export async function register(username, token, token2, email, code) {
  const r = await http.post('/api/auth/register', { username, token, token2, email, code })
  state.user = r.user
  state.authChecked = true
  state.vault.unlocked = false
  await loadCaps()
  return r.user
}

export async function logout() {
  try {
    await http.post('/api/auth/logout', {})
  } catch (e) {
    /* ignore */
  }
  state.user = null
  state.authChecked = true
  state.vault.unlocked = false
  state.vault.expires_at = 0
  state.tasks = []
  state.uploadQueueOpen = true
  state.preview = null
  state.shareFile = null
}

export async function loadCaps() {
  try {
    const c = await api('/api/system/capabilities')
    state.caps = { hls: !!c.hls, ffmpeg: !!c.ffmpeg, chunk_rules: c.chunk_rules }
  } catch (e) {
    /* ignore */
  }
}

// ---------------- Vault ----------------
export async function refreshVaultStatus() {
  try {
    const r = await api('/api/vault/status')
    state.vault.unlocked = !!r.unlocked
    state.vault.expires_at = r.expires_at || 0
  } catch (e) {
    state.vault.unlocked = false
  }
}

export function openVaultUnlock(after = null) {
  state.vault.error = ''
  state.dialogs.vaultAfter = after
  state.dialogs.vault = true
}

export function closeVaultUnlock() {
  state.dialogs.vault = false
  state.dialogs.vaultAfter = null
  state.vault.error = ''
}

export async function submitVaultUnlock(token) {
  if (state.vault.busy) return false
  state.vault.busy = true
  state.vault.error = ''
  try {
    const r = await http.post('/api/vault/unlock', { token })
    state.vault.unlocked = true
    state.vault.expires_at = r.expires_at || 0
    const after = state.dialogs.vaultAfter
    state.dialogs.vault = false
    state.dialogs.vaultAfter = null
    toast('加密空间已解锁')
    if (typeof after === 'function') after()
    return true
  } catch (e) {
    state.vault.error = e.message || '解锁失败'
    return false
  } finally {
    state.vault.busy = false
  }
}

export async function lockVault() {
  try {
    await http.post('/api/vault/lock', {})
  } catch (e) {
    /* ignore */
  }
  state.vault.unlocked = false
  state.vault.expires_at = 0
  toast('已锁定加密空间')
}

/** Call when an API error may mean the vault lock expired. Returns true when handled as lock error. */
export function handleVaultError(e) {
  if (e && e.status === 423) {
    state.vault.unlocked = false
    openVaultUnlock()
    toast('加密空间已锁定，请输入密码解锁', 'err')
    return true
  }
  return false
}

// ---------------- Preview / Share dialogs ----------------
export function openPreview(file) {
  state.preview = file
}
export function closePreview() {
  state.preview = null
}
export function openShare(file) {
  state.shareFile = file
}
export function closeShare() {
  state.shareFile = null
}

// ---------------- App boot ----------------
export async function initApp() {
  await finishPendingAutoClear()
  await refreshVaultStatus()
  await loadCaps()
}

export async function onUnauthorized() {
  state.user = null
  state.vault.unlocked = false
  state.authChecked = true
}

// =====================================================================
// Transfers (uploads + downloads)
// =====================================================================

const activeUploads = new Set()
const activeDownloads = new Set()
const xhrSets = new Map() // taskId -> Set<XMLHttpRequest>
const upStates = new Map() // taskId -> internal upload state
const dlCtrls = new Map() // taskId -> { controller, parts: [], received: 0 }
const transferStats = new Map() // taskId -> { samples: [] }
const HASH_WORKER_URL = new URL('./workers/sha256.worker.js', import.meta.url)
const UPLOAD_CONCURRENCY = 4
const MAX_RETRIES = 3

const taskById = (id) => state.tasks.find((t) => t.id === id)
const nextId = (prefix) => `${prefix}-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`

function abortXHRs(taskId) {
  const set = xhrSets.get(taskId)
  if (!set) return
  for (const xhr of Array.from(set)) {
    try {
      xhr.abort()
    } catch (e) {
      /* ignore */
    }
  }
  xhrSets.delete(taskId)
}

function resetSpeed(taskId) {
  transferStats.set(taskId, { samples: [] })
}

function updateSpeed(task, transferred, now = performance.now()) {
  let st = transferStats.get(task.id)
  if (!st) {
    st = { samples: [] }
    transferStats.set(task.id, st)
  }
  st.samples.push({ t: now, b: transferred })
  while (st.samples.length > 2 && now - st.samples[0].t > 4500) st.samples.shift()
  const first = st.samples[0]
  const dt = (now - first.t) / 1000
  if (dt >= 0.3) {
    const bps = Math.max(0, (transferred - first.b) / dt)
    task.speed = bps
    task.eta = bps > 1 ? Math.max(0, (task.size - transferred) / bps) : null
  }
}

export function activeTaskCount() {
  return state.tasks.filter((t) => ['queued', 'hashing', 'checking', 'uploading', 'merging', 'downloading'].includes(t.status)).length
}

// Floating upload queue panel: closing it only hides the panel; uploads keep running.
export function closeUploadQueue() {
  state.uploadQueueOpen = false
}

export function openUploadQueue() {
  state.uploadQueueOpen = true
}

// ---------- SHA-256 worker ----------------
let shaWorker = null
let shaSeq = 0
const shaPending = new Map()

function getShaWorker() {
  if (shaWorker) return shaWorker
  shaWorker = new Worker(HASH_WORKER_URL, { type: 'module' })
  shaWorker.onmessage = (ev) => {
    const { id, type } = ev.data || {}
    const p = shaPending.get(id)
    if (!p) return
    if (type === 'progress') {
      p.onProgress && p.onProgress(ev.data.progress)
    } else if (type === 'done') {
      shaPending.delete(id)
      p.resolve(ev.data.hash)
    } else {
      shaPending.delete(id)
      p.reject(new Error(ev.data.message || '文件校验失败'))
    }
  }
  shaWorker.onerror = () => {
    for (const p of shaPending.values()) p.reject(new Error('指纹计算线程异常'))
    shaPending.clear()
    try {
      shaWorker.terminate()
    } catch (e) {
      /* ignore */
    }
    shaWorker = null
  }
  return shaWorker
}

function hashFile(file, onProgress) {
  return new Promise((resolve, reject) => {
    const id = ++shaSeq
    shaPending.set(id, { resolve, reject, onProgress })
    getShaWorker().postMessage({ id, file, sliceSize: 4 * 1024 * 1024 })
  })
}

// ---------- Task factories ----------
function makeUploadTask(file, parentId, scope) {
  return {
    id: nextId('up'),
    kind: 'upload',
    file,
    fileId: null,
    name: file.name || '未命名文件',
    size: file.size || 0,
    mime: file.type || '',
    scope,
    parentId: parentId ?? null,
    status: 'queued',
    phase: '等待上传',
    progress: 0,
    uploaded: 0,
    transferred: 0,
    speed: 0,
    eta: null,
    paused: false,
    cancelledFlag: false,
    error: '',
    sessionId: null,
    chunkSize: 0,
    totalChunks: 0,
    doneChunks: 0,
    instant: false,
    hashProgress: 0,
    retries: 0,
    createdAt: Date.now(),
    updatedAt: Date.now(),
  }
}

function makeDownloadTask(file) {
  return {
    id: nextId('dl'),
    kind: 'download',
    file,
    fileId: file.id,
    name: file.name,
    size: file.size || 0,
    mime: file.mime || '',
    scope: file.scope || 'normal',
    parentId: null,
    status: 'queued',
    phase: '等待下载',
    progress: 0,
    uploaded: 0,
    transferred: 0,
    speed: 0,
    eta: null,
    paused: false,
    cancelledFlag: false,
    error: '',
    sessionId: null,
    chunkSize: 0,
    totalChunks: 0,
    doneChunks: 0,
    instant: false,
    createdAt: Date.now(),
    updatedAt: Date.now(),
  }
}

export function addUploads(fileList, parentId = null, scope = 'normal') {
  const files = Array.from(fileList || []).filter((f) => f && typeof f.size === 'number')
  if (!files.length) return
  if (scope === 'vault' && !state.vault.unlocked) {
    openVaultUnlock()
    return
  }
  state.uploadQueueOpen = true
  for (const f of files) {
    if (f.size === 0 && f.type === '') {
      // still valid: empty files are supported by the pipeline
    }
    state.tasks.unshift(makeUploadTask(f, parentId, scope))
  }
  pumpUploads()
}

export function downloadFiles(files) {
  const list = Array.from(files || []).filter((f) => f && !f.is_dir)
  if (!list.length) {
    toast('请先选择要下载的文件', 'err')
    return
  }
  const native = window.FireflyNative
  if (native && typeof native.downloadFile === 'function') {
    let ok = 0
    for (const f of list) {
      const abs = new URL(downloadUrl(f, true), window.location.origin).href
      try {
        native.downloadFile(abs, f.name)
        ok++
        const t = makeDownloadTask(f)
        t.status = 'done'
        t.progress = 100
        t.transferred = f.size || 0
        t.phase = '已交给系统下载器'
        state.tasks.unshift(t)
      } catch (e) {
        toast(`无法调用系统下载器：${f.name}`, 'err')
      }
    }
    if (ok) toast(`已交给系统下载器 ${ok} 个文件，可在通知栏查看进度`)
    return
  }
  for (const f of list) state.tasks.unshift(makeDownloadTask(f))
  pumpDownloads()
}

function pruneDoneTasks() {
  const done = state.tasks.filter((t) => t.status === 'done')
  if (done.length <= 80) return
  const removeIds = new Set(done.slice(80).map((t) => t.id))
  state.tasks = state.tasks.filter((t) => !removeIds.has(t.id))
}

function chunkLen(idx, chunkSize, size) {
  return idx === Math.ceil(size / chunkSize) - 1 ? size - idx * chunkSize : chunkSize
}

function bytesForIndices(set, chunkSize, size) {
  let n = 0
  if (chunkSize <= 0 || size <= 0) return 0
  for (const i of set) n += chunkLen(Number(i), chunkSize, size)
  return n
}

function recalcUpload(task, st) {
  let inflight = 0
  for (const k in st.inflight) inflight += st.inflight[k] || 0
  const eff = Math.min(task.size, st.doneBytes + inflight)
  task.uploaded = eff
  task.progress = task.size > 0 ? Math.min(100, (eff / task.size) * 100) : task.status === 'done' ? 100 : 0
  task.updatedAt = Date.now()
  if (task.status === 'uploading') updateSpeed(task, eff)
}

function putChunk(task, idx, blob, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    let set = xhrSets.get(task.id)
    if (!set) {
      set = new Set()
      xhrSets.set(task.id, set)
    }
    set.add(xhr)
    const cleanup = () => {
      set.delete(xhr)
      if (!set.size) xhrSets.delete(task.id)
    }
    xhr.open('PUT', `/api/upload/${task.sessionId}/chunk/${idx}`)
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.upload.onprogress = (ev) => {
      if (ev.lengthComputable) onProgress(Math.min(blob.size, ev.loaded))
    }
    xhr.onload = () => {
      cleanup()
      if (xhr.status >= 200 && xhr.status < 300) {
        onProgress(blob.size)
        resolve()
      } else {
        let data = null
        try {
          data = JSON.parse(xhr.responseText)
        } catch (e) {
          /* ignore */
        }
        const err = new Error((data && data.message) || `分块上传失败（${xhr.status}）`)
        err.status = xhr.status
        err.code = data && data.error
        if (xhr.status === 423) state.vault.unlocked = false
        reject(err)
      }
    }
    xhr.onerror = () => {
      cleanup()
      const err = new Error('网络中断')
      err.network = true
      reject(err)
    }
    xhr.onabort = () => {
      cleanup()
      const err = new Error('已中断')
      err.aborted = true
      reject(err)
    }
    xhr.send(blob)
  })
}

async function runPool(items, limit, worker) {
  let next = 0
  let firstErr = null
  const runners = Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (true) {
      if (firstErr) return
      const my = next++
      if (my >= items.length) return
      try {
        await worker(items[my])
      } catch (e) {
        if (!firstErr) firstErr = e
        return
      }
    }
  })
  await Promise.all(runners)
  if (firstErr) throw firstErr
}

function isStopped(t) {
  return !!(t && (t.paused || t.cancelledFlag))
}

function finishUpload(t, file, instant) {
  t.status = 'done'
  t.progress = 100
  t.uploaded = t.size
  t.doneChunks = t.totalChunks || Math.max(1, t.doneChunks)
  t.instant = !!instant
  t.phase = instant ? '秒传完成' : '上传完成'
  t.paused = false
  t.speed = 0
  t.eta = 0
  t.error = ''
  t.fileId = file.id
  t.file = file
  t.sessionId = null
  t.hashProgress = 1
  t.updatedAt = Date.now()
  state.refreshTick++
  state.refreshSharesTick++
  if (state.preview && state.preview.id === file.id) state.preview = file
  toast(instant ? `秒传成功：${t.name}` : `上传完成：${t.name}`)
}

async function runUpload(taskId) {
  const t = taskById(taskId)
  if (!t || t.status !== 'queued') return
  if (isStopped(t)) {
    t.status = 'paused'
    t.phase = '已暂停'
    return
  }
  const f = t.file
  const st = { inflight: {}, doneBytes: 0, done: new Set(), samples: [] }
  upStates.set(taskId, st)
  resetSpeed(taskId)

  // Phase 0: SHA-256 in a Web Worker (streamed slices, never loads the file into memory at once).
  t.status = 'hashing'
  t.phase = '计算文件指纹 0%'
  t.hashProgress = 0
  t.progress = 0
  t.uploaded = 0
  t.speed = 0
  t.eta = null
  t.error = ''
  t.instant = false
  t.sessionId = null
  t.doneChunks = 0
  t.totalChunks = 0
  t.updatedAt = Date.now()

  const hash = await hashFile(f, (p) => {
    const cur = taskById(taskId)
    if (!cur || cur.paused || cur.cancelledFlag) return
    cur.hashProgress = p
    cur.phase = `计算文件指纹 ${Math.round(p * 100)}%`
    cur.progress = p * 100
  })
  if (isStopped(t)) {
    if (t.paused && !t.cancelledFlag) {
      t.status = 'paused'
      t.phase = '已暂停'
    }
    return
  }

  // Step 1: instant upload (秒传) lookup.
  t.status = 'checking'
  t.phase = '秒传校验'
  const check = await http.post('/api/upload/check', {
    hash,
    size: f.size,
    name: t.name,
    parent_id: t.parentId,
    scope: t.scope,
  })
  if (isStopped(t)) {
    if (t.paused && !t.cancelledFlag) {
      t.status = 'paused'
      t.phase = '已暂停'
    }
    return
  }
  if (check && check.hit) {
    finishUpload(t, check.file, true)
    return
  }
  if (t.cancelledFlag) return

  // Step 2: resumable upload init.
  t.phase = '初始化上传会话'
  const init = await http.post('/api/upload/init', {
    hash,
    size: f.size,
    name: t.name,
    parent_id: t.parentId,
    scope: t.scope,
  })
  if (isStopped(t)) {
    if (t.paused && !t.cancelledFlag) {
      t.status = 'paused'
      t.phase = '已暂停'
    }
    return
  }
  t.sessionId = init.session_id
  t.chunkSize = init.chunk_size
  t.totalChunks = init.total_chunks
  const cs = init.chunk_size
  const total = init.total_chunks
  st.done = new Set((init.uploaded || []).map(Number))
  st.inflight = {}
  st.doneBytes = bytesForIndices(st.done, cs, f.size)
  t.doneChunks = st.done.size
  recalcUpload(t, st)

  const missingList = () => {
    const arr = []
    for (let i = 0; i < total; i++) if (!st.done.has(i)) arr.push(i)
    return arr
  }
  let missing = missingList()
  let completeRounds = 0

  while (true) {
    if (isStopped(t)) {
      if (t.paused && !t.cancelledFlag) {
        t.status = 'paused'
        t.phase = '已暂停'
      }
      return
    }
    if (missing.length) {
      t.status = 'uploading'
      t.phase = init.resumed ? '断点续传' : '分块上传'
      t.updatedAt = Date.now()
      try {
        await runPool(missing, UPLOAD_CONCURRENCY, async (idx) => {
          if (isStopped(t)) throw Object.assign(new Error('已中断'), { aborted: true })
          const start = idx * cs
          const end = Math.min(f.size, start + cs)
          const expected = end - start
          const blob = f.slice(start, end)
          if (!t.sessionId) throw new Error('上传会话已失效')
          let lastErr = null
          for (let attempt = 0; attempt <= MAX_RETRIES; attempt++) {
            if (isStopped(t)) throw Object.assign(new Error('已中断'), { aborted: true })
            if (attempt > 0) {
              // Exponential backoff, then confirm with the server whether the chunk already landed.
              await sleep(Math.min(4000, 400 * Math.pow(2, attempt - 1)))
              if (isStopped(t)) throw Object.assign(new Error('已中断'), { aborted: true })
              try {
                const chk = await api(`/api/upload/${t.sessionId}/chunk/${idx}`)
                if (chk && chk.uploaded) {
                  st.done.add(idx)
                  st.inflight[idx] = 0
                  st.doneBytes = Math.min(t.size, st.doneBytes + expected)
                  t.doneChunks = st.done.size
                  st.doneBytes = bytesForIndices(st.done, cs, f.size)
                  recalcUpload(t, st)
                  return
                }
              } catch (e) {
                // If the session itself vanished, abort immediately; transient network errors fall through to retry.
                if (e.status === 404 || e.status === 423) throw e
              }
              const cur = taskById(taskId)
              if (cur) cur.phase = `分块 ${idx + 1} 重试 ${attempt}/${MAX_RETRIES}`
            }
            try {
              await putChunk(t, idx, blob, (loaded) => {
                st.inflight[idx] = loaded
                recalcUpload(t, st)
              })
              st.inflight[idx] = 0
              st.done.add(idx)
              t.doneChunks = st.done.size
              st.doneBytes = bytesForIndices(st.done, cs, f.size)
              delete st.inflight[idx]
              if (attempt > 0) t.retries += attempt
              recalcUpload(t, st)
              t.phase = init.resumed ? '断点续传' : '分块上传'
              return
            } catch (e) {
              st.inflight[idx] = 0
              recalcUpload(t, st)
              lastErr = e
              if (e.aborted || isStopped(t)) throw e
              if (e.status === 423) {
                state.vault.unlocked = false
                throw e
              }
              // Non-retryable client errors (except timeout / rate limit).
              if (e.status && e.status >= 400 && e.status < 500 && e.status !== 408 && e.status !== 429) throw e
            }
          }
          throw lastErr || new Error(`分块 ${idx + 1} 上传失败`)
        })
      } catch (e) {
        abortXHRs(taskId)
        if (isStopped(t)) {
          if (t.paused && !t.cancelledFlag) {
            t.status = 'paused'
            t.phase = '已暂停'
          }
          return
        }
        throw e
      }
    }
    if (isStopped(t)) {
      if (t.paused && !t.cancelledFlag) {
        t.status = 'paused'
        t.phase = '已暂停'
      }
      return
    }

    // Step 4: stream-merge on the server, verify hash, create metadata.
    t.status = 'merging'
    t.phase = '合并分块并校验完整性'
    t.updatedAt = Date.now()
    try {
      const done = await http.post(`/api/upload/${t.sessionId}/complete`, { hash })
      finishUpload(t, done.file, false)
      return
    } catch (e) {
      if (e.status === 409 && e.code === 'missing_chunks' && e.data && Array.isArray(e.data.missing)) {
        completeRounds++
        if (completeRounds > 4) throw new Error('服务器多次返回缺失分块，请重试上传')
        const missingSet = new Set(e.data.missing.map(Number))
        for (const m of missingSet) st.done.delete(m)
        st.doneBytes = bytesForIndices(st.done, cs, f.size)
        t.doneChunks = st.done.size
        recalcUpload(t, st)
        missing = missingList()
        continue
      }
      if (e.status === 423) state.vault.unlocked = false
      if (e.status === 422) throw new Error('文件完整性校验失败（合并后的哈希不一致），请重新上传')
      throw e
    }
  }
}

function pumpUploads() {
  const limit = Math.min(8, Math.max(1, Number(state.transfer.uploadConcurrency) || 1))
  while (activeUploads.size < limit) {
    // Oldest queued upload first (tasks are unshifted, so scan from the end).
    let nextTask = null
    for (let i = state.tasks.length - 1; i >= 0; i--) {
      const t = state.tasks[i]
      if (t.kind === 'upload' && t.status === 'queued' && !t.paused && !t.cancelledFlag && !activeUploads.has(t.id)) {
        nextTask = t
        break
      }
    }
    if (!nextTask) return
    const id = nextTask.id
    activeUploads.add(id)
    runUpload(id)
      .catch((e) => {
        const cur = taskById(id)
        if (!cur) return
        if (cur.paused) {
          cur.status = 'paused'
          cur.phase = '已暂停'
          return
        }
        if (cur.cancelledFlag || cur.status === 'done') return
        cur.status = 'error'
        cur.error = (e && e.message) || '上传失败'
        cur.phase = ''
        cur.speed = 0
        cur.eta = null
        cur.updatedAt = Date.now()
        if (e && e.status === 423) {
          state.vault.unlocked = false
          openVaultUnlock()
        }
        toast(`上传失败：${cur.name} — ${cur.error}`, 'err', 4200)
      })
      .finally(() => {
        activeUploads.delete(id)
        upStates.delete(id)
        pruneDoneTasks()
        pumpUploads()
      })
  }
}

// ---------- Downloads (streamed, resumable via Range) ----------
function pumpDownloads() {
  const limit = Math.min(8, Math.max(1, Number(state.transfer.downloadConcurrency) || 1))
  while (activeDownloads.size < limit) {
    let nextTask = null
    for (let i = state.tasks.length - 1; i >= 0; i--) {
      const t = state.tasks[i]
      if (t.kind === 'download' && t.status === 'queued' && !t.paused && !t.cancelledFlag && !activeDownloads.has(t.id)) {
        nextTask = t
        break
      }
    }
    if (!nextTask) return
    const id = nextTask.id
    activeDownloads.add(id)
    runDownload(id)
      .catch((e) => {
        const cur = taskById(id)
        if (!cur || cur.cancelledFlag || cur.paused) return
        cur.status = 'error'
        cur.error = (e && e.message) || '下载失败'
        cur.phase = ''
        cur.speed = 0
        cur.updatedAt = Date.now()
        toast(`下载失败：${cur.name} — ${cur.error}`, 'err', 4200)
      })
      .finally(() => {
        activeDownloads.delete(id)
        pumpDownloads()
      })
  }
}

function saveBlob(blob, name) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name || 'download'
  a.rel = 'noopener'
  a.style.display = 'none'
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 60000)
}

async function runDownload(taskId) {
  const t = taskById(taskId)
  if (!t) return
  let ctl = dlCtrls.get(taskId)
  if (!ctl) {
    ctl = { controller: new AbortController(), parts: [], received: 0 }
    dlCtrls.set(taskId, ctl)
  } else {
    ctl.controller = new AbortController()
  }
  t.status = 'downloading'
  t.error = ''
  t.phase = ctl.received > 0 ? '断点续传下载' : '下载中'
  t.updatedAt = Date.now()
  resetSpeed(taskId)
  const headers = {}
  if (ctl.received > 0) headers['Range'] = `bytes=${ctl.received}-`
  let res
  try {
    res = await fetch(downloadUrl(t.file), { headers, credentials: 'same-origin', signal: ctl.controller.signal })
  } catch (e) {
    if (e && e.name === 'AbortError') {
      if (t.paused && !t.cancelledFlag) {
        t.status = 'paused'
        t.phase = '已暂停'
      }
      return
    }
    throw new Error('网络连接失败')
  }
  if (res.status === 423) {
    state.vault.unlocked = false
    openVaultUnlock()
    throw new Error('加密空间已锁定，请先解锁')
  }
  if (!res.ok) {
    let msg = `下载失败（${res.status}）`
    try {
      const d = await res.json()
      if (d && d.message) msg = d.message
    } catch (e) {
      /* ignore */
    }
    const err = new Error(msg)
    err.status = res.status
    throw err
  }
  if (ctl.received > 0 && res.status !== 206) {
    // Server ignored Range (file changed) — start over.
    ctl.parts = []
    ctl.received = 0
  }
  const total = Number(res.headers.get('content-length')) + (res.status === 206 ? ctl.received : 0)
  if (total > 0) t.size = Math.max(t.size || 0, total)
  t.transferred = ctl.received
  const reader = res.body.getReader()
  while (true) {
    if (t.paused || t.cancelledFlag) {
      try {
        ctl.controller.abort()
      } catch (e) {
        /* ignore */
      }
      if (t.paused && !t.cancelledFlag) {
        t.status = 'paused'
        t.phase = '已暂停'
      }
      return
    }
    let chunk
    try {
      chunk = await reader.read()
    } catch (e) {
      if (t.paused || t.cancelledFlag || (e && e.name === 'AbortError')) {
        if (t.paused && !t.cancelledFlag) {
          t.status = 'paused'
          t.phase = '已暂停'
        }
        return
      }
      throw new Error('下载中断，可点击继续续传')
    }
    if (chunk.done) break
    const value = chunk.value
    if (!value || !value.byteLength) continue
    ctl.parts.push(value)
    ctl.received += value.byteLength
    t.transferred = ctl.received
    t.progress = t.size > 0 ? Math.min(100, (ctl.received / t.size) * 100) : 0
    t.updatedAt = Date.now()
    updateSpeed(t, ctl.received)
  }
  const blob = new Blob(ctl.parts, { type: t.file.mime || 'application/octet-stream' })
  saveBlob(blob, t.name)
  t.status = 'done'
  t.progress = 100
  t.transferred = t.size || ctl.received
  t.speed = 0
  t.eta = 0
  t.phase = '下载完成，已保存到系统下载位置'
  t.updatedAt = Date.now()
  dlCtrls.delete(taskId)
  state.tasks = state.tasks.filter((x) => x.id !== taskId || x.kind !== 'download' || x.status === 'done')
  toast(`下载完成：${t.name}，已保存到系统下载位置`)
}

export function pauseTask(id) {
  const t = taskById(id)
  if (!t) return
  if (['done', 'paused', 'error'].includes(t.status)) return
  t.paused = true
  if (t.kind === 'upload') {
    if (t.status === 'queued') {
      t.status = 'paused'
      t.phase = '已暂停'
      return
    }
    abortXHRs(id)
    // If it was merging/hashing, the runner notices the paused flag as soon as its current await resolves.
    if (t.status === 'hashing' || t.status === 'checking' || t.status === 'merging') {
      t.phase = '正在暂停…'
    }
  } else if (t.kind === 'download') {
    if (t.status === 'queued') {
      t.status = 'paused'
      t.phase = '已暂停'
      return
    }
    const ctl = dlCtrls.get(id)
    if (ctl && ctl.controller) {
      try {
        ctl.controller.abort()
      } catch (e) {
        /* ignore */
      }
    }
  }
}

export function resumeTask(id) {
  const t = taskById(id)
  if (!t) return
  if (t.kind === 'upload') {
    if (t.status === 'paused') {
      t.paused = false
      t.status = 'queued'
      t.phase = '等待续传'
      t.updatedAt = Date.now()
      pumpUploads()
    } else if (t.status === 'error') {
      t.paused = false
      t.cancelledFlag = false
      t.error = ''
      t.progress = 0
      t.uploaded = 0
      t.speed = 0
      t.eta = null
      t.retries = 0
      t.doneChunks = 0
      t.instant = false
      t.sessionId = null
      t.status = 'queued'
      t.phase = '等待重试'
      t.updatedAt = Date.now()
      pumpUploads()
    }
  } else if (t.kind === 'download') {
    if (t.status === 'paused' || t.status === 'error') {
      t.paused = false
      t.cancelledFlag = false
      t.error = ''
      t.status = 'queued'
      t.phase = '等待续传'
      t.updatedAt = Date.now()
      pumpDownloads()
    }
  }
}

/**
 * Remove a transfer task. For upload tasks the server is synchronized:
 *  - unfinished upload session → DELETE /api/upload/{sid} (temp chunks removed)
 *  - finished upload → DELETE /api/files/{fileId}/permanent (uploaded file removed from server & trash)
 * For download tasks only the local task is removed (server file is never touched).
 */
export async function removeTask(id) {
  const t = taskById(id)
  if (!t) return
  t.cancelledFlag = true
  if (t.kind === 'upload') {
    abortXHRs(id)
    const wasDone = t.status === 'done' && t.fileId
    const sid = t.sessionId
    if (sid) {
      try {
        await api(`/api/upload/${sid}`, { method: 'DELETE' })
      } catch (e) {
        /* session may already be gone */
      }
    }
    if (wasDone) {
      try {
        await api(`/api/files/${t.fileId}/permanent`, { method: 'DELETE' })
        toast(`已删除任务，并同步删除服务器上的「${t.name}」`)
        state.refreshTick++
        state.refreshSharesTick++
      } catch (e) {
        if (e.status === 404) {
          toast('任务已移除（服务器文件已不存在）')
        } else {
          toast(`移除任务失败：${e.message}`, 'err')
          return
        }
      }
    } else {
      toast('已取消上传并清理服务器临时分块')
    }
  } else {
    const ctl = dlCtrls.get(id)
    if (ctl && ctl.controller) {
      try {
        ctl.controller.abort()
      } catch (e) {
        /* ignore */
      }
    }
    dlCtrls.delete(id)
    toast('已移除下载任务')
  }
  state.tasks = state.tasks.filter((x) => x.id !== id)
  transferStats.delete(id)
  upStates.delete(id)
  pumpUploads()
  pumpDownloads()
}

/** Remove several tasks sequentially (used by the transfers page multi-select toolbar). */
export async function removeTasks(ids) {
  for (const id of ids) {
    await removeTask(id)
  }
}

/**
 * Remove a finished transfer task's record only. Unlike removeTask(), this never calls
 * the server and never removes any uploaded file from the netdisk or any downloaded
 * file from the user's device.
 */
export function removeTaskRecord(id) {
  const t = taskById(id)
  if (!t || t.status !== 'done') return
  state.tasks = state.tasks.filter((x) => x.id !== id)
  transferStats.delete(id)
  upStates.delete(id)
  dlCtrls.delete(id)
  toast(t.kind === 'upload' ? `已删除「${t.name}」的传输记录（网盘和磁盘文件保持不变）` : `已删除「${t.name}」的传输记录（已下载的文件保持不变）`)
}
