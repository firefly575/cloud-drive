<template>
  <div v-if="visible" class="upload-queue no-print" :class="{ collapsed }">
    <div class="uq-head" @click="collapsed = !collapsed">
      <div class="uq-title">
        <span class="uq-icon"><ArrowUp :size="15" /></span>
        <strong>上传队列</strong>
        <span class="uq-count">{{ summaryText }}</span>
      </div>
      <div class="uq-overall">
        <div class="mini-bar"><i :style="{ width: overall + '%' }"></i></div>
        <span class="mono">{{ overall.toFixed(0) }}%</span>
      </div>
      <div class="uq-head-actions">
        <router-link to="/transfers" class="link-btn" @click.stop>查看全部</router-link>
        <button class="icon-btn sm" :title="collapsed ? '展开' : '收起'" @click.stop="collapsed = !collapsed">
          <ChevronUp v-if="collapsed" :size="16" /><ChevronDown v-else :size="16" />
        </button>
        <button
          class="icon-btn sm uq-close"
          :title="activeCount ? '关闭弹窗（上传在后台继续）' : '关闭上传队列'"
          aria-label="关闭上传队列"
          @click.stop="closeQueue"
        ><X :size="16" /></button>
      </div>
    </div>
    <Transition name="uq-expand">
      <div v-if="!collapsed" class="uq-body">
        <div v-for="t in shown" :key="t.id" class="uq-row">
          <div class="uq-thumb"><FileThumb :file="t.file" size="sm" /></div>
          <div class="uq-info">
            <div class="uq-name-row">
              <span class="uq-name" :title="t.name">{{ t.name }}</span>
              <span class="uq-state" :class="'st-' + t.status">{{ stateText(t) }}</span>
            </div>
            <div class="uq-bar-row">
              <div class="mini-bar"><i :class="{ ok: t.status === 'done', err: t.status === 'error' }" :style="{ width: (t.progress || 0) + '%' }"></i></div>
              <span class="mono uq-pct">{{ Math.round(t.progress || 0) }}%</span>
              <span v-if="t.totalChunks > 1" class="uq-chunk">分块 {{ t.doneChunks }}/{{ t.totalChunks }}</span>
            </div>
            <div class="uq-sub">
              <span>{{ t.scope === 'vault' ? '加密空间 · ' : '' }}{{ phaseText(t) }}</span>
              <span v-if="t.status === 'uploading' && t.speed">{{ formatSpeed(t.speed) }} · 剩余 {{ formatETA(t.eta) }}</span>
              <span v-if="t.status === 'error'" class="err-text">{{ t.error }}</span>
            </div>
          </div>
          <div class="uq-actions">
            <button
              v-if="['queued', 'hashing', 'checking', 'uploading', 'merging'].includes(t.status)"
              class="icon-btn sm" title="暂停" @click="pauseTask(t.id)"
            ><Pause :size="15" /></button>
            <button v-else-if="t.status === 'paused' || t.status === 'error'" class="icon-btn sm" :title="t.status === 'error' ? '重试' : '继续'" @click="resumeTask(t.id)">
              <RotateCw v-if="t.status === 'error'" :size="15" /><Play v-else :size="15" />
            </button>
            <button class="icon-btn sm danger" :title="t.status === 'done' ? '删除任务并移除服务器文件' : '取消上传'" @click="handleRemove(t)">
              <X :size="15" />
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import { ArrowUp, ChevronDown, ChevronUp, Pause, Play, X, RotateCw } from 'lucide-vue-next'
import { state, pauseTask, resumeTask, removeTask, askConfirm, closeUploadQueue, toast } from '../store'
import { formatETA, formatSpeed } from '../utils'
import FileThumb from './FileThumb.vue'

const collapsed = ref(false)
const tasks = computed(() => state.tasks.filter((t) => t.kind === 'upload'))
const visible = computed(() => tasks.value.length > 0 && state.uploadQueueOpen)
const priority = { uploading: 0, hashing: 1, checking: 1, merging: 2, queued: 3, paused: 4, error: 5, done: 6 }
const shown = computed(() => [...tasks.value].sort((a, b) => (priority[a.status] ?? 9) - (priority[b.status] ?? 9) || b.createdAt - a.createdAt).slice(0, 6))

const activeCount = computed(() => tasks.value.filter((t) => !['done', 'error'].includes(t.status)).length)
const doneCount = computed(() => tasks.value.filter((t) => t.status === 'done').length)
const summaryText = computed(() => `${activeCount.value} 个进行中${doneCount.value ? ` · ${doneCount.value} 个已完成` : ''}`)
const overall = computed(() => {
  const total = tasks.value.reduce((s, t) => s + Math.max(1, t.size || 0), 0)
  const done = tasks.value.reduce((s, t) => s + Math.max(1, t.size || 0) * ((t.progress || 0) / 100), 0)
  return total ? Math.min(100, (done / total) * 100) : 0
})

function stateText(t) {
  switch (t.status) {
    case 'hashing': return '校验中'
    case 'checking': return '秒传校验'
    case 'uploading': return '上传中'
    case 'merging': return '合并中'
    case 'queued': return '等待中'
    case 'paused': return '已暂停'
    case 'error': return '失败'
    case 'done': return t.instant ? '秒传完成' : '已完成'
    default: return t.status
  }
}
function phaseText(t) {
  if (t.status === 'done') return t.instant ? '零字节上传，仅创建引用' : '已保存到网盘'
  if (t.status === 'paused') return '点击继续可断点续传'
  return t.phase || ''
}
async function handleRemove(t) {
  if (t.status === 'done') {
    const ok = await askConfirm({
      title: '删除上传任务',
      message: `「${t.name}」已上传完成。删除该任务会同时从服务器永久删除这个文件，确定继续吗？`,
      confirmText: '删除任务和文件',
      danger: true,
    })
    if (!ok) return
  }
  await removeTask(t.id)
}

function closeQueue() {
  const running = activeCount.value
  closeUploadQueue()
  if (running > 0) toast('上传队列弹窗已关闭，上传任务在后台继续，可在「文件传输」查看进度')
}
</script>
