<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="state.shareFile" class="modal-mask" @mousedown.self="close">
        <div class="modal-card modal-md" role="dialog" aria-modal="true">
          <div class="modal-head">
            <h3 class="modal-title"><Share2 :size="18" /> 分享文件</h3>
            <button class="icon-btn" @click="close"><X :size="18" /></button>
          </div>

          <template v-if="!created">
            <div class="share-file-card">
              <FileThumb :file="state.shareFile" size="md" />
              <div class="share-file-meta">
                <div class="share-file-name">{{ state.shareFile.name }}</div>
                <div class="muted small">{{ formatBytes(state.shareFile.size) }}</div>
              </div>
            </div>

            <label class="field-label">有效期</label>
            <div class="chip-row">
              <button
                v-for="opt in expiryOptions"
                :key="opt.value"
                class="chip"
                :class="{ active: expiry === opt.value }"
                @click="expiry = opt.value"
              >{{ opt.label }}</button>
            </div>

            <label class="field-label">访问密码（可选）</label>
            <input v-model="password" type="text" class="text-input" maxlength="72" autocomplete="new-password" placeholder="留空则任何拿到链接的人都能访问" />

            <p v-if="error" class="form-error">{{ error }}</p>
            <p class="modal-hint"><ShieldCheck :size="13" /> 分享链接只对这一个文件有效，文件移入回收站或删除后链接立即失效；分享不消耗接收方账号。</p>
            <div class="modal-actions">
              <button class="btn btn-ghost" @click="close">取消</button>
              <button class="btn btn-primary" :disabled="busy" @click="create">
                {{ busy ? '生成中…' : '生成分享链接' }}
              </button>
            </div>
          </template>

          <template v-else>
            <div class="share-success">
              <div class="success-badge"><Check :size="26" /></div>
              <h4>分享链接已生成</h4>
              <p class="modal-text">把下面的链接发给对方{{ created.has_password ? '，并单独告知访问密码' : '' }}。</p>
              <div class="share-link-row">
                <input ref="linkInput" class="text-input mono" readonly :value="shareUrl" @focus="$event.target.select()" />
                <button class="btn btn-primary" @click="copy"><Copy :size="15" /> 复制</button>
              </div>
              <div class="share-meta-row">
                <span class="tag">{{ created.has_password ? '已设访问密码' : '无访问密码' }}</span>
                <span class="tag">{{ expiryLabel(created.expires_at) }}</span>
              </div>
              <div class="modal-actions">
                <a class="btn btn-ghost" :href="shareUrl" target="_blank" rel="noopener"><ExternalLink :size="15" /> 打开链接</a>
                <button class="btn btn-primary" @click="close">完成</button>
              </div>
            </div>
          </template>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { Share2, X, ShieldCheck, Check, Copy, ExternalLink } from 'lucide-vue-next'
import { state, closeShare, toast } from '../store'
import { http } from '../api'
import { formatBytes, formatDate } from '../utils'
import { shareBaseUrl } from '../publicUrl'
import FileThumb from './FileThumb.vue'

const expiryOptions = [
  { label: '1 小时', value: 1 },
  { label: '1 天', value: 24 },
  { label: '7 天', value: 168 },
  { label: '30 天', value: 720 },
  { label: '永久有效', value: 0 },
]
const expiry = ref(24)
const password = ref('')
const busy = ref(false)
const error = ref('')
const created = ref(null)
const linkInput = ref(null)

watch(
  () => state.shareFile,
  (f) => {
    if (f) {
      created.value = null
      expiry.value = 24
      password.value = ''
      error.value = ''
      busy.value = false
    }
  }
)

const shareUrl = computed(() => (created.value ? `${shareBaseUrl()}/s/${created.value.token}` : ''))

function expiryLabel(ts) {
  if (!ts) return '永久有效'
  return `有效期至 ${formatDate(ts)}`
}

async function create() {
  if (!state.shareFile) return
  error.value = ''
  busy.value = true
  try {
    const r = await http.post('/api/shares', {
      file_id: state.shareFile.id,
      expires_in_hours: Number(expiry.value) || 0,
      password: password.value,
    })
    created.value = r.share
    state.refreshSharesTick++
    toast('分享链接已生成')
  } catch (e) {
    error.value = e.message || '创建分享失败'
  } finally {
    busy.value = false
  }
}

async function copy() {
  const text = shareUrl.value
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text)
    } else {
      const el = linkInput.value
      el.focus()
      el.select()
      document.execCommand('copy')
    }
    toast('链接已复制')
  } catch (e) {
    toast('复制失败，请手动选择链接复制', 'err')
  }
}

function close() {
  closeShare()
}
</script>
