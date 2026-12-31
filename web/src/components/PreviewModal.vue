<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="file" class="preview-mask" @mousedown.self="close">
        <div class="preview-card" role="dialog" aria-modal="true">
          <header class="preview-head">
            <div class="preview-title">
              <FileThumb :file="file" size="sm" />
              <div class="preview-name-wrap">
                <div class="preview-name" :title="file.name">{{ file.name }}</div>
                <div class="preview-meta">
                  {{ kindLabel }} · {{ formatBytes(file.size) }}
                  <span v-if="file.scope === 'vault'" class="vault-chip"><Lock :size="11" /> 加密文件</span>
                </div>
              </div>
            </div>
            <div class="preview-actions">
              <span v-if="savedFlash" class="saved-flag"><Check :size="14" /> 已保存</span>
              <button
                v-if="kind === 'text' && editable"
                class="btn btn-primary btn-sm"
                :disabled="saving || !dirty"
                @click="saveText"
              ><Save :size="15" /> {{ saving ? '保存中…' : '保存' }}</button>
              <button class="btn btn-ghost btn-sm" title="下载到设备" @click="download"><Download :size="15" /><span class="hide-xs"> 下载</span></button>
              <button class="icon-btn" title="关闭" @click="close"><X :size="19" /></button>
            </div>
          </header>

          <div class="preview-body">
            <!-- Image -->
            <div v-if="kind === 'image'" class="pv-center">
              <div v-if="mediaError" class="pv-error"><ImageOff :size="30" /><p>图片加载失败，请确认已解锁加密空间或重新登录。</p></div>
              <div
                v-else
                ref="viewport"
                class="pv-zoom pv-zoom-img"
                :class="{ zoomed: zoom > 1.001, dragging: dragging }"
                @wheel.prevent="onWheel"
                @dblclick="onDblClick"
                @pointerdown="onPointerDown"
                @pointermove="onPointerMove"
                @pointerup="onPointerUp"
                @pointercancel="onPointerUp"
              >
                <div class="pv-zoom-stage" :style="stageStyle">
                  <img class="pv-image" :src="inlineUrl(file)" :alt="file.name" draggable="false" @error="mediaError = true" />
                </div>
                <div class="pv-zoom-bar" @pointerdown.stop @dblclick.stop @wheel.stop>
                  <button type="button" title="缩小（-）" @click="zoomStep(-1)"><ZoomOut :size="16" /></button>
                  <button type="button" class="pv-zoom-val" title="恢复适应窗口（0）" @click="resetZoom">{{ zoomPct }}%</button>
                  <button type="button" title="放大（+）" @click="zoomStep(1)"><ZoomIn :size="16" /></button>
                </div>
              </div>
            </div>

            <!-- Video -->
            <div v-else-if="kind === 'video'" class="pv-video-wrap">
              <div class="quality-row">
                <span class="quality-label"><Clapperboard :size="15" /> 画质</span>
                <div class="quality-chips">
                  <button
                    v-for="q in qualities"
                    :key="q.value"
                    class="chip sm"
                    :class="{ active: quality === q.value }"
                    :disabled="q.value !== 'original' && !state.caps.hls"
                    :title="q.value !== 'original' && !state.caps.hls ? '服务器未配置 ffmpeg，仅支持原画' : ''"
                    @click="switchQuality(q.value)"
                  >{{ q.label }}</button>
                </div>
                <span v-if="transcoding" class="quality-status"><LoaderCircle class="spin" :size="14" /> 正在转码 {{ quality }}…</span>
                <span v-else-if="quality !== 'original'" class="quality-status ok">HLS 流 · {{ quality }}</span>
              </div>
              <div
                ref="viewport"
                class="pv-video pv-zoom pv-zoom-video"
                :class="{ zoomed: zoom > 1.001, dragging: dragging }"
                @wheel.prevent="onWheel"
                @pointerdown="onPointerDown"
                @pointermove="onPointerMove"
                @pointerup="onPointerUp"
                @pointercancel="onPointerUp"
              >
                <div class="pv-zoom-stage" :style="stageStyle">
                  <video ref="videoEl" controls playsinline preload="metadata" draggable="false" @error="onVideoError"></video>
                </div>
                <div v-if="quality === 'original' && originalBuffering" class="video-overlay"><LoaderCircle class="spin" :size="18" /> 正在缓冲…</div>
                <div class="pv-zoom-bar" @pointerdown.stop @dblclick.stop @wheel.stop>
                  <button type="button" title="缩小（-）" @click="zoomStep(-1)"><ZoomOut :size="16" /></button>
                  <button type="button" class="pv-zoom-val" title="恢复适应窗口（0）" @click="resetZoom">{{ zoomPct }}%</button>
                  <button type="button" title="放大（+）" @click="zoomStep(1)"><ZoomIn :size="16" /></button>
                </div>
              </div>
            </div>

            <!-- Audio -->
            <div v-else-if="kind === 'audio'" class="pv-center">
              <div class="audio-card">
                <div class="audio-disc"><Music2 :size="38" /></div>
                <div class="audio-title">{{ file.name }}</div>
                <audio controls autoplay :src="inlineUrl(file)" class="pv-audio"></audio>
              </div>
            </div>

            <!-- Text editor -->
            <div v-else-if="kind === 'text'" class="pv-text-wrap">
              <div v-if="loading" class="pv-loading"><LoaderCircle class="spin" :size="22" /> 正在读取文本…</div>
              <div v-else-if="loadError" class="pv-error"><FileWarning :size="30" /><p>{{ loadError }}</p></div>
              <template v-else>
                <textarea
                  v-model="text"
                  class="pv-editor"
                  :readonly="!editable"
                  spellcheck="false"
                  autocomplete="off"
                  autocapitalize="off"
                  placeholder="空文件"
                  @input="onEdit"
                  @keydown.ctrl.s.prevent="saveText"
                  @keydown.meta.s.prevent="saveText"
                ></textarea>
                <div class="editor-foot">
                  <span v-if="!editable">该类型仅支持查看，不支持编辑</span>
                  <span v-else-if="dirty" class="dirty-flag">● 有未保存的修改</span>
                  <span v-else>可编辑 · Ctrl / ⌘ + S 保存</span>
                  <span>{{ text.length }} 字符 · UTF-8</span>
                </div>
              </template>
            </div>

            <!-- PDF -->
            <div v-else-if="kind === 'pdf'" class="pv-doc-wrap">
              <div v-if="loading" class="pv-loading"><LoaderCircle class="spin" :size="22" /> 正在解析 PDF…</div>
              <div v-else-if="loadError" class="pv-error"><FileWarning :size="30" /><p>{{ loadError }}</p></div>
              <div v-show="!loading && !loadError" ref="pdfBox" class="pv-pdf"></div>
            </div>

            <!-- DOCX -->
            <div v-else-if="kind === 'docx'" class="pv-doc-wrap">
              <div v-if="loading" class="pv-loading"><LoaderCircle class="spin" :size="22" /> 正在渲染 Word 文档…</div>
              <div v-else-if="loadError" class="pv-error"><FileWarning :size="30" /><p>{{ loadError }}</p></div>
              <div v-show="!loading && !loadError" ref="docxBox" class="pv-docx"></div>
            </div>

            <!-- PPTX -->
            <div v-else-if="kind === 'pptx'" class="pv-doc-wrap">
              <div v-if="loading" class="pv-loading"><LoaderCircle class="spin" :size="22" /> 正在解析演示文稿…</div>
              <div v-else-if="loadError" class="pv-error"><FileWarning :size="30" /><p>{{ loadError }}</p></div>
              <div v-if="slides.length" class="pv-pptx">
                <div v-for="(s, i) in slides" :key="i" class="ppt-slide">
                  <div class="ppt-no">幻灯片 {{ i + 1 }} / {{ slides.length }}</div>
                  <template v-if="s.lines.length">
                    <p v-for="(line, j) in s.lines" :key="j" :class="{ 'ppt-title': j === 0 }">{{ line }}</p>
                  </template>
                  <p v-else class="muted">（此页没有可提取的文本）</p>
                </div>
                <p class="pv-tip"><Info :size="13" /> PPTX 以文本大纲方式预览，复杂版式与图片请下载后用演示软件查看。</p>
              </div>
            </div>

            <!-- Unsupported -->
            <div v-else class="pv-center">
              <div class="unsupported">
                <div class="unsupported-icon"><FileTypeIcon :file="file" :size="52" /></div>
                <h4>该格式暂不支持在线预览</h4>
                <p>你仍然可以将它下载到设备后用本地应用打开。</p>
                <button class="btn btn-primary" @click="download"><Download :size="16" /> 下载文件</button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  X, Download, Save, Check, Lock, Info, Clapperboard, LoaderCircle, ImageOff, Music2, FileWarning, File as FileIcon,
  ZoomIn, ZoomOut,
} from 'lucide-vue-next'
import { state, closePreview, toast, openVaultUnlock, handleVaultError } from '../store'
import { api, http } from '../api'
import {
  inlineUrl, downloadUrl, fileKind, isEditableText, formatBytes,
} from '../utils'
import { cacheGet, cachePut, cacheKey, previewCacheEnabled } from '../cache'
import { registerBackHandler } from '../back'
import { downloadFiles } from '../store'
import FileThumb from './FileThumb.vue'
import FileTypeIcon from './FileTypeIcon.vue'

const file = computed(() => state.preview)
const kind = computed(() => (file.value ? fileKind(file.value) : 'other'))
const kindLabel = computed(() => {
  const map = { image: '图片', video: '视频', audio: '音频', text: '文本', pdf: 'PDF 文档', docx: 'Word 文档', pptx: '演示文稿', other: '文件' }
  return map[kind.value] || '文件'
})

const loading = ref(false)
const loadError = ref('')
const mediaError = ref(false)
const editable = ref(false)
const text = ref('')
const originalText = ref('')
const dirty = ref(false)
const saving = ref(false)
const savedFlash = ref(false)
const slides = ref([])
const pdfBox = ref(null)
const docxBox = ref(null)
const videoEl = ref(null)
const originalBuffering = ref(false)

// ---------------- Zoom / pan (image & video) ----------------
const viewport = ref(null)
const zoom = ref(1)
const panX = ref(0)
const panY = ref(0)
const dragging = ref(false)
const MIN_ZOOM = 0.5
const MAX_ZOOM = 8

const zoomPct = computed(() => Math.round(zoom.value * 100))
const stageStyle = computed(() => ({
  transform: `translate3d(${panX.value}px, ${panY.value}px, 0) scale(${zoom.value})`,
}))

// Layout size of the media before the CSS transform is applied.
function mediaBaseSize() {
  const vp = viewport.value
  if (!vp) return { w: 0, h: 0 }
  if (kind.value === 'image') {
    const img = vp.querySelector('img.pv-image')
    if (img && img.clientWidth > 0) return { w: img.clientWidth, h: img.clientHeight }
  }
  return { w: vp.clientWidth, h: vp.clientHeight }
}

// Keep the zoomed content from being dragged completely out of view.
function clampPan() {
  const vp = viewport.value
  if (!vp) return
  const s = zoom.value
  if (s <= 1.001) {
    panX.value = 0
    panY.value = 0
    return
  }
  const { w, h } = mediaBaseSize()
  const maxX = Math.max(0, (w * s - vp.clientWidth) / 2)
  const maxY = Math.max(0, (h * s - vp.clientHeight) / 2)
  panX.value = Math.min(maxX, Math.max(-maxX, panX.value))
  panY.value = Math.min(maxY, Math.max(-maxY, panY.value))
}

// Zoom to `target` keeping the content point under (clientX, clientY) fixed.
function zoomAt(clientX, clientY, target) {
  const vp = viewport.value
  if (!vp) return
  const s0 = zoom.value
  const s1 = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, target))
  if (Math.abs(s1 - s0) < 0.0005) return
  const rect = vp.getBoundingClientRect()
  const mx = clientX - (rect.left + rect.width / 2)
  const my = clientY - (rect.top + rect.height / 2)
  const ratio = s1 / s0
  panX.value = mx - (mx - panX.value) * ratio
  panY.value = my - (my - panY.value) * ratio
  zoom.value = s1
  clampPan()
}

function zoomCenter(target) {
  const vp = viewport.value
  if (!vp) return
  const rect = vp.getBoundingClientRect()
  zoomAt(rect.left + rect.width / 2, rect.top + rect.height / 2, target)
}

function zoomStep(dir) {
  zoomCenter(zoom.value * (dir > 0 ? 1.25 : 1 / 1.25))
}

function resetZoom() {
  zoom.value = 1
  panX.value = 0
  panY.value = 0
  dragging.value = false
  pinch = null
  pointers.clear()
}

function onWheel(e) {
  if (kind.value !== 'image' && kind.value !== 'video') return
  const factor = Math.pow(1.0018, -e.deltaY)
  zoomAt(e.clientX, e.clientY, zoom.value * factor)
}

function onDblClick(e) {
  if (kind.value !== 'image') return
  if (zoom.value > 1.001) {
    resetZoom()
  } else {
    zoomAt(e.clientX, e.clientY, 2.5)
  }
}

// Pointer tracking for drag-to-pan and two-finger pinch zoom.
const pointers = new Map()
let panStart = null
let pinch = null

function onPointerDown(e) {
  if (kind.value !== 'image' && kind.value !== 'video') return
  if (e.pointerType === 'mouse' && e.button !== 0) return
  const vp = viewport.value
  if (!vp) return
  if (kind.value === 'video') {
    // At 1x the video is fully visible: let the native controls work untouched.
    if (zoom.value <= 1.001) return
    // Don't steal drags that start on the native control bar at the bottom.
    const v = videoEl.value
    if (v) {
      const r = v.getBoundingClientRect()
      if (e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.bottom - 56 && e.clientY <= r.bottom) return
    }
  }
  pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
  if (pointers.size === 1) {
    panStart = { x: e.clientX, y: e.clientY, panX: panX.value, panY: panY.value, moved: false }
    pinch = null
  } else if (pointers.size === 2) {
    const [a, b] = Array.from(pointers.values())
    pinch = {
      dist: Math.hypot(a.x - b.x, a.y - b.y) || 1,
      mid: { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 },
      zoom: zoom.value,
      panX: panX.value,
      panY: panY.value,
    }
    panStart = null
    dragging.value = true
  }
}

function onPointerMove(e) {
  if (!pointers.has(e.pointerId)) return
  pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
  const vp = viewport.value
  if (!vp) return
  if (pointers.size >= 2 && pinch) {
    const [a, b] = Array.from(pointers.values())
    const dist = Math.hypot(a.x - b.x, a.y - b.y) || 1
    const mid = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 }
    const s1 = Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, pinch.zoom * (dist / pinch.dist)))
    const rect = vp.getBoundingClientRect()
    const cx = rect.left + rect.width / 2
    const cy = rect.top + rect.height / 2
    const ratio = s1 / pinch.zoom
    panX.value = mid.x - cx - ratio * (pinch.mid.x - cx - pinch.panX)
    panY.value = mid.y - cy - ratio * (pinch.mid.y - cy - pinch.panY)
    zoom.value = s1
    clampPan()
    return
  }
  if (!panStart) return
  const dx = e.clientX - panStart.x
  const dy = e.clientY - panStart.y
  if (!panStart.moved) {
    if (Math.hypot(dx, dy) < 4) return
    if (zoom.value <= 1.001) return
    panStart.moved = true
    dragging.value = true
    try {
      vp.setPointerCapture(e.pointerId)
    } catch (err) {
      /* ignore */
    }
  }
  panX.value = panStart.panX + dx
  panY.value = panStart.panY + dy
  clampPan()
}

function onPointerUp(e) {
  if (!pointers.has(e.pointerId)) return
  pointers.delete(e.pointerId)
  const vp = viewport.value
  if (vp) {
    try {
      if (vp.hasPointerCapture && vp.hasPointerCapture(e.pointerId)) vp.releasePointerCapture(e.pointerId)
    } catch (err) {
      /* ignore */
    }
  }
  if (pointers.size === 1) {
    // Pinch ended with one finger still down: continue as a drag.
    const [p] = Array.from(pointers.values())
    panStart = { x: p.x, y: p.y, panX: panX.value, panY: panY.value, moved: true }
    pinch = null
    return
  }
  if (pointers.size === 0) {
    panStart = null
    pinch = null
    dragging.value = false
  }
}

const qualities = [
  { value: 'original', label: '原画' },
  { value: '1080p', label: '1080P' },
  { value: '720p', label: '720P' },
  { value: '480p', label: '480P' },
  { value: '360p', label: '360P' },
]
const quality = ref('original')
const transcoding = ref(false)

let loadSeq = 0
let hls = null
let videoAbort = null

function cleanupMedia() {
  originalBuffering.value = false
  if (hls) {
    try {
      hls.destroy()
    } catch (e) {
      /* ignore */
    }
    hls = null
  }
  if (videoAbort) {
    try {
      videoAbort.abort()
    } catch (e) {
      /* ignore */
    }
    videoAbort = null
  }
  const v = videoEl.value
  if (v) {
    try {
      v.pause()
      v.removeAttribute('src')
      v.load()
    } catch (e) {
      /* ignore */
    }
  }
}

function onEdit() {
  dirty.value = text.value !== originalText.value
  savedFlash.value = false
}

async function saveText() {
  if (!file.value || saving.value || !editable.value) return
  if (!dirty.value) {
    toast('没有需要保存的修改')
    return
  }
  saving.value = true
  try {
    const r = await http.put(`/api/files/${file.value.id}/content`, { content: text.value })
    state.preview = r.file
    originalText.value = text.value
    dirty.value = false
    savedFlash.value = true
    state.refreshTick++
    toast('已保存并覆盖旧版本')
    setTimeout(() => (savedFlash.value = false), 2200)
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '保存失败', 'err')
  } finally {
    saving.value = false
  }
}

function download() {
  if (file.value) downloadFiles([file.value])
}

async function fetchPreviewBlob(f) {
  const res = await fetch(inlineUrl(f), { credentials: 'same-origin' })
  if (!res.ok) {
    let msg = `加载失败（${res.status}）`
    if (res.status === 423) {
      state.vault.unlocked = false
      openVaultUnlock()
      msg = '加密空间已锁定，请输入密码解锁'
    } else {
      try {
        const d = await res.json()
        if (d && d.message) msg = d.message
      } catch (e) {
        /* ignore */
      }
    }
    throw new Error(msg)
  }
  return await res.blob()
}

async function renderPdf(buf, seq) {
  const pdfjsLib = await import('pdfjs-dist')
  const workerUrl = (await import('pdfjs-dist/build/pdf.worker.min.mjs?url')).default
  pdfjsLib.GlobalWorkerOptions.workerSrc = workerUrl
  const pdf = await pdfjsLib.getDocument({ data: new Uint8Array(buf) }).promise
  if (seq !== loadSeq) return
  const box = pdfBox.value
  if (!box) return
  box.innerHTML = ''
  const total = Math.min(pdf.numPages, 80)
  const baseWidth = Math.max(280, Math.min(860, box.clientWidth || 760))
  for (let n = 1; n <= total; n++) {
    if (seq !== loadSeq) return
    const page = await pdf.getPage(n)
    const vp1 = page.getViewport({ scale: 1 })
    const dpr = Math.min(window.devicePixelRatio || 1, 2)
    const scale = (baseWidth / vp1.width) * dpr
    const vp = page.getViewport({ scale })
    const canvas = document.createElement('canvas')
    canvas.width = Math.floor(vp.width)
    canvas.height = Math.floor(vp.height)
    canvas.style.width = `${Math.floor(vp.width / dpr)}px`
    canvas.style.height = `${Math.floor(vp.height / dpr)}px`
    canvas.className = 'pdf-page'
    box.appendChild(canvas)
    const ctx = canvas.getContext('2d')
    await page.render({ canvasContext: ctx, viewport: vp }).promise
  }
  if (pdf.numPages > total) {
    const note = document.createElement('div')
    note.className = 'pv-tip center'
    note.textContent = `文档较长，仅预览前 ${total} 页（共 ${pdf.numPages} 页），完整内容请下载查看。`
    box.appendChild(note)
  }
}

async function renderDocx(buf, seq) {
  const docx = await import('docx-preview')
  const box = docxBox.value
  if (!box || seq !== loadSeq) return
  box.innerHTML = ''
  await docx.renderAsync(buf, box, null, {
    className: 'docx',
    inWrapper: true,
    ignoreWidth: true,
    ignoreHeight: true,
    breakPages: true,
    renderHeaders: true,
    renderFooters: true,
  })
}

async function renderPptx(buf, seq) {
  const JSZip = (await import('jszip')).default
  const zip = await JSZip.loadAsync(buf)
  const slideFiles = Object.keys(zip.files)
    .filter((n) => /^ppt\/slides\/slide\d+\.xml$/.test(n))
    .sort((a, b) => Number(a.match(/slide(\d+)\.xml/)[1]) - Number(b.match(/slide(\d+)\.xml/)[1]))
  const out = []
  const parser = new DOMParser()
  for (const name of slideFiles) {
    if (seq !== loadSeq) return
    const xml = await zip.files[name].async('string')
    const doc = parser.parseFromString(xml, 'application/xml')
    const lines = []
    for (const p of Array.from(doc.getElementsByTagName('a:p'))) {
      const t = Array.from(p.getElementsByTagName('a:t')).map((n) => n.textContent || '').join('').trim()
      if (t) lines.push(t)
    }
    out.push({ lines })
  }
  slides.value = out
}

async function loadContent() {
  const f = file.value
  cleanupMedia()
  resetZoom()
  slides.value = []
  mediaError.value = false
  loadError.value = ''
  loading.value = false
  dirty.value = false
  savedFlash.value = false
  quality.value = 'original'
  transcoding.value = false
  text.value = ''
  originalText.value = ''
  editable.value = false
  const seq = ++loadSeq
  if (!f) return
  const k = kind.value
  if (k === 'video') {
    await nextTick()
    initVideo()
    return
  }
  if (['image', 'audio', 'other'].includes(k)) return

  loading.value = true
  try {
    if (k === 'text') {
      const key = cacheKey(f, 'text')
      let data = await cacheGet(key)
      if (seq !== loadSeq) return
      if (data && typeof data.text === 'string') {
        text.value = data.text
        editable.value = !!data.editable
      } else {
        data = await api(`/api/files/${f.id}/content`)
        if (seq !== loadSeq) return
        text.value = data.content || ''
        editable.value = !!data.editable
        if (previewCacheEnabled() && (data.size || 0) <= 400 * 1024) {
          cachePut(key, { kind: 'text', text: data.content || '', editable: editable.value, name: f.name, size: data.size || 0 })
        }
      }
      originalText.value = text.value
      return
    }
    // pdf / docx / pptx
    const key = cacheKey(f, k)
    let buf = null
    const cached = await cacheGet(key)
    if (seq !== loadSeq) return
    if (cached && cached.blob) {
      buf = await cached.blob.arrayBuffer()
    } else {
      const blob = await fetchPreviewBlob(f)
      if (seq !== loadSeq) return
      if (previewCacheEnabled() && blob.size <= 32 * 1024 * 1024) {
        cachePut(key, { kind: 'binary', blob, name: f.name, size: blob.size })
      }
      buf = await blob.arrayBuffer()
    }
    if (seq !== loadSeq) return
    await nextTick()
    if (k === 'pdf') await renderPdf(buf, seq)
    else if (k === 'docx') await renderDocx(buf, seq)
    else if (k === 'pptx') await renderPptx(buf, seq)
  } catch (e) {
    if (seq === loadSeq) loadError.value = e.message || '预览加载失败'
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

// ---------------- Video ----------------
function initVideo() {
  const v = videoEl.value
  if (!v) return
  quality.value = 'original'
  v.src = inlineUrl(file.value)
  v.load()
}

function waitMetadata(v) {
  return new Promise((resolve) => {
    const done = () => {
      v.removeEventListener('loadedmetadata', done)
      v.removeEventListener('error', done)
      resolve()
    }
    v.addEventListener('loadedmetadata', done)
    v.addEventListener('error', done)
  })
}

async function switchQuality(q) {
  const v = videoEl.value
  const f = file.value
  if (!v || !f || q === quality.value || transcoding.value) return
  if (q !== 'original' && !state.caps.hls) {
    toast('服务器未启用转码（缺少 ffmpeg），仅支持原画播放', 'err')
    return
  }
  const prevTime = v.currentTime || 0
  const wasPlaying = !v.paused && !v.ended
  const prevQuality = quality.value
  cleanupMedia()
  quality.value = q
  if (q === 'original') {
    v.src = inlineUrl(f)
    v.load()
    await waitMetadata(v)
    try {
      if (prevTime > 0) v.currentTime = prevTime
    } catch (e) {
      /* ignore */
    }
    if (wasPlaying) v.play().catch(() => {})
    return
  }
  transcoding.value = true
  try {
    const res = await http.post(`/api/files/${f.id}/hls`, { quality: q })
    if (quality.value !== q) return
    if (hls) {
      try {
        hls.destroy()
      } catch (e) {
        /* ignore */
      }
      hls = null
    }
    const Hls = (await import('hls.js')).default
    if (Hls.isSupported()) {
      hls = new Hls({ startPosition: prevTime > 0 ? prevTime : -1, maxBufferLength: 40, backBufferLength: 30 })
      hls.loadSource(res.playlist)
      hls.attachMedia(v)
      hls.on(Hls.Events.MANIFEST_PARSED, () => {
        if (prevTime > 0) {
          try {
            v.currentTime = prevTime
          } catch (e) {
            /* ignore */
          }
        }
        if (wasPlaying) v.play().catch(() => {})
      })
      hls.on(Hls.Events.ERROR, (_evt, data) => {
        if (data && data.fatal) {
          toast('转码流播放失败，已切回原画', 'err')
          switchQuality('original')
        }
      })
    } else if (v.canPlayType('application/vnd.apple.mpegurl')) {
      v.src = res.playlist
      v.load()
      await waitMetadata(v)
      if (prevTime > 0) {
        try {
          v.currentTime = prevTime
        } catch (e) {
          /* ignore */
        }
      }
      if (wasPlaying) v.play().catch(() => {})
    } else {
      throw new Error('当前浏览器不支持 HLS 播放')
    }
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '转码失败，已切回原画', 'err')
    if (quality.value === q) {
      quality.value = prevQuality
      if (q !== 'original') {
        // fall back to original
        quality.value = 'original'
        await nextTick()
        if (videoEl.value) {
          videoEl.value.src = inlineUrl(f)
          videoEl.value.load()
        }
      }
    }
  } finally {
    transcoding.value = false
  }
}

function onVideoError() {
  if (videoEl.value && quality.value === 'original' && !transcoding.value) {
    // Only surface an error if a source is actually set.
    if (videoEl.value.getAttribute('src')) {
      toast('视频加载失败：链接可能已失效，或加密空间已锁定', 'err')
      if (file.value && file.value.scope === 'vault' && !state.vault.unlocked) openVaultUnlock()
    }
  }
}

function close() {
  loadSeq++
  cleanupMedia()
  closePreview()
}

function onKey(e) {
  if (e.key === 'Escape' && state.preview) {
    // Don't close while a dialog is layered on top.
    if (!state.dialogs.vault && !state.shareFile && !state.dialogs.confirm.open && !state.dialogs.prompt.open) close()
    return
  }
  if (!state.preview) return
  if (state.dialogs.vault || state.shareFile || state.dialogs.confirm.open || state.dialogs.prompt.open) return
  const tag = (e.target && e.target.tagName) || ''
  if (tag === 'INPUT' || tag === 'TEXTAREA') return
  if (kind.value !== 'image' && kind.value !== 'video') return
  if (e.key === '+' || e.key === '=') {
    e.preventDefault()
    zoomStep(1)
  } else if (e.key === '-' || e.key === '_') {
    e.preventDefault()
    zoomStep(-1)
  } else if (e.key === '0') {
    e.preventDefault()
    resetZoom()
  }
}

watch(
  () => (state.preview ? state.preview.id : null),
  () => {
    loadContent()
  }
)
watch(
  () => !!(state.preview && kind.value === 'video'),
  (isVideo) => {
    if (isVideo) {
      const v = videoEl.value
      if (v) {
        v.addEventListener('waiting', () => (originalBuffering.value = true))
        v.addEventListener('playing', () => (originalBuffering.value = false))
        v.addEventListener('canplay', () => (originalBuffering.value = false))
      }
    }
  },
  { immediate: true }
)
watch(
  () => !!state.preview,
  (open) => {
    document.body.classList.toggle('modal-open', !!open)
  }
)

function onResize() {
  clampPan()
}

let unregisterBack = null
onMounted(() => {
  window.addEventListener('keydown', onKey)
  window.addEventListener('resize', onResize)
  loadContent()
  unregisterBack = registerBackHandler(() => {
    if (state.preview) {
      close()
      return true
    }
    return false
  }, 90)
})
onBeforeUnmount(() => {
  if (unregisterBack) unregisterBack()
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('resize', onResize)
  cleanupMedia()
  document.body.classList.remove('modal-open')
})
</script>
