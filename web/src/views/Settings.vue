<template>
  <div class="page settings-page">
    <div class="page-head">
      <div>
        <h1>设置</h1>
        <p>账号、存储与服务端能力概览。缓存清理只作用于 Firefly 应用内预览缓存，不会删除系统下载目录中的文件。</p>
      </div>
    </div>

    <div class="set-grid">
      <!-- Account -->
      <div class="card">
        <h3 class="card-title"><UserRound :size="17" /> 账号</h3>
        <template v-if="state.user">
        <div class="account-row">
          <span class="avatar lg">{{ initial }}</span>
          <div style="min-width: 0">
            <div style="font-size: 17px; font-weight: 800">{{ state.user.username }}</div>
            <div class="muted small">独立文件空间 · /{{ state.user.username }}/</div>
          </div>
        </div>
        <div class="kv"><span class="k">账号 ID</span><span class="v mono">{{ state.user.id }}</span></div>
        <div class="kv">
          <span class="k">登录密码</span>
          <span class="v email-val">
            <span class="muted">仅服务端保存 bcrypt 哈希</span>
            <button class="link-btn" @click="openPwdDialog">修改密码</button>
          </span>
        </div>
        <div class="kv">
          <span class="k">绑定邮箱</span>
          <span class="v email-val">
            <template v-if="state.user.email">
              <span class="mono">{{ state.user.email }}</span>
              <button class="link-btn" @click="openEmailDialog">换绑</button>
            </template>
            <template v-else>
              <span class="muted">未绑定（用于找回密码）</span>
              <button class="link-btn" @click="openEmailDialog">绑定邮箱</button>
            </template>
          </span>
        </div>
        <div class="kv"><span class="k">加密空间</span><span class="v">
          <span class="tag" :class="state.vault.unlocked ? 'on' : ''">{{ state.vault.unlocked ? '已解锁' : '未解锁' }}</span>
        </span></div>
        <div class="modal-actions" style="justify-content: flex-start; margin-top: 14px">
          <button class="btn btn-ghost sm" @click="doLogout"><LogOut :size="15" /> 退出登录</button>
        </div>
        </template>
        <template v-else>
          <p class="muted small" style="line-height:1.7;margin:0">
            当前没有连接到服务端（或尚未登录）。本页仍可打开并修改保存在本机的设置：公网地址、传输并发、缓存清理等；账号与服务端信息会在连接恢复后自动加载。
          </p>
          <div class="modal-actions" style="justify-content:flex-start;margin-top:12px">
            <router-link to="/login" class="btn btn-soft sm">去登录 / 重新连接</router-link>
          </div>
        </template>
      </div>

      <!-- Storage -->
      <div class="card">
        <h3 class="card-title"><HardDrive :size="17" /> 存储使用</h3>
        <p class="card-sub">读取自服务端存储盘（<span class="mono">{{ stats.disk_total ? 'StorageRoot' : '—' }}</span>）。</p>
        <template v-if="stats">
          <div class="quota-bar">            <div class="row-between" style="margin-bottom: 6px">
              <span class="muted small">磁盘占用</span>
              <strong>{{ pct(stats.disk_usage_ratio) }}%</strong>
            </div>
            <div class="bar"><i :class="{ warn: stats.disk_usage_ratio > 0.85 }" :style="{ width: Math.min(100, stats.disk_usage_ratio * 100) + '%' }"></i></div>
            <div class="quota-legend">
              <span>已用 {{ formatBytes(stats.disk_used) }} / 共 {{ formatBytes(stats.disk_total) }}</span>
              <span>可用 {{ formatBytes(stats.disk_free) }}</span>
            </div>
          </div>
          <div class="stat-grid" style="margin-top: 14px">
            <div class="stat-box">
              <div class="stat-label"><Files :size="13" /> 我的文件占用</div>
              <div class="stat-value">{{ formatBytes(stats.user_bytes) }}</div>
              <div class="stat-sub">{{ stats.file_count }} 个文件</div>
            </div>
            <div class="stat-box">
              <div class="stat-label"><Database :size="13" /> 网盘总占用</div>
              <div class="stat-value">{{ formatBytes(stats.firefly_bytes) }}</div>
              <div class="stat-sub">所有用户（去重后）</div>
            </div>
            <div class="stat-box">
              <div class="stat-label"><Trash2 :size="13" /> 回收站</div>
              <div class="stat-value">{{ stats.trash_count }}</div>
              <div class="stat-sub">个待处理文件</div>
            </div>
          </div>
        </template>
        <div v-else class="muted small"><LoaderCircle v-if="statsLoading" class="spin" :size="14" /> {{ statsLoading ? '正在读取存储信息…' : (statsError || '暂无法读取存储信息') }}</div>
      </div>

      <!-- Cache -->
      <div class="card">
        <h3 class="card-title"><Sparkles :size="17" /> 应用内缓存</h3>
        <p class="card-sub">预览图片、缩略图等仅保存在本浏览器的 IndexedDB 中，关闭应用时可自动清理。</p>
        <div class="kv"><span class="k">缓存条目</span><span class="v">{{ cache.count }} 条</span></div>
        <div class="kv"><span class="k">占用空间</span><span class="v">{{ formatBytes(cache.totalBytes) }}</span></div>
        <div class="kv"><span class="k">预览缓存</span><span class="v">{{ previewOn ? '已开启' : '已关闭' }}</span></div>
        <div class="kv"><span class="k">关闭时自动清理</span><span class="v">{{ clearOnClose ? '已开启' : '已关闭' }}</span></div>
        <div class="modal-actions" style="justify-content: flex-start; margin-top: 14px">
          <router-link to="/settings/cache" class="btn btn-primary sm"><Trash :size="15" /> 清理缓存</router-link>
        </div>
      </div>

      <!-- Transfer concurrency -->
      <div class="card">
        <h3 class="card-title"><ArrowUpDown :size="17" /> 传输设置</h3>
        <p class="card-sub">多个文件同时上传 / 下载时会并行传输，数值越大占用带宽越多；设置仅保存在当前设备。</p>
        <div class="set-row">
          <div class="set-left">
            <div class="set-label">同时上传文件数</div>
            <div class="set-desc">同时上传的文件数量（1–8，默认 2）；单个大文件内部仍按分块 4 并发上传</div>
          </div>
          <div class="set-right">
            <select class="select" aria-label="同时上传文件数" :value="state.transfer.uploadConcurrency" @change="onUploadConcChange">
              <option v-for="n in 8" :key="n" :value="n">{{ n }} 个</option>
            </select>
          </div>
        </div>
        <div class="set-row">
          <div class="set-left">
            <div class="set-label">同时下载文件数</div>
            <div class="set-desc">同时下载的文件数量（1–8，默认 2）</div>
          </div>
          <div class="set-right">
            <select class="select" aria-label="同时下载文件数" :value="state.transfer.downloadConcurrency" @change="onDownloadConcChange">
              <option v-for="n in 8" :key="n" :value="n">{{ n }} 个</option>
            </select>
          </div>
        </div>
      </div>

      <!-- Public URL -->
      <div class="card">
        <h3 class="card-title"><Globe :size="17" /> 公网地址</h3>
        <p class="card-sub">填入一次后保存在本机，之后无需重复填写；即使当前连不上服务器，本页仍可打开并修改。分享链接会优先使用该地址。</p>
        <div class="kv"><span class="k">当前分享链接前缀</span><span class="v mono">{{ effectiveShareBase }}</span></div>
        <div class="conn-custom-row" style="margin-top:12px">
          <input
            v-model.trim="publicUrlInput"
            class="text-input mono"
            type="text"
            inputmode="url"
            autocomplete="off"
            spellcheck="false"
            placeholder="例如 https://pan.example.com 或 203.0.113.5:8080"
            @keydown.enter="savePublic"
          />
          <button class="btn btn-primary sm" type="button" :disabled="publicBusy" @click="savePublic">保存</button>
          <button class="btn btn-ghost sm" type="button" :disabled="publicBusy || !savedPublicUrl" @click="clearPublic">清除</button>
        </div>
        <p class="conn-custom-msg">{{ publicHint }}</p>
        <p class="modal-hint"><Info :size="13" /> 公网地址指可以从外网访问本服务的地址（公网 IP / 域名，需在路由器或防火墙放行 8080 端口，建议 HTTPS 反向代理）。你也可以在服务端控制台的「公网访问」中填写，客户端会自动读取。</p>
      </div>

      <!-- Service -->
      <div class="card">
        <h3 class="card-title"><Server :size="17" /> 服务端</h3>
        <div class="kv"><span class="k">当前访问地址</span><span class="v mono">{{ origin }}</span></div>
        <div class="conn-row">
          <button class="btn btn-soft sm" @click="openConnDialog"><RefreshCw :size="15" /> 更换连接方式</button>
        </div>
        <div class="kv"><span class="k">服务版本</span><span class="v mono">v{{ info.version || '—' }}</span></div>
        <div class="kv"><span class="k">视频转码 (ffmpeg)</span><span class="v">
          <span class="tag" :class="state.caps.ffmpeg ? 'on' : ''">{{ state.caps.ffmpeg ? '可用' : '未配置' }}</span>
        </span></div>
        <div class="kv"><span class="k">HLS 画质切换</span><span class="v">{{ state.caps.hls ? '支持 1080p / 720p / 480p / 360p' : '仅原画播放' }}</span></div>
        <div class="kv"><span class="k">WebDAV</span><span class="v">{{ info.webdav_enabled ? '已启用（仅常规文件，不含加密空间）' : '未启用' }}</span></div>
        <div class="kv"><span class="k">分块规则</span><span class="v small">≤20MB 整传 · 20–500MB 用 4MB · &gt;500MB 用 8MB · 单文件 4 并发（多文件并发可在「传输设置」中调整）</span></div>
        <p class="modal-hint"><Info :size="13" /> WebDAV、开机自启、Tailscale 直连状态与服务日志请在电脑端「Firefly 服务器管理器」中查看和修改。</p>
      </div>

      <!-- Quick links (mobile mainly) -->
      <div class="card">
        <h3 class="card-title"><Compass :size="17" /> 快捷入口</h3>
        <div class="set-row">
          <div class="set-left">
            <div class="set-label"><Share2 :size="15" /> 分享管理</div>
            <div class="set-desc">查看已生成的分享链接、复制或取消分享</div>
          </div>
          <div class="set-right"><router-link to="/shares" class="btn btn-soft sm">进入</router-link></div>
        </div>
        <div class="set-row">
          <div class="set-left">
            <div class="set-label"><LockKeyhole :size="15" /> 加密文件</div>
            <div class="set-desc">输入登录密码解锁后访问独立的加密空间</div>
          </div>
          <div class="set-right"><router-link to="/vault" class="btn btn-soft sm">进入</router-link></div>
        </div>
        <div class="set-row">
          <div class="set-left">
            <div class="set-label"><ArrowUpDown :size="15" /> 文件传输</div>
            <div class="set-desc">上传 / 下载任务队列与进度</div>
          </div>
          <div class="set-right"><router-link to="/transfers" class="btn btn-soft sm">进入</router-link></div>
        </div>
      </div>
    </div>

    <!-- 修改密码 -->
    <Teleport to="body">
      <Transition name="modal">
        <div v-if="pwdOpen" class="modal-mask" @mousedown.self="closePwdDialog">
          <div class="modal-card modal-md" role="dialog" aria-modal="true">
            <h3 class="modal-title"><KeyRound :size="17" /> 修改密码</h3>
            <p class="modal-text">修改成功后，其他设备上的登录会失效，需要使用新密码重新登录；当前设备保持登录。</p>
            <label class="field-label" for="pwd-old">当前密码</label>
            <div class="input-with-icon">
              <LockKeyhole :size="16" />
              <input
                id="pwd-old"
                v-model="pwdOld"
                class="text-input"
                type="password"
                placeholder="请输入当前密码"
                autocomplete="current-password"
                maxlength="72"
              />
            </div>
            <label class="field-label" for="pwd-new">新密码</label>
            <div class="input-with-icon">
              <KeyRound :size="16" />
              <input
                id="pwd-new"
                v-model="pwdNew"
                class="text-input"
                type="password"
                placeholder="1–72 位，不含空格"
                autocomplete="new-password"
                maxlength="72"
              />
            </div>
            <label class="field-label" for="pwd-new2">确认新密码</label>
            <div class="input-with-icon">
              <KeyRound :size="16" />
              <input
                id="pwd-new2"
                v-model="pwdNew2"
                class="text-input"
                type="password"
                placeholder="请再次输入新密码"
                autocomplete="new-password"
                maxlength="72"
              />
            </div>
            <p v-if="pwdError" class="form-error">{{ pwdError }}</p>
            <p v-else-if="pwdMismatch" class="form-error">两次输入的新密码不一致</p>
            <div class="modal-actions">
              <button class="btn btn-ghost" @click="closePwdDialog">取消</button>
              <button class="btn btn-primary" :disabled="pwdBusy || !pwdOld || !pwdNew || !pwdNew2" @click="submitPwd">
                <LoaderCircle v-if="pwdBusy" class="spin" :size="15" /> 确认修改
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>

    <!-- 绑定 / 换绑邮箱 -->
    <Teleport to="body">
      <Transition name="modal">
        <div v-if="emailOpen" class="modal-mask" @mousedown.self="closeEmailDialog">
          <div class="modal-card modal-md" role="dialog" aria-modal="true">
            <h3 class="modal-title"><Mail :size="17" /> {{ state.user.email ? '换绑邮箱' : '绑定邮箱' }}</h3>
            <p class="modal-text">
              当前绑定邮箱：<span class="mono">{{ state.user.email || '未绑定' }}</span>。邮箱用于忘记密码时接收验证码，换绑后请使用新邮箱找回密码。
            </p>
            <label class="field-label" for="bind-email">新邮箱</label>
            <div class="input-with-icon">
              <Mail :size="16" />
              <input
                id="bind-email"
                v-model.trim="emailValue"
                class="text-input"
                type="email"
                placeholder="请输入要绑定的邮箱地址"
                autocomplete="email"
                autocapitalize="off"
                spellcheck="false"
                maxlength="254"
              />
            </div>
            <label class="field-label" for="bind-code">邮箱验证码</label>
            <div class="code-row">
              <div class="input-with-icon">
                <ShieldCheck :size="16" />
                <input
                  id="bind-code"
                  v-model.trim="emailCode"
                  class="text-input"
                  type="text"
                  inputmode="numeric"
                  placeholder="6 位验证码"
                  autocomplete="one-time-code"
                  maxlength="6"
                />
              </div>
              <button type="button" class="btn btn-soft code-btn" :disabled="emailCodeBusy || emailCooldown > 0" @click="sendBindCode">
                <LoaderCircle v-if="emailCodeBusy" class="spin" :size="14" />
                {{ emailCooldown > 0 ? `${emailCooldown}s 后重发` : (emailCodeBusy ? '发送中…' : '获取验证码') }}
              </button>
            </div>
            <p v-if="emailMsg" class="code-hint" :class="{ err: emailErr }">{{ emailMsg }}</p>
            <p v-if="emailError" class="form-error">{{ emailError }}</p>
            <div class="modal-actions">
              <button class="btn btn-ghost" @click="closeEmailDialog">取消</button>
              <button class="btn btn-primary" :disabled="emailBusy || !emailValue || !emailCode" @click="submitBindEmail">
                <LoaderCircle v-if="emailBusy" class="spin" :size="15" /> 确认{{ state.user.email ? '换绑' : '绑定' }}
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>

    <!-- 更换连接方式 -->
    <Teleport to="body">
      <Transition name="modal">
        <div v-if="connOpen" class="modal-mask" @mousedown.self="connOpen = false">
          <div class="modal-card modal-md" role="dialog" aria-modal="true">
            <h3 class="modal-title"><RefreshCw :size="17" /> 更换连接方式</h3>
            <p class="modal-text">当前访问地址：<span class="mono">{{ origin }}</span>。选择或填写要连接的服务端地址：</p>
            <div class="conn-section">
              <div class="conn-section-title">Tailscale</div>
              <p class="conn-section-hint">填写电脑的 Tailscale 地址，填入后会记住</p>
              <div class="conn-custom-row">
                <input
                  v-model.trim="tailscaleUrlInput"
                  class="text-input mono"
                  type="text"
                  inputmode="url"
                  autocomplete="off"
                  spellcheck="false"
                  placeholder="例如 100.x.x.x:8080"
                  @blur="saveTailscaleLocal"
                  @keydown.enter="connectTailscale"
                />
                <button class="btn btn-primary sm" type="button" :disabled="connBusy" @click="connectTailscale">连接</button>
              </div>
            </div>

            <div class="conn-section">
              <div class="conn-section-title">内网搜索</div>
              <p class="conn-section-hint">搜索同一 Wi-Fi 下的服务器，点击下面地址可选择</p>
              <button class="btn btn-soft sm conn-search-btn" type="button" :disabled="discovering" @click="discoverLan">
                <LoaderCircle v-if="discovering" class="spin" :size="15" /><Search v-else :size="15" />
                {{ discovering ? '搜索中…' : '搜索局域网服务器' }}
              </button>
              <div v-if="discovered.length" class="conn-list">
                <button
                  v-for="o in discovered"
                  :key="o.url"
                  type="button"
                  class="conn-list-item"
                  :class="{ active: connChoice === o.url }"
                  @click="connChoice = o.url"
                >
                  <span class="conn-list-name">{{ o.label }}</span>
                  <span class="conn-list-url mono">{{ o.url }}</span>
                </button>
              </div>
              <p v-else class="conn-custom-msg">{{ discoverHint }}</p>
              <button class="btn btn-primary sm conn-full-btn" type="button" :disabled="connBusy || !lanSelected" @click="connectLan">连接所选服务器</button>
            </div>

            <div class="conn-section">
              <div class="conn-section-title">公网 / 自定义</div>
              <p class="conn-section-hint">填写公网 IP 或域名，地址后面要带端口 8080</p>
              <div class="conn-custom-row">
                <input
                  v-model.trim="customUrl"
                  class="text-input mono"
                  type="text"
                  inputmode="url"
                  autocomplete="off"
                  spellcheck="false"
                  placeholder="例如 203.0.113.5:8080 或 nas.example.com:8080"
                  @input="onCustomInput"
                  @keydown.enter="connectPublic"
                />
                <button class="btn btn-primary sm" type="button" :disabled="connBusy" @click="connectPublic">连接</button>
              </div>
            </div>

            <div class="modal-actions">
              <button class="btn btn-ghost" @click="connOpen = false">关闭</button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  UserRound, LogOut, HardDrive, Files, Database, Trash2, Sparkles, Trash, Server, Info, Compass, Share2, LockKeyhole, ArrowUpDown, LoaderCircle, RefreshCw, Mail, ShieldCheck, KeyRound, Search, Globe,
} from 'lucide-vue-next'
import { api, http } from '../api'
import { state, logout, askConfirm, toast, setUploadConcurrency, setDownloadConcurrency } from '../store'
import { formatBytes } from '../utils'
import { cacheStats, previewCacheEnabled, clearCacheOnCloseEnabled } from '../cache'
import { readPublicUrl, savePublicUrl, normalizePublicUrl } from '../publicUrl'

const router = useRouter()
const stats = ref(null)
const statsLoading = ref(false)
const statsError = ref('')
const info = ref({ version: '', webdav_enabled: false, public_url: '' })

// ---------- Public URL (saved locally, editable even when the server is offline) ----------
const publicUrlInput = ref('')
const savedPublicUrl = ref('')
const publicBusy = ref(false)
const publicHint = ref('')
const effectiveShareBase = computed(() => savedPublicUrl.value || window.location.origin)
function refreshPublicUrl(keepInput) {
  const saved = readPublicUrl()
  savedPublicUrl.value = saved
  if (!keepInput || !publicUrlInput.value) publicUrlInput.value = saved
  publicHint.value = saved
    ? '已保存在本机，重启客户端或重新打开设置无需再次填写。'
    : '尚未设置公网地址，分享链接当前使用访问地址 ' + window.location.origin + '。'
}
function savePublic() {
  const raw = publicUrlInput.value
  if (!raw) {
    publicHint.value = '请输入公网地址，例如 https://pan.example.com 或 203.0.113.5:8080'
    return
  }
  const v = normalizePublicUrl(raw)
  if (!v) {
    publicHint.value = '公网地址格式不正确，应为 http:// 或 https:// 开头的完整地址'
    return
  }
  savePublicUrl(v)
  refreshPublicUrl(true)
  publicUrlInput.value = v
  toast('公网地址已保存到本机')
}
function clearPublic() {
  savePublicUrl('')
  publicUrlInput.value = ''
  refreshPublicUrl(false)
  toast('已清除公网地址')
}
refreshPublicUrl(false)
const cache = reactive({ count: 0, totalBytes: 0 })
const previewOn = ref(previewCacheEnabled())
const clearOnClose = ref(clearCacheOnCloseEnabled())

function onUploadConcChange(e) {
  const v = setUploadConcurrency(e.target.value)
  toast(`同时上传文件数已设为 ${v}`)
}
function onDownloadConcChange(e) {
  const v = setDownloadConcurrency(e.target.value)
  toast(`同时下载文件数已设为 ${v}`)
}

const initial = computed(() => String((state.user && state.user.username) || '?').slice(0, 1))
const origin = computed(() => window.location.origin)

// No built-in IP presets: Tailscale / LAN / public addresses are entered once by the user
// (or supplied by the native launcher bridge) and remembered locally.
const DEFAULT_SERVER_OPTIONS = []

const connOpen = ref(false)
const connBusy = ref(false)
const presetOptions = ref(DEFAULT_SERVER_OPTIONS)
const discovered = ref([])
const connChoice = ref('')
const customUrl = ref('')
const discovering = ref(false)
const discoverMsg = ref('')
const TAILSCALE_KEY = 'ff_tailscale_url'
function readTailscaleLocal() {
  try {
    const local = localStorage.getItem(TAILSCALE_KEY)
    if (local) return local
  } catch (e) { /* ignore */ }
  const n = nativeBridge()
  if (n && typeof n.getTailscaleUrl === 'function') {
    try {
      const v = n.getTailscaleUrl()
      if (v) return v
    } catch (e) { /* ignore */ }
  }
  return ''
}
const tailscaleUrlInput = ref(readTailscaleLocal())
function saveTailscaleLocal() {
  const raw = tailscaleUrlInput.value.trim()
  try {
    if (raw) localStorage.setItem(TAILSCALE_KEY, raw)
    else localStorage.removeItem(TAILSCALE_KEY)
  } catch (e) { /* ignore */ }
  const n = nativeBridge()
  if (n && typeof n.setTailscaleUrl === 'function') {
    try { n.setTailscaleUrl(raw) } catch (e) { /* ignore */ }
  }
}
const lanSelected = computed(() => discovered.value.some((o) => o.url === connChoice.value))

const connOptions = computed(() => {
  const list = []
  const savedPublic = readPublicUrl()
  if (savedPublic) {
    list.push({ label: '公网地址（已保存）', url: savedPublic, desc: '在设置中保存的公网地址，无需重复填写' })
  }
  const seen = new Set(list.map((o) => o.url))
  for (const o of presetOptions.value) {
    if (!seen.has(o.url)) {
      list.push(o)
      seen.add(o.url)
    }
  }
  for (const o of discovered.value) {
    if (!seen.has(o.url)) {
      list.push(o)
      seen.add(o.url)
    }
  }
  return list
})

function normalizeServerUrl(raw) {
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
    return u.origin
  } catch (e) {
    return ''
  }
}

const effectiveConn = computed(() => connChoice.value || normalizeServerUrl(customUrl.value))

const discoverHint = computed(() => {
  if (discovering.value) return '正在局域网内搜索 firefly 服务器…'
  if (discoverMsg.value) return discoverMsg.value
  if (!nativeBridge() || typeof nativeBridge().discoverServers !== 'function') {
    return '自动搜索需要在 firefly 客户端（电脑端或手机端）中使用；当前请手动填写服务器地址。'
  }
  return '同一 Wi-Fi 下可自动搜索服务器，无需安装 Tailscale。'
})

function onPickOption() {
  customUrl.value = ''
  discoverMsg.value = ''
}

function onCustomInput() {
  if (customUrl.value) connChoice.value = ''
  discoverMsg.value = ''
}

function nativeBridge() {
  return (typeof window !== 'undefined' && window.FireflyNative) ? window.FireflyNative : null
}

function readServerOptions() {
  const n = nativeBridge()
  if (n && typeof n.serverOptions === 'function') {
    try {
      const raw = n.serverOptions()
      const data = typeof raw === 'string' ? JSON.parse(raw) : raw
      if (data && Array.isArray(data.options) && data.options.length) return data.options
    } catch (e) {
      /* fall back to built-in presets */
    }
  }
  return DEFAULT_SERVER_OPTIONS
}

function openConnDialog() {
  connBusy.value = false
  presetOptions.value = readServerOptions()
  discovered.value = []
  discoverMsg.value = ''
  connChoice.value = ''
  tailscaleUrlInput.value = readTailscaleLocal()
  customUrl.value = readPublicUrl() || ''
  connOpen.value = true
}

function switchTo(target) {
  if (!target) return
  if (target === origin.value) {
    toast('当前已连接该地址')
    return
  }
  if (connBusy.value) return
  const n = nativeBridge()
  if (n && typeof n.switchServer === 'function') {
    try {
      connBusy.value = true
      n.switchServer(target)
      connOpen.value = false
      connBusy.value = false
      toast('正在切换连接方式…')
    } catch (e) {
      connBusy.value = false
      toast('切换失败：' + (e && e.message ? e.message : e), 'err')
    }
    return
  }
  connBusy.value = true
  toast('正在切换到 ' + target + ' …')
  window.location.href = target
}

function connectTailscale() {
  saveTailscaleLocal()
  const target = normalizeServerUrl(tailscaleUrlInput.value)
  if (!target) {
    toast('请填写正确的 Tailscale 地址，例如 100.x.x.x:8080', 'err')
    return
  }
  switchTo(target)
}

function connectLan() {
  if (!lanSelected.value) {
    toast('请先搜索并选择局域网服务器', 'err')
    return
  }
  switchTo(connChoice.value)
}

function connectPublic() {
  const raw = customUrl.value.trim()
  const target = normalizeServerUrl(raw)
  if (!target) {
    toast('请填写正确的公网地址或域名，例如 203.0.113.5:8080', 'err')
    return
  }
  const pub = normalizePublicUrl(raw)
  if (pub) {
    savePublicUrl(pub)
    refreshPublicUrl(true)
  }
  switchTo(target)
}

function discoverLan() {
  if (discovering.value) return
  const n = nativeBridge()
  discoverMsg.value = ''
  if (!n || typeof n.discoverServers !== 'function') {
    discoverMsg.value = '自动搜索需要在 firefly 客户端（电脑端或手机端）中使用；当前请手动填写服务器地址。'
    return
  }
  discovering.value = true
  let done = false
  const onNativeDiscover = (e) => finish(e && e.detail)
  const finish = (payload) => {
    if (done) return
    done = true
    discovering.value = false
    window.removeEventListener('firefly:discover', onNativeDiscover)
    let list = payload
    if (typeof payload === 'string') {
      try { list = JSON.parse(payload) } catch (e) { list = [] }
    }
    if (list && !Array.isArray(list) && Array.isArray(list.servers)) list = list.servers
    if (!Array.isArray(list)) list = []
    const mapped = []
    const seen = new Set()
    for (const it of list) {
      const url = normalizeServerUrl(it && it.url)
      if (!url || seen.has(url)) continue
      seen.add(url)
      mapped.push({
        label: `局域网发现 · ${(it && it.name) || 'Firefly 服务器'}`,
        url,
        desc: '同一局域网内自动搜索到的服务器',
      })
    }
    discovered.value = mapped
    if (mapped.length) {
      connChoice.value = mapped[0].url
      customUrl.value = ''
      discoverMsg.value = `发现 ${mapped.length} 台局域网服务器，已选中最先响应的那台。`
    } else {
      discoverMsg.value = '未发现局域网服务器：请确认与服务器连接在同一 Wi-Fi / 路由器，且服务器正在运行、防火墙已放行 UDP 8097。'
    }
  }
  try {
    const raw = n.discoverServers()
    if (raw) {
      finish(raw)
      return
    }
    // Desktop launcher answers asynchronously through the firefly:discover event.
    window.addEventListener('firefly:discover', onNativeDiscover)
    setTimeout(() => finish([]), 5000)
  } catch (e) {
    finish([])
  }
}

function applyConn() {
  const rawCustom = customUrl.value
  if (rawCustom && !connChoice.value && !normalizeServerUrl(rawCustom)) {
    toast('服务器地址格式不正确，例如 203.0.113.5:8080', 'err')
    return
  }
  const target = effectiveConn.value
  if (!target || target === origin.value || connBusy.value) return
  const n = nativeBridge()
  if (n && typeof n.switchServer === 'function') {
    // Native launcher (Android / desktop): persist the address and reload the WebView.
    try {
      connBusy.value = true
      n.switchServer(target)
      connOpen.value = false
      connBusy.value = false
      toast('正在切换连接方式…')
    } catch (e) {
      connBusy.value = false
      toast('切换失败：' + (e && e.message ? e.message : e), 'err')
    }
    return
  }
  // Plain browser: navigate the current window to the chosen address.
  connBusy.value = true
  toast('正在切换到 ' + target + ' …')
  window.location.href = target
}

function pct(r) {
  return Math.round((r || 0) * 1000) / 10
}

// ---------- Change password ----------
const pwdOpen = ref(false)
const pwdOld = ref('')
const pwdNew = ref('')
const pwdNew2 = ref('')
const pwdBusy = ref(false)
const pwdError = ref('')
const pwdMismatch = computed(() => !!pwdNew2.value && pwdNew.value !== pwdNew2.value)

function openPwdDialog() {
  pwdOld.value = ''
  pwdNew.value = ''
  pwdNew2.value = ''
  pwdError.value = ''
  pwdBusy.value = false
  pwdOpen.value = true
}

function closePwdDialog() {
  pwdOpen.value = false
}

async function submitPwd() {
  if (pwdBusy.value) return
  pwdError.value = ''
  if (!pwdOld.value) {
    pwdError.value = '请输入当前密码'
    return
  }
  if (!pwdNew.value) {
    pwdError.value = '请输入新密码'
    return
  }
  if (/\s/.test(pwdNew.value)) {
    pwdError.value = '新密码不能包含空白字符'
    return
  }
  if (pwdNew.value !== pwdNew2.value) {
    pwdError.value = '两次输入的新密码不一致'
    return
  }
  if (pwdNew.value === pwdOld.value) {
    pwdError.value = '新密码不能与当前密码相同'
    return
  }
  pwdBusy.value = true
  try {
    await http.post('/api/account/password', {
      old_password: pwdOld.value,
      password: pwdNew.value,
      password2: pwdNew2.value,
    })
    toast('密码已修改，其他设备需重新登录')
    pwdOpen.value = false
  } catch (e) {
    pwdError.value = (e && e.message) || '修改密码失败'
  } finally {
    pwdBusy.value = false
  }
}

// ---------- Bind / change email ----------
const emailOpen = ref(false)
const emailValue = ref('')
const emailCode = ref('')
const emailBusy = ref(false)
const emailCodeBusy = ref(false)
const emailCooldown = ref(0)
const emailMsg = ref('')
const emailErr = ref(false)
const emailError = ref('')
let emailCdTimer = null

function openEmailDialog() {
  emailValue.value = ''
  emailCode.value = ''
  emailMsg.value = ''
  emailErr.value = false
  emailError.value = ''
  emailBusy.value = false
  emailOpen.value = true
}

function closeEmailDialog() {
  emailOpen.value = false
}

function startEmailCooldown(sec) {
  emailCooldown.value = Math.max(1, sec || 60)
  if (emailCdTimer) clearInterval(emailCdTimer)
  emailCdTimer = setInterval(() => {
    emailCooldown.value -= 1
    if (emailCooldown.value <= 0) {
      clearInterval(emailCdTimer)
      emailCdTimer = null
      emailCooldown.value = 0
    }
  }, 1000)
}

async function sendBindCode() {
  if (emailCodeBusy.value || emailCooldown.value > 0) return
  emailMsg.value = ''
  emailErr.value = false
  emailError.value = ''
  const em = emailValue.value.trim()
  if (!/^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/.test(em)) {
    emailErr.value = true
    emailMsg.value = '请输入正确的邮箱地址'
    return
  }
  emailCodeBusy.value = true
  try {
    const r = await http.post('/api/auth/send-code', { purpose: 'bind', email: em })
    emailErr.value = false
    if (r && r.code) {
      emailCode.value = r.code
      emailMsg.value = `服务端未配置发信邮箱，验证码：${r.code}（10 分钟内有效）`
    } else {
      emailMsg.value = `验证码已发送至 ${r.masked_email || em}，10 分钟内有效`
    }
    startEmailCooldown(r.cooldown || 60)
  } catch (e) {
    emailErr.value = true
    emailMsg.value = (e && e.message) || '验证码发送失败'
  } finally {
    emailCodeBusy.value = false
  }
}

async function submitBindEmail() {
  if (emailBusy.value) return
  emailError.value = ''
  const em = emailValue.value.trim()
  if (!/^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/.test(em)) {
    emailError.value = '请输入正确的邮箱地址'
    return
  }
  if (!/^\d{6}$/.test(emailCode.value)) {
    emailError.value = '请输入 6 位邮箱验证码'
    return
  }
  emailBusy.value = true
  try {
    const r = await http.post('/api/account/email', { email: em, code: emailCode.value })
    if (r && r.user) state.user = { ...state.user, ...r.user }
    toast('邮箱已更新')
    emailOpen.value = false
  } catch (e) {
    emailError.value = (e && e.message) || '邮箱保存失败'
  } finally {
    emailBusy.value = false
  }
}

async function loadStats() {
  statsLoading.value = true
  statsError.value = ''
  try {
    stats.value = await api('/api/system/stats')
  } catch (e) {
    statsError.value = '无法从服务器读取存储信息（服务器未连接或尚未登录）'
  } finally {
    statsLoading.value = false
  }
}

async function loadCache() {
  try {
    const s = await cacheStats()
    cache.count = s.count
    cache.totalBytes = s.totalBytes
  } catch (e) {
    /* ignore */
  }
  previewOn.value = previewCacheEnabled()
  clearOnClose.value = clearCacheOnCloseEnabled()
}

async function doLogout() {
  const ok = await askConfirm({
    title: '退出登录',
    message: '退出后，本机浏览器中尚未完成的上传任务会被取消；已保存的系统下载文件不受影响。',
    confirmText: '退出登录',
    danger: true,
  })
  if (!ok) return
  await logout()
  toast('已退出登录')
  router.replace('/login')
}

// Desktop launcher reports a failed server switch through this event.
function onConnectResult(e) {
  const msg = e && e.detail && e.detail.error
  if (msg) toast(msg, 'err')
}

onMounted(async () => {
  loadStats()
  loadCache()
  window.addEventListener('firefly:connect-result', onConnectResult)
  try {
    info.value = await api('/api/config')
    // 服务端（管理控制台）配置过公网地址而本机还没有时，仅预填输入框供确认，不自动写入本机。
    if (info.value && info.value.public_url && !readPublicUrl()) {
      if (!publicUrlInput.value) publicUrlInput.value = info.value.public_url
      publicHint.value = '已从服务端读取到公网地址：' + info.value.public_url + '。点击「保存」后写入本机，之后无需重复填写。'
    }
  } catch (e) {
    /* ignore: 服务器不可达时仍可显示本地设置 */
  }
})
onBeforeUnmount(() => {
  window.removeEventListener('firefly:connect-result', onConnectResult)
  if (emailCdTimer) clearInterval(emailCdTimer)
})
</script>

<style scoped>
.email-val { display: inline-flex; align-items: center; gap: 8px; flex-wrap: wrap; justify-content: flex-end; }
.email-val .link-btn { color: var(--amber); font-size: 12.5px; font-weight: 600; padding: 0; }
.conn-row { margin: -2px 0 12px; }
.conn-section { padding: 14px 0; border-top: 1px solid var(--line); }
.conn-section:first-of-type { border-top: none; padding-top: 4px; }
.conn-section-title { font-weight: 700; font-size: 14px; color: var(--amber-2); }
.conn-section-hint { margin: 4px 0 9px; color: var(--muted); font-size: 12px; line-height: 1.5; }
.conn-search-btn { width: 100%; }
.conn-list { display: flex; flex-direction: column; gap: 8px; margin-top: 10px; }
.conn-list-item {
  display: flex; flex-direction: column; align-items: flex-start; gap: 2px; width: 100%; padding: 10px 12px;
  border: 1px solid transparent; border-radius: var(--radius-sm); background: var(--panel-2);
  color: var(--text); text-align: left; cursor: pointer;
}
.conn-list-item:hover { background: var(--panel-3); }
.conn-list-item.active { background: var(--amber-soft); border-color: var(--amber-line); }
.conn-list-name { font-weight: 600; font-size: 13px; }
.conn-list-url { color: var(--amber); font-size: 12px; word-break: break-all; }
.conn-full-btn { width: 100%; margin-top: 10px; }
.conn-custom-row { display: flex; align-items: center; gap: 8px; }
.conn-custom-row .text-input { flex: 1; min-width: 0; height: 38px; }
.conn-custom-row .btn { flex: none; height: 38px; }
.conn-custom-msg { margin: 8px 0 0; font-size: 12px; line-height: 1.5; color: var(--muted); }
</style>
