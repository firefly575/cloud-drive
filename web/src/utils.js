export function formatBytes(n, digits = 1) {
  n = Number(n) || 0
  if (n < 0) return '0 B'
  if (n < 1024) return `${n} B`
  const units = ['KB', 'MB', 'GB', 'TB', 'PB']
  let i = -1
  do {
    n /= 1024
    i++
  } while (n >= 1024 && i < units.length - 1)
  return `${n.toFixed(n >= 100 ? 0 : n >= 10 ? 1 : digits)} ${units[i]}`
}

export function formatSpeed(bps) {
  if (!bps || bps <= 0) return '0 B/s'
  return `${formatBytes(bps)}/s`
}

export function formatETA(sec) {
  if (sec == null || !isFinite(sec) || sec < 0) return '--'
  if (sec < 1) return '<1 秒'
  if (sec < 60) return `${Math.ceil(sec)} 秒`
  if (sec < 3600) {
    const m = Math.floor(sec / 60)
    const s = Math.round(sec % 60)
    return `${m} 分 ${s} 秒`
  }
  const h = Math.floor(sec / 3600)
  const m = Math.round((sec % 3600) / 60)
  return `${h} 小时 ${m} 分`
}

const pad = (x) => String(x).padStart(2, '0')

export function formatDate(ts) {
  if (!ts) return '—'
  const d = new Date(ts * 1000)
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function formatShortDate(ts) {
  if (!ts) return '—'
  const d = new Date(ts * 1000)
  const now = new Date()
  if (d.getFullYear() === now.getFullYear()) return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

/** Long names in transfer rows show only the first five characters. */
export function shortFileName(name, limit = 10) {
  const chars = Array.from(String(name || ''))
  if (chars.length <= limit) return chars.join('')
  return chars.slice(0, 5).join('') + '…'
}

export function firstChars(name, n = 5) {
  return Array.from(String(name || '')).slice(0, n).join('')
}

export function extOf(name) {
  const base = String(name || '').split('/').pop()
  const i = base.lastIndexOf('.')
  if (i <= 0) return ''
  return base.slice(i + 1).toLowerCase()
}

export function fileTypeLabel(file) {
  if (!file) return 'FILE'
  if (file.is_dir) return 'DIR'
  const e = extOf(file.name)
  return (e || 'file').toUpperCase().slice(0, 5)
}

const IMAGE_EXT = new Set(['jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp', 'avif'])
const VIDEO_EXT = new Set(['mp4', 'm4v', 'webm', 'ogv', 'mov', 'mkv', 'avi', 'm2ts'])
const AUDIO_EXT = new Set(['mp3', 'wav', 'flac', 'aac', 'm4a', 'ogg', 'opus'])
const TEXT_EXT = new Set([
  'txt', 'md', 'log', 'py', 'c', 'h', 'cpp', 'hpp', 'cc', 'js', 'mjs', 'cjs', 'jsx', 'ts', 'tsx', 'go', 'java', 'rs',
  'json', 'yml', 'yaml', 'toml', 'ini', 'conf', 'cfg', 'sh', 'bat', 'ps1', 'sql', 'csv', 'xml', 'html', 'htm', 'css',
  'svg', 'vue', 'rb', 'php', 'pl', 'lua', 'r', 'kt', 'swift', 'dart', 'env', 'gitignore', 'dockerfile', 'makefile',
])
const DOCX_EXT = new Set(['docx'])
const PPTX_EXT = new Set(['pptx'])

export function fileKind(file) {
  if (!file) return 'other'
  if (file.is_dir) return 'dir'
  const ext = extOf(file.name)
  const mime = String(file.mime || '').toLowerCase()
  if (ext === 'pdf' || mime === 'application/pdf') return 'pdf'
  if (ext === 'docx' || mime.includes('wordprocessingml')) return 'docx'
  if (ext === 'pptx' || mime.includes('presentationml')) return 'pptx'
  if (IMAGE_EXT.has(ext) || mime.startsWith('image/')) {
    if (ext === 'svg') return 'text'
    return 'image'
  }
  if (VIDEO_EXT.has(ext) || mime.startsWith('video/')) return 'video'
  if (AUDIO_EXT.has(ext) || mime.startsWith('audio/')) return 'audio'
  if (TEXT_EXT.has(ext) || mime.startsWith('text/') || mime.includes('json') || mime.includes('xml')) return 'text'
  return 'other'
}

export function isEditableText(file) {
  if (!file || file.is_dir) return false
  const ext = extOf(file.name)
  const name = String(file.name || '').toLowerCase()
  return TEXT_EXT.has(ext) || name === '.env' || name === 'dockerfile' || name === 'makefile'
}

export function inlineUrl(file) {
  return `/api/files/${file.id}/download?inline=1`
}

export function downloadUrl(file, attach = false) {
  return `/api/files/${file.id}/download${attach ? '?download=1' : ''}`
}

export function thumbUrl(file) {
  return `/api/files/${file.id}/thumbnail?v=${encodeURIComponent(file.sha256 || file.updated_at || '')}`
}

export function mimeOfExt(name) {
  const ext = extOf(name)
  const map = {
    jpg: 'image/jpeg', jpeg: 'image/jpeg', png: 'image/png', gif: 'image/gif', webp: 'image/webp',
    mp4: 'video/mp4', webm: 'video/webm', mov: 'video/quicktime', mp3: 'audio/mpeg', wav: 'audio/wav',
    pdf: 'application/pdf', txt: 'text/plain', md: 'text/markdown', py: 'text/x-python', c: 'text/x-c',
  }
  return map[ext] || 'application/octet-stream'
}

export function clamp(n, a, b) {
  return Math.max(a, Math.min(b, n))
}

export function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms))
}
