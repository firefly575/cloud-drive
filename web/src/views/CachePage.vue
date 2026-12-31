<template>
  <div class="page cache-page">
    <div class="page-head">
      <div>
        <h1>清理缓存</h1>
        <p>这里只清理 Firefly 在本浏览器中的预览缓存（IndexedDB：firefly-preview-cache），<strong>不会触碰系统下载目录或你保存到设备的文件</strong>。</p>
      </div>
      <div class="head-actions">
        <router-link to="/settings" class="btn btn-ghost sm"><ArrowLeft :size="15" /> 返回设置</router-link>
      </div>
    </div>

    <div class="card">
      <div class="cache-hero">
        <div class="cache-donut">
          <strong>{{ formatBytes(stats.totalBytes) }}</strong>
          <span>{{ stats.count }} 条缓存</span>
        </div>
        <div style="flex: 1; min-width: 220px">
          <h3 class="card-title"><Database :size="17" /> 预览缓存占用</h3>
          <p class="card-sub" style="margin-bottom: 10px">
            图片、视频缩略图以及文档预览的临时数据会缓存在此，用于加速二次打开；可在下方立即清理或做深度扫描。
          </p>
          <div style="display: flex; gap: 8px; flex-wrap: wrap">
            <button class="btn btn-primary sm" :disabled="busy || !stats.count" @click="clearNow">
              <LoaderCircle v-if="busy === 'clear'" class="spin" :size="15" /><Trash2 v-else :size="15" />
              {{ busy === 'clear' ? '清理中…' : '立即清理' }}
            </button>
            <button class="btn btn-soft sm" :disabled="!!busy" @click="deepScan">
              <LoaderCircle v-if="busy === 'scan'" class="spin" :size="15" /><ScanSearch v-else :size="15" />
              {{ busy === 'scan' ? '扫描中…' : '深度扫描并清理失效缓存' }}
            </button>
            <button class="btn btn-ghost sm" :disabled="!!busy" @click="refresh"><RefreshCw :size="15" /> 刷新</button>
          </div>
        </div>
      </div>

      <div v-if="scanResult" class="deep-result">
        <strong>深度扫描完成：</strong>共检查 {{ scanResult.scanned }} 条，清理失效/损坏/过期（超过 {{ staleDays }} 天）缓存
        {{ scanResult.removed }} 条（其中过期 {{ scanResult.staleCount }} 条），释放 {{ formatBytes(scanResult.freedBytes) }}，
        保留 {{ formatBytes(scanResult.keptBytes) }}。
      </div>

      <div class="cache-note">
        <ShieldCheck :size="16" />
        <div>
          <strong>不会误删系统下载：</strong>清理操作只删除本站点 IndexedDB 中属于 Firefly 的缓存条目（必要时会顺带清理名为
          <span class="mono">firefly-preview*</span> 的 Cache Storage 桶）。浏览器/系统下载目录中的文件由浏览器或启动器管理，本页面没有任何删除权限。
        </div>
      </div>
    </div>

    <div class="card">
      <h3 class="card-title"><SlidersHorizontal :size="17" /> 缓存策略</h3>
      <div class="set-row">
        <div class="set-left">
          <div class="set-label">启用预览缓存</div>
          <div class="set-desc">关闭后不再写入新的预览缓存，并在下次打开时忽略已有缓存（用于省流或隐私场景）。</div>
        </div>
        <div class="set-right">
          <label class="switch" title="启用预览缓存">
            <input type="checkbox" :checked="opts.preview" @change="togglePreview($event.target.checked)" />
            <span class="track"></span>
          </label>
        </div>
      </div>
      <div class="set-row">
        <div class="set-left">
          <div class="set-label">关闭应用时自动清缓存</div>
          <div class="set-desc">当页面隐藏/关闭（pagehide / beforeunload）时自动清空应用内预览缓存；若进程被强制结束，会在下次启动时补清。系统下载的文件不受影响。</div>
        </div>
        <div class="set-right">
          <label class="switch" title="关闭应用时自动清缓存">
            <input type="checkbox" :checked="opts.clearOnClose" @change="toggleClearOnClose($event.target.checked)" />
            <span class="track"></span>
          </label>
        </div>
      </div>
    </div>

    <div class="card">
      <h3 class="card-title"><Files :size="17" /> 缓存明细</h3>
      <p class="card-sub">按时间倒序显示，最多展示最近 200 条。键名格式：<span class="mono">文件ID:版本:类型</span>。</p>
      <div v-if="!entries.length" class="muted small" style="padding: 14px 0">暂无缓存条目。</div>
      <div v-else class="cache-list">
        <div v-for="e in entries" :key="e.key" class="cache-row">
          <span class="tag">{{ e.kind || 'blob' }}</span>
          <span class="cr-name" :title="e.key">{{ e.key }}</span>
          <span class="cr-size mono">{{ formatBytes(e.size) }}</span>
          <span class="cr-size">{{ when(e.ts) }}</span>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { onMounted, reactive, ref } from 'vue'
import {
  Database, Trash2, ScanSearch, RefreshCw, ShieldCheck, SlidersHorizontal, Files, ArrowLeft, LoaderCircle,
} from 'lucide-vue-next'
import { askConfirm, toast, state } from '../store'
import { formatBytes, formatDate } from '../utils'
import {
  cacheStats, cacheList, cacheClear, cacheDeepScan, previewCacheEnabled, setPreviewCacheEnabled,
  clearCacheOnCloseEnabled, setClearCacheOnClose,
} from '../cache'

const staleDays = 14
const stats = reactive({ count: 0, totalBytes: 0 })
const entries = ref([])
const busy = ref('')
const scanResult = ref(null)
const opts = reactive({ preview: previewCacheEnabled(), clearOnClose: clearCacheOnCloseEnabled() })

function when(ts) {
  if (!ts) return '—'
  return formatDate(Math.floor(ts / 1000))
}

async function refresh() {
  try {
    const s = await cacheStats()
    stats.count = s.count
    stats.totalBytes = s.totalBytes
    entries.value = (await cacheList()).slice(0, 200)
  } catch (e) {
    toast('读取缓存信息失败', 'err')
  }
}

async function clearNow() {
  const ok = await askConfirm({
    title: '清理应用内预览缓存？',
    message: `将清空 ${stats.count} 条预览缓存（约 ${formatBytes(stats.totalBytes)}）。只影响 Firefly 的浏览器内缓存，不会删除系统下载目录或服务器上的任何文件。`,
    confirmText: '立即清理',
  })
  if (!ok) return
  busy.value = 'clear'
  try {
    const ok2 = await cacheClear()
    scanResult.value = null
    await refresh()
    toast(ok2 ? '应用内预览缓存已清理' : '缓存清理未完成（浏览器可能禁用了存储）', ok2 ? 'ok' : 'err')
  } catch (e) {
    toast('清理失败：' + (e.message || '未知错误'), 'err')
  } finally {
    busy.value = ''
  }
}

async function deepScan() {
  busy.value = 'scan'
  try {
    scanResult.value = await cacheDeepScan({ staleDays })
    await refresh()
    toast(`深度扫描完成，清理 ${scanResult.value.removed} 条失效缓存`)
  } catch (e) {
    toast('深度扫描失败：' + (e.message || '未知错误'), 'err')
  } finally {
    busy.value = ''
  }
}

function togglePreview(v) {
  opts.preview = v
  setPreviewCacheEnabled(v)
  state.refreshTick++
  toast(v ? '已开启预览缓存' : '已关闭预览缓存，不再写入新的缓存')
}

function toggleClearOnClose(v) {
  opts.clearOnClose = v
  setClearCacheOnClose(v)
  toast(v ? '关闭应用时将自动清理应用内缓存' : '关闭应用时保留应用内缓存')
}

onMounted(refresh)
</script>
