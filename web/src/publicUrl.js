// 公网地址设置：保存在当前设备本地（localStorage + 桌面客户端本地文件），
// 不依赖服务器连接即可读取与修改。分享链接、连接方式列表会优先使用它。
const KEY = 'ff_public_url'

export function normalizePublicUrl(raw) {
  let s = String(raw || '').trim()
  if (!s) return ''
  if (!/^https?:\/\//i.test(s)) {
    if (/^[a-z][a-z0-9+.-]*:\/\//i.test(s)) return ''
    s = 'http://' + s
  }
  try {
    const u = new URL(s)
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return ''
    if (!u.hostname) return ''
    if (!u.port && u.protocol === 'http:') u.port = '8080'
    const path = u.pathname.replace(/\/+$/, '')
    return u.origin + path
  } catch (e) {
    return ''
  }
}

function nativeBridge() {
  return (typeof window !== 'undefined' && window.FireflyNative) ? window.FireflyNative : null
}

export function readPublicUrl() {
  try {
    const local = localStorage.getItem(KEY)
    if (local) return normalizePublicUrl(local)
  } catch (e) {
    /* ignore */
  }
  const n = nativeBridge()
  if (n && typeof n.getPublicUrl === 'function') {
    try {
      const v = n.getPublicUrl()
      if (v) return normalizePublicUrl(v)
    } catch (e) {
      /* ignore */
    }
  }
  return ''
}

export function savePublicUrl(raw) {
  const v = normalizePublicUrl(raw)
  try {
    if (v) localStorage.setItem(KEY, v)
    else localStorage.removeItem(KEY)
  } catch (e) {
    /* ignore */
  }
  const n = nativeBridge()
  if (n && typeof n.setPublicUrl === 'function') {
    try { n.setPublicUrl(v) } catch (e) { /* ignore */ }
  }
  return v
}

export function shareBaseUrl() {
  return readPublicUrl() || (typeof window !== 'undefined' ? window.location.origin : '')
}
