function messageFor(status, data) {
  if (data && data.message) return data.message
  switch (status) {
    case 400: return '请求参数有误'
    case 401: return '登录已失效，请重新登录'
    case 403: return '没有权限执行此操作'
    case 404: return '内容不存在或已被删除'
    case 409: return '操作冲突，请刷新后重试'
    case 413: return '文件过大'
    case 423: return '加密空间已锁定，请输入密码解锁'
    case 429: return '操作过于频繁，请稍后再试'
    case 500: return '服务器内部错误'
    case 502: case 503: case 504: return '服务暂时不可用'
    default: return `请求失败（${status}）`
  }
}

/**
 * Small fetch wrapper: JSON in/out, cookie auth, normalized errors.
 */
export async function api(path, options = {}) {
  const { method = 'GET', body, headers = {}, raw = false, signal } = options
  const opts = { method, credentials: 'same-origin', headers: { ...headers }, signal }
  if (body !== undefined) {
    if (body instanceof Blob || body instanceof ArrayBuffer || body instanceof Uint8Array || body instanceof FormData || typeof body === 'string') {
      opts.body = body
    } else {
      opts.body = JSON.stringify(body)
      opts.headers['Content-Type'] = 'application/json'
    }
  }
  let res
  try {
    res = await fetch(path, opts)
  } catch (e) {
    if (e && e.name === 'AbortError') throw e
    const err = new Error('网络连接失败，请检查服务端或 Tailscale 连接')
    err.status = 0
    err.network = true
    throw err
  }
  const ct = res.headers.get('content-type') || ''
  let data = null
  if (raw) {
    data = await res.text().catch(() => '')
  } else if (ct.includes('application/json')) {
    data = await res.json().catch(() => null)
  } else {
    data = await res.text().catch(() => '')
  }
  if (!res.ok) {
    const err = new Error(messageFor(res.status, data))
    err.status = res.status
    err.code = data && data.error
    err.data = data
    // Wrong vault password returns 401 for the vault only; it is not a session expiry.
    const sessionAuthEndpoint = path.startsWith('/api/auth/') || path === '/api/vault/unlock' || path === '/api/vault/status'
    if (res.status === 401 && !sessionAuthEndpoint) {
      window.dispatchEvent(new CustomEvent('firefly:unauthorized'))
    }
    throw err
  }
  return data
}

export const http = {
  get: (path, opts) => api(path, { ...opts, method: 'GET' }),
  post: (path, body, opts) => api(path, { ...opts, method: 'POST', body: body ?? {} }),
  put: (path, body, opts) => api(path, { ...opts, method: 'PUT', body }),
  patch: (path, body, opts) => api(path, { ...opts, method: 'PATCH', body }),
  del: (path, opts) => api(path, { ...opts, method: 'DELETE' }),
}
