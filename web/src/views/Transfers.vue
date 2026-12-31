<template>
  <div class="page transfers-page">
    <div class="page-head">
      <div>
        <h1>文件传输</h1>
      </div>
      <div class="head-actions">
        <div class="seg">
          <button :class="{ active: filter === 'all' }" @click="filter = 'all'">全部 {{ state.tasks.length }}</button>
          <button :class="{ active: filter === 'upload' }" @click="filter = 'upload'">上传 {{ upCount }}</button>
          <button :class="{ active: filter === 'download' }" @click="filter = 'download'">下载 {{ downCount }}</button>
        </div>
      </div>
    </div>

    <div class="tr-toolbar">
      <label class="check-wrap" title="全选">
        <input type="checkbox" :checked="allSelected" :disabled="!shown.length" @change="toggleAll" />
        <span class="custom-check"><Check :size="12" /></span>
      </label>
      <span v-if="selected.size" class="muted small">已选 {{ selected.size }} 项</span>
      <button class="btn btn-soft sm" :disabled="selected.size !== 1 || !canPause" title="仅选中一项时可暂停" @click="pauseSelected">
        <Pause :size="15" /><span>暂停</span>
      </button>
      <button class="btn btn-soft sm" :disabled="selected.size !== 1 || !canResume" title="仅选中一项时可继续 / 重试" @click="resumeSelected">
        <Play :size="15" /><span>继续</span>
      </button>
      <button class="btn btn-soft sm danger-soft" :disabled="!selected.size" @click="deleteSelected">
        <Trash2 :size="15" /><span>删除任务</span>
      </button>
      <button class="btn btn-ghost sm" :disabled="!finishedCount" @click="clearFinished">
        <Eraser :size="15" /><span class="hide-xs">清除已完成</span>
      </button>
      <span class="spacer"></span>
      <span class="muted small hide-sm">
        上传中的任务会显示分块进度；已完成的任务可点「删除传输记录」仅移除记录，不删除网盘、服务器磁盘或本地文件；直接删除已完成的上传任务则会同时移除服务器文件。
      </span>
    </div>

    <div v-if="!shown.length" class="tr-empty">
      <div class="empty-orb"><ArrowUpDown :size="30" /></div>
      <h4>{{ state.tasks.length ? '当前筛选下没有任务' : '暂无传输任务' }}</h4>
      <p>在「我的文件」或「加密文件」中上传，或点击文件下载，任务会显示在这里。</p>
      <router-link to="/files" class="btn btn-primary btn-sm"><FolderClosed :size="15" /> 去选择文件</router-link>
    </div>

    <div v-else class="tr-list">
      <div v-for="t in shown" :key="t.id" class="tr-item" :class="{ selected: selected.has(t.id) }">
        <label class="check-wrap" @click.stop>
          <input type="checkbox" :checked="selected.has(t.id)" @change="toggle(t.id)" />
          <span class="custom-check"><Check :size="12" /></span>
        </label>

        <div class="tr-thumb">
          <FileThumb :file="t.file" size="md" />
          <span class="tr-dir-badge" :class="t.kind === 'upload' ? 'up' : 'down'" :title="t.kind === 'upload' ? '上传' : '下载'">
            <ArrowUp v-if="t.kind === 'upload'" :size="11" stroke-width="3" />
            <ArrowDown v-else :size="11" stroke-width="3" />
          </span>
        </div>

        <div class="tr-main">
          <div class="tr-top">
            <span class="tr-short" :title="'文件名前 5 个字符'">{{ firstChars(t.name, 5) }}</span>
            <span class="tr-name" :title="t.name">{{ t.name }}</span>
            <span class="tr-kind" :class="t.kind === 'upload' ? 'up' : 'down'">
              {{ t.kind === 'upload' ? '上传' : '下载' }}
            </span>
            <span class="tr-kind" v-if="t.scope === 'vault'">加密空间</span>
            <span class="tr-status" :class="'st-' + t.status">{{ statusText(t) }}</span>
          </div>

          <div class="tr-mid">
            <div class="mini-bar">
              <i :class="{ ok: t.status === 'done', err: t.status === 'error', paused: t.status === 'paused' }" :style="{ width: Math.max(0, Math.min(100, t.progress || 0)) + '%' }"></i>
            </div>
            <span class="tr-pct mono">{{ Math.round(t.progress || 0) }}%</span>
          </div>

          <div class="tr-bottom">
            <span class="sp"><Gauge :size="13" /> {{ t.status === 'uploading' || t.status === 'downloading' ? (t.speed ? formatSpeed(t.speed) : '计算中…') : '—' }}</span>
            <span class="sp"><HardDrive :size="13" /> {{ formatBytes(t.size) }}<template v-if="t.status === 'uploading' || t.status === 'downloading'">{{ ' / 已传 ' + formatBytes(t.uploaded || 0) }}</template></span>
            <span class="sp"><Clock :size="13" /> {{ etaText(t) }}</span>
            <span class="sp" v-if="t.totalChunks > 1"><Boxes :size="13" /> 分块 {{ t.doneChunks }}/{{ t.totalChunks }} · {{ formatBytes(t.chunkSize) }}/块</span>
            <span class="sp" v-if="t.instant"><Zap :size="13" /> 秒传</span>
            <span class="sp" v-if="t.retries"><RefreshCw :size="13" /> 重试 {{ t.retries }}/3</span>
            <span class="tr-err" v-if="t.error" :title="t.error">{{ t.error }}</span>
            <span class="muted" v-else-if="t.phase && t.status !== 'done'">{{ t.phase }}</span>
          </div>
        </div>

        <div class="tr-actions">
          <button
            v-if="['queued', 'hashing', 'checking', 'uploading', 'merging', 'downloading'].includes(t.status)"
            class="icon-btn sm" title="暂停" @click="pauseTask(t.id)"
          ><Pause :size="16" /></button>
          <button
            v-else-if="t.status === 'paused' || t.status === 'error'"
            class="icon-btn sm" :title="t.status === 'error' ? '重试' : '继续'" @click="resumeTask(t.id)"
          ><RotateCw v-if="t.status === 'error'" :size="16" /><Play v-else :size="16" /></button>
          <button
            v-if="t.status === 'done'"
            class="btn btn-ghost sm tr-record-btn"
            title="只删除这条传输记录，不删除服务器磁盘和用户端文件"
            @click="removeRecord(t)"
          ><ListX :size="14" /><span>删除传输记录</span></button>
          <button
            class="icon-btn sm danger"
            :title="t.kind === 'upload' && t.status === 'done' ? '删除任务并移除服务器文件' : '删除任务'"
            @click="confirmRemove(t)"
          ><X :size="16" /></button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, reactive, ref, watch } from 'vue'
import {
  ArrowUpDown, ArrowUp, ArrowDown, Pause, Play, RotateCw, X, Trash2, Eraser, Check, Gauge, HardDrive, Clock, Boxes, Zap, RefreshCw, FolderClosed, ListX,
} from 'lucide-vue-next'
import FileThumb from '../components/FileThumb.vue'
import { state, pauseTask, resumeTask, removeTask, removeTasks, removeTaskRecord, askConfirm, toast } from '../store'
import { formatBytes, formatSpeed, formatETA, firstChars } from '../utils'

const filter = ref('all')
const selected = reactive(new Set())

const upCount = computed(() => state.tasks.filter((t) => t.kind === 'upload').length)
const downCount = computed(() => state.tasks.filter((t) => t.kind === 'download').length)
const shown = computed(() => state.tasks.filter((t) => filter.value === 'all' || t.kind === filter.value))
const finishedCount = computed(() => state.tasks.filter((t) => ['done', 'error'].includes(t.status)).length)
const allSelected = computed(() => shown.value.length > 0 && shown.value.every((t) => selected.has(t.id)))
const selectedTasks = computed(() => state.tasks.filter((t) => selected.has(t.id)))
const activeStatuses = ['queued', 'hashing', 'checking', 'uploading', 'merging', 'downloading']
const canPause = computed(() => selectedTasks.value.length === 1 && activeStatuses.includes(selectedTasks.value[0].status))
const canResume = computed(() => selectedTasks.value.length === 1 && ['paused', 'error'].includes(selectedTasks.value[0].status))

watch(shown, (list) => {
  for (const id of Array.from(selected)) {
    if (!list.some((t) => t.id === id)) selected.delete(id)
  }
})

function toggle(id) {
  if (selected.has(id)) selected.delete(id)
  else selected.add(id)
}
function toggleAll() {
  if (allSelected.value) shown.value.forEach((t) => selected.delete(t.id))
  else shown.value.forEach((t) => selected.add(t.id))
}

function pauseSelected() {
  const t = selectedTasks.value[0]
  if (t) pauseTask(t.id)
}
function resumeSelected() {
  const t = selectedTasks.value[0]
  if (t) resumeTask(t.id)
}

async function deleteSelected() {
  const list = selectedTasks.value
  if (!list.length) return
  const doneUploads = list.filter((t) => t.kind === 'upload' && t.status === 'done').length
  const active = list.filter((t) => activeStatuses.includes(t.status)).length
  const parts = []
  if (active) parts.push(`${active} 个进行中的任务会被取消，服务器上的临时分块会被清理`)
  if (doneUploads) parts.push(`${doneUploads} 个已完成的上传会同时从服务器永久删除对应文件`)
  const ok = await askConfirm({
    title: `删除 ${list.length} 个任务？`,
    message: parts.length ? parts.join('；') + '。下载任务只移除记录，不会影响任何文件。' : '下载任务只移除记录，不会影响任何文件。',
    confirmText: '删除任务',
    danger: true,
  })
  if (!ok) return
  await removeTasks(list.map((t) => t.id))
  selected.clear()
}

async function confirmRemove(t) {
  if (t.kind === 'upload' && t.status === 'done') {
    const ok = await askConfirm({
      title: '删除任务并移除服务器文件？',
      message: `「${t.name}」已上传完成。删除该任务会同时把它从服务器永久移除（不进入回收站）；若只想隐藏记录，请先下载或改用「清除已完成」。`,
      confirmText: '移除服务器文件',
      danger: true,
    })
    if (!ok) return
  } else if (t.kind === 'upload' && activeStatuses.includes(t.status)) {
    const ok = await askConfirm({
      title: '取消上传？',
      message: `将取消「${t.name}」的上传，并清理服务器上已上传的临时分块。`,
      confirmText: '取消上传',
      danger: true,
    })
    if (!ok) return
  }
  selected.delete(t.id)
  await removeTask(t.id)
}

function removeRecord(t) {
  selected.delete(t.id)
  removeTaskRecord(t.id)
}

async function clearFinished() {
  const ids = state.tasks.filter((t) => ['done', 'error'].includes(t.status) && t.kind === 'download').map((t) => t.id)
  const upDone = state.tasks.filter((t) => t.status === 'done' && t.kind === 'upload').length
  if (upDone) {
    const ok = await askConfirm({
      title: '清除已完成任务',
      message: `已完成的上传记录也会被清除（对应文件仍保留在网盘中，不会删除）。共 ${ids.length + upDone} 项。`,
      confirmText: '清除',
    })
    if (!ok) return
  }
  // Removing done upload tasks would call DELETE /permanent in removeTask, which we do not want here,
  // so only drop their task entries locally; downloads are removed via removeTask.
  state.tasks = state.tasks.filter((t) => {
    if (t.status !== 'done' && t.status !== 'error') return true
    if (t.kind === 'upload') return false
    return false
  })
  for (const id of ids) selected.delete(id)
  toast('已清除完成的任务记录（网盘文件保持不变）')
}

const STATUS_LABEL = {
  queued: '排队中',
  hashing: '计算指纹',
  checking: '秒传校验',
  uploading: '上传中',
  merging: '合并校验',
  downloading: '下载中',
  paused: '已暂停',
  done: '已完成',
  error: '失败',
}
function statusText(t) {
  return STATUS_LABEL[t.status] || t.status
}
function etaText(t) {
  if (t.status === 'done') return '耗时记录见日志'
  if (t.status === 'paused') return '已暂停'
  if (t.status === 'error') return '可重试'
  if (t.eta == null || !(t.speed > 0)) return t.status === 'queued' ? '等待中' : '估算中…'
  return formatETA(t.eta)
}
</script>
