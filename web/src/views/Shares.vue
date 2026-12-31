<template>
  <div class="page shares-page">
    <div class="page-head">
      <div>
        <h1>分享管理</h1>
        <p>分享链接可设置有效期与访问密码；文件移入回收站、被永久删除或链接过期后立即失效。</p>
      </div>
      <div class="head-actions">
        <button class="btn btn-ghost sm" :disabled="loading" @click="load">
          <RefreshCw :size="15" :class="{ spin: loading }" /> 刷新
        </button>
      </div>
    </div>

    <div v-if="loading && !items.length" class="tr-empty">
      <LoaderCircle class="spin" :size="24" />
      <p>正在读取分享记录…</p>
    </div>
    <div v-else-if="error" class="tr-empty">
      <CloudOff :size="30" />
      <h4>读取失败</h4>
      <p>{{ error }}</p>
      <button class="btn btn-soft sm" @click="load">重试</button>
    </div>
    <div v-else-if="!items.length" class="tr-empty">
      <div class="empty-orb"><Share2 :size="30" /></div>
      <h4>还没有分享链接</h4>
      <p>在「我的文件」中对某个文件点击右键（手机上长按）→ 选择「分享」，即可生成带有效期和密码的分享链接。</p>
      <router-link to="/files" class="btn btn-primary btn-sm"><FolderClosed :size="15" /> 去我的文件</router-link>
    </div>

    <div v-else class="sh-list">
      <div v-for="s in items" :key="s.id" class="sh-item">
        <FileThumb :file="{ name: s.file_name, mime: s.file_mime, is_dir: false }" size="md" />
        <div class="sh-main">
          <div class="sh-name">
            <span :title="s.file_name">{{ s.file_name }}</span>
            <span class="tag" :class="s.expired ? 'off' : 'on'">{{ s.expired ? '已失效' : '有效' }}</span>
          </div>
          <div class="sh-meta">
            <span><HardDrive :size="12" /> {{ formatBytes(s.file_size) }}</span>
            <span><Lock :size="12" /> {{ s.has_password ? '需要访问密码' : '无密码' }}</span>
            <span><Clock :size="12" /> {{ expiryText(s) }}</span>
            <span><Eye :size="12" /> 访问 {{ s.visits }} · 下载 {{ s.downloads }}</span>
            <span>创建于 {{ formatDate(s.created_at) }}</span>
          </div>
          <div class="sh-link">
            <input class="text-input mono" readonly :value="fullUrl(s)" @focus="$event.target.select()" />
          </div>
        </div>
        <div class="sh-actions">
          <button class="btn btn-soft sm" @click="copy(s)"><Copy :size="14" /><span>复制链接</span></button>
          <a class="btn btn-ghost sm" :href="fullUrl(s)" target="_blank" rel="noopener"><ExternalLink :size="14" /><span class="hide-xs">打开</span></a>
          <button class="btn btn-soft sm danger-soft" @click="remove(s)"><Trash2 :size="14" /><span>取消分享</span></button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  Share2, RefreshCw, LoaderCircle, CloudOff, FolderClosed, HardDrive, Lock, Clock, Eye, Copy, ExternalLink, Trash2,
} from 'lucide-vue-next'
import FileThumb from '../components/FileThumb.vue'
import { api, http } from '../api'
import { state, askConfirm, toast } from '../store'
import { formatBytes, formatDate } from '../utils'
import { shareBaseUrl } from '../publicUrl'

const items = ref([])
const loading = ref(false)
const error = ref('')

async function load() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    const r = await api('/api/shares')
    items.value = (r && r.items) || []
  } catch (e) {
    error.value = (e && e.message) || '加载失败'
  } finally {
    loading.value = false
  }
}

function fullUrl(s) {
  return `${shareBaseUrl()}${s.path}`
}

function expiryText(s) {
  if (!s.expires_at) return '永久有效'
  const t = s.expires_at * 1000
  if (t <= Date.now()) return `已于 ${formatDate(s.expires_at)} 过期`
  return `有效期至 ${formatDate(s.expires_at)}`
}

async function copy(s) {
  const url = fullUrl(s)
  try {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      await navigator.clipboard.writeText(url)
    } else {
      const ta = document.createElement('textarea')
      ta.value = url
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      ta.remove()
    }
    toast('分享链接已复制')
  } catch (e) {
    toast('复制失败，请手动选中链接复制', 'err')
  }
}

async function remove(s) {
  const ok = await askConfirm({
    title: '取消分享？',
    message: `取消后，指向「${s.file_name}」的分享链接会立即失效（文件本身不会被删除）。`,
    confirmText: '取消分享',
    danger: true,
  })
  if (!ok) return
  try {
    await http.del(`/api/shares/${s.id}`)
    items.value = items.value.filter((x) => x.id !== s.id)
    state.refreshSharesTick++
    toast('已取消分享，链接立即失效')
  } catch (e) {
    toast(`取消分享失败：${e.message}`, 'err')
  }
}

onMounted(load)
watch(() => state.refreshSharesTick, load)
onBeforeUnmount(() => {})
</script>
