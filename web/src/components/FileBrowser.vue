<template>
  <div
    ref="rootEl"
    class="fb"
    @dragenter.prevent="onDragEnter"
    @dragover.prevent="onDragOver"
    @dragleave="onDragLeave"
    @drop.prevent="onDrop"
  >
    <input ref="fileInput" type="file" multiple class="hidden-input" @change="onFilePicked" />

    <!-- Path / breadcrumb -->
    <div class="fb-path-row">
      <div v-if="!isTrash" class="breadcrumb">
        <template v-for="(c, i) in trail" :key="i">
          <ChevronRight v-if="i > 0" :size="14" class="crumb-sep" />
          <button
            class="crumb"
            :class="{ active: i === trail.length - 1, user: i === 0 }"
            :disabled="i === trail.length - 1"
            @click="goCrumb(i)"
          >
            <Home v-if="i === 0" :size="14" />
            <Lock v-else-if="scope === 'vault' && i === 1" :size="13" />
            <Folder v-else-if="i < trail.length - 1" :size="14" />
            <span>{{ c.name }}</span>
          </button>
        </template>
      </div>
      <div v-else class="trash-title">
        <span class="trash-title-ico"><Trash2 :size="17" /></span>
        <span>回收站</span>
        <span class="muted small">共 {{ entries.length }} 项 · 还原或永久删除会实时同步到服务器</span>
      </div>
      <button class="icon-btn" title="刷新（同步服务端磁盘变更）" :disabled="loading || syncing" @click="refreshFromDisk">
        <RefreshCw :size="16" :class="{ spin: loading || syncing }" />
      </button>
    </div>

    <!-- Search & filter -->
    <div class="fb-search-row">
      <div class="fb-search">
        <Search :size="15" />
        <input
          v-model.trim="search"
          type="search"
          class="fb-search-input"
          :placeholder="isTrash ? '搜索回收站文件名…' : '搜索当前目录文件名…'"
          aria-label="搜索文件"
          autocomplete="off"
          autocapitalize="off"
          spellcheck="false"
        />
        <button v-if="search" class="fb-search-clear" title="清空搜索" @click="search = ''"><X :size="14" /></button>
      </div>
      <div class="fb-filter-wrap">
        <button class="btn btn-soft sm filter-btn" :class="{ active: filterCount > 0 }" title="按文件格式筛选" @click="filterOpen = !filterOpen">
          <Filter :size="15" /><span>筛选</span><span v-if="filterCount" class="filter-badge">{{ filterCount }}</span>
        </button>
        <div v-if="filterOpen" class="filter-mask" @click="filterOpen = false"></div>
        <div v-if="filterOpen" class="filter-panel" @mousedown.stop>
          <div class="filter-section-title">文件类型</div>
          <div class="filter-chips">
            <button
              v-for="t in TYPE_OPTIONS"
              :key="t.value"
              type="button"
              class="filter-chip"
              :class="{ on: filter.type === t.value }"
              @click="filter.type = t.value"
            >{{ t.label }}</button>
          </div>
          <div class="filter-section-title">文件格式（可多选）</div>
          <div class="filter-chips">
            <button
              v-for="ext in EXT_OPTIONS"
              :key="ext"
              type="button"
              class="filter-chip"
              :class="{ on: filter.exts.includes(ext) }"
              @click="toggleExt(ext)"
            >{{ ext }}</button>
          </div>
          <div class="filter-foot">
            <button class="link-btn" :disabled="!filterCount" @click="clearFilter">清除筛选</button>
            <button class="btn btn-primary sm" @click="filterOpen = false">完成</button>
          </div>
        </div>
      </div>
    </div>

    <!-- Active filter summary -->
    <div v-if="filterCount || search" class="fb-filter-bar">
      <span class="muted small">共 {{ entries.length }} 项，匹配 <strong>{{ visibleEntries.length }}</strong> 项</span>
      <span v-if="filter.type !== 'all'" class="fb-filter-tag">{{ typeLabel(filter.type) }}<button title="移除" @click="filter.type = 'all'"><X :size="11" /></button></span>
      <span v-for="ext in filter.exts" :key="ext" class="fb-filter-tag">.{{ ext }}<button title="移除" @click="toggleExt(ext)"><X :size="11" /></button></span>
      <button class="link-btn" @click="resetSearchFilter">清除全部</button>
    </div>

    <!-- Toolbar -->
    <div class="fb-toolbar">
      <div class="tool-group">
        <div class="seg" role="group" aria-label="视图切换">
          <button :class="{ active: view === 'list' }" title="列表视图" @click="setView('list')"><List :size="16" /></button>
          <button :class="{ active: view === 'grid' }" title="网格视图" @click="setView('grid')"><LayoutGrid :size="16" /></button>
        </div>
        <div class="sort-box">
          <select v-model="sortKey" class="select" aria-label="排序方式">
            <option value="name">文件名</option>
            <option value="time">时间</option>
            <option value="size">大小</option>
          </select>
          <button class="icon-btn" :title="order === 'asc' ? '当前正序，点击切换为倒序' : '当前倒序，点击切换为正序'" @click="toggleOrder">
            <ArrowUpNarrowWide v-if="order === 'asc'" :size="16" />
            <ArrowDownWideNarrow v-else :size="16" />
          </button>
        </div>
      </div>

      <div class="tool-group tool-actions">
        <template v-if="!isTrash">
          <button class="btn btn-soft sm" title="新建文件夹（可自定义名称）" @click="newFolder"><FolderPlus :size="15" /><span>新建文件夹</span></button>
          <button class="btn btn-soft sm" title="新建空白文件（可自定义名称）" @click="newFile"><FilePlus :size="15" /><span>新建文件</span></button>
          <button class="btn btn-soft sm" title="上传文件" @click="pickFiles"><Upload :size="15" /><span>上传</span></button>
          <button v-if="scope === 'normal'" class="btn btn-soft sm" title="扫描本地目录：导入新文件并清理已在服务端删除的文件" :disabled="importing" @click="scanImport">
            <ScanSearch :size="15" :class="{ spin: importing }" /><span>扫描导入</span>
          </button>
          <button class="btn btn-soft sm" :disabled="!selected.size" title="移动所选项目到其他文件夹" @click="moveSelected"><FolderInput :size="15" /><span>移动</span></button>
          <button class="btn btn-soft sm" :disabled="!selected.size" title="复制所选项目到其他文件夹" @click="copySelected"><Copy :size="15" /><span>复制</span></button>
          <button class="btn btn-soft sm" :disabled="!selectedFileCount" title="下载所选文件" @click="downloadSelected"><Download :size="15" /><span>下载</span></button>
          <button v-if="scope === 'normal'" class="btn btn-soft sm" :disabled="!selected.size" title="隐藏所选项目到加密文件夹" @click="hideSelected"><EyeOff :size="15" /><span>隐藏</span></button>
          <button v-if="scope === 'vault'" class="btn btn-soft sm" :disabled="!selected.size" title="解除隐藏所选项目并移回我的文件" @click="unhideSelected"><LockOpen :size="15" /><span>解除隐藏</span></button>
          <button class="btn btn-soft sm danger-soft" :disabled="!selected.size" @click="trashSelected"><Trash2 :size="15" /><span>删除</span></button>
          <button class="btn btn-soft sm danger-soft" :disabled="!selected.size" @click="permDeleteSelected"><Trash :size="15" /><span>永久删除</span></button>
        </template>
        <template v-else>
          <button class="btn btn-soft sm" :disabled="!selected.size" @click="restoreSelected"><RotateCcw :size="15" /><span>还原</span></button>
          <button class="btn btn-soft sm danger-soft" :disabled="!selected.size" @click="permDeleteSelected"><Trash :size="15" /><span>永久删除</span></button>
        </template>
      </div>
    </div>

    <!-- Selection bar -->
    <Transition name="fade">
      <div v-if="selected.size" class="fb-selbar">
        <span class="sel-count"><CheckSquare :size="15" /> 已选 <strong>{{ selected.size }}</strong> 项</span>
        <button class="link-btn" @click="toggleSelectAll">{{ allSelected ? '取消全选' : '全选' }}</button>
        <button class="link-btn" @click="clearSelection">取消选择</button>
        <span class="spacer"></span>
        <span class="muted small hide-sm">右键或长按项目可重命名、移动、复制、分享、隐藏</span>
      </div>
    </Transition>

    <!-- Content -->
    <div v-if="loading && !entries.length" class="fb-state">
      <LoaderCircle class="spin" :size="24" />
      <p>正在读取文件列表…</p>
    </div>
    <div v-else-if="loadError" class="fb-state">
      <CloudOff :size="34" />
      <p>{{ loadError }}</p>
      <button class="btn btn-soft sm" @click="reload(false)">重新加载</button>
    </div>
    <div v-else-if="!entries.length" class="fb-state empty">
      <div class="empty-orb">
        <component :is="isTrash ? Trash2 : FolderOpen" :size="34" />
      </div>
      <template v-if="isTrash">
        <h4>回收站是空的</h4>
        <p>删除的文件会先来到这里，之后仍可还原。</p>
      </template>
      <template v-else>
        <h4>{{ scope === 'vault' ? '加密文件夹是空的' : '这里还没有文件' }}</h4>
        <p v-if="scope === 'vault'">文件将会被AES-256加密，服务端不可见</p>
        <p v-else>把文件拖到此处，或点击「上传」开始。</p>
        <div class="empty-actions">
          <button class="btn btn-primary btn-sm" @click="pickFiles"><Upload :size="15" /> 上传文件</button>
          <button class="btn btn-ghost btn-sm" @click="newFolder"><FolderPlus :size="15" /> 新建文件夹</button>
        </div>
      </template>
    </div>
    <div v-else-if="!visibleEntries.length" class="fb-state empty">
      <div class="empty-orb"><Search :size="30" /></div>
      <h4>没有匹配的文件</h4>
      <p>{{ search ? `当前目录中没有名称包含「${search}」的文件` : '当前筛选条件下没有文件' }}</p>
      <div class="empty-actions">
        <button class="btn btn-soft btn-sm" @click="resetSearchFilter">清除搜索与筛选</button>
      </div>
    </div>

    <!-- List view -->
    <div v-else-if="view === 'list'" class="fb-list">
      <div class="fb-list-head">
        <label class="check-wrap head-check" title="全选">
          <input type="checkbox" :checked="allSelected" @change="toggleSelectAll" />
          <span class="custom-check"><Check :size="12" /></span>
        </label>
        <div class="cell-name">名称</div>
        <div class="cell-time">{{ isTrash ? '删除时间' : '修改时间' }}</div>
        <div class="cell-size">大小</div>
        <div class="cell-more"></div>
      </div>
      <div
        v-for="f in visibleEntries"
        :key="f.id"
        class="fb-row"
        :class="{ selected: selected.has(f.id) }"
        @click="onRowClick($event, f)"
        @contextmenu.prevent="openContext($event, f)"
        @pointerdown="onPointerDown($event, f)"
        @pointerup="cancelLongPress"
        @pointermove="onPointerMove"
        @pointercancel="cancelLongPress"
      >
        <label class="check-wrap" @click.stop>
          <input type="checkbox" :checked="selected.has(f.id)" @change="toggleSelect(f.id)" />
          <span class="custom-check"><Check :size="12" /></span>
        </label>
        <div class="cell-name">
          <FileThumb :file="f" size="sm" />
          <div class="name-block">
            <div class="file-name" :title="f.name">{{ f.name }}</div>
            <div class="file-sub-mobile">
              {{ formatShortDate(effectiveTime(f)) }} · {{ f.is_dir ? '文件夹' : formatBytes(f.size) }}
              <span v-if="f.scope === 'vault'" class="mini-vault"><Lock :size="10" /> 加密</span>
            </div>
          </div>
          <span v-if="f.scope === 'vault' && isTrash" class="mini-vault"><Lock :size="10" /> 加密</span>
          <span v-if="f.is_dir" class="mini-tag">文件夹</span>
          <span
            v-if="f.is_dir && f.has_access_password"
            class="mini-vault"
            :title="f.locked ? '已设置访问密码，进入需要输入密码' : '已设置访问密码（当前已解锁）'"
          ><Lock :size="10" /> {{ f.locked ? '访问密码' : '已解锁' }}</span>
        </div>
        <div class="cell-time">{{ formatDate(effectiveTime(f)) }}</div>
        <div class="cell-size">{{ f.is_dir ? '—' : formatBytes(f.size) }}</div>
        <button class="icon-btn row-more" title="更多操作" @click.stop="openMenuFromButton($event, f)"><MoreHorizontal :size="17" /></button>
      </div>
    </div>

    <!-- Grid view -->
    <div v-else class="fb-grid">
      <div
        v-for="f in visibleEntries"
        :key="f.id"
        class="fb-card"
        :class="{ selected: selected.has(f.id) }"
        @click="onRowClick($event, f)"
        @contextmenu.prevent="openContext($event, f)"
        @pointerdown="onPointerDown($event, f)"
        @pointerup="cancelLongPress"
        @pointermove="onPointerMove"
        @pointercancel="cancelLongPress"
      >
        <label class="check-wrap card-check" @click.stop>
          <input type="checkbox" :checked="selected.has(f.id)" @change="toggleSelect(f.id)" />
          <span class="custom-check"><Check :size="12" /></span>
        </label>
        <button class="icon-btn card-more" title="更多操作" @click.stop="openMenuFromButton($event, f)"><MoreHorizontal :size="16" /></button>
        <div class="card-thumb" :class="{ dir: f.is_dir }">
          <FileThumb :file="f" size="cover" grid />
          <span v-if="f.scope === 'vault'" class="card-vault"><Lock :size="11" /></span>
          <span
            v-else-if="f.is_dir && f.has_access_password"
            class="card-vault"
            :title="f.locked ? '已设置访问密码' : '访问密码已解锁'"
          ><Lock :size="11" /></span>
        </div>
        <div class="card-name" :title="f.name">{{ f.name }}</div>
        <div class="card-meta">{{ formatShortDate(effectiveTime(f)) }} · {{ f.is_dir ? '文件夹' : formatBytes(f.size) }}</div>
      </div>
    </div>

    <!-- Incremental loading footer -->
    <div v-if="!loading && !loadError && entries.length" class="fb-loadmore">
      <button v-if="hasMore" class="btn btn-soft sm" :disabled="loadingMore" @click="loadMore">
        <LoaderCircle v-if="loadingMore" class="spin" :size="15" />
        <span>{{ loadingMore ? '正在加载更多…' : `加载更多（已加载 ${entries.length} / ${totalCount} 项）` }}</span>
      </button>
      <span v-else-if="totalCount > PAGE_SIZE" class="muted small">已加载全部 {{ totalCount }} 项</span>
    </div>

    <!-- Drag & drop overlay -->
    <Transition name="fade">
      <div v-if="dragOver && !isTrash" class="drop-overlay">
        <div class="drop-inner">
          <div class="drop-ico"><UploadCloud :size="40" /></div>
          <h3>松开以上传{{ scope === 'vault' ? '到加密文件夹' : '到当前文件夹' }}</h3>
          <p>大文件自动分块（单文件 4 并发，多文件并行上传）· 断点续传 · 秒传校验</p>
        </div>
      </div>
    </Transition>

    <ContextMenu :open="menu.open" :x="menu.x" :y="menu.y" :items="menu.items" :title="menu.title" @close="menu.open = false" />
    <FolderPicker
      :open="picker.open"
      :scope="scope"
      :title="picker.action === 'move' ? '移动到…' : '复制到…'"
      :confirm-text="picker.action === 'move' ? '移动到此处' : '复制到此处'"
      :exclude-id="picker.files.length === 1 && picker.files[0].is_dir ? picker.files[0].id : 0"
      :hint="pickerHint"
      @close="picker.open = false"
      @select="handlePick"
    />
  </div>
</template>

<script>
/* Per-mode browsing memory (folder + scroll offset), survives route switches. */
const browseMemory = new Map()
</script>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import {
  ChevronRight, Home, Lock, LockOpen, Folder, FolderOpen, Trash2, Trash, RefreshCw, List, LayoutGrid,
  ArrowUpNarrowWide, ArrowDownWideNarrow, FolderPlus, FilePlus, Upload, Download, RotateCcw, CheckSquare,
  LoaderCircle, CloudOff, Check, MoreHorizontal, UploadCloud, FolderInput, Copy, Pencil, Share2, Eye, EyeOff, ScanSearch,
  Search, Filter, X, KeyRound,
} from 'lucide-vue-next'
import { api, http } from '../api'
import {
  state, addUploads, downloadFiles, openPreview, openShare, toast, askConfirm, askPrompt, openVaultUnlock, handleVaultError,
} from '../store'
import { formatBytes, formatDate, formatShortDate, downloadUrl, mimeOfExt, extOf, fileKind } from '../utils'
import { registerBackHandler } from '../back'
import FileThumb from './FileThumb.vue'
import FolderPicker from './FolderPicker.vue'
import ContextMenu from './ContextMenu.vue'

const props = defineProps({
  mode: { type: String, default: 'normal' }, // normal | vault | trash
})
const isTrash = computed(() => props.mode === 'trash')
const scope = computed(() => (props.mode === 'vault' ? 'vault' : 'normal'))

const entries = ref([])
const PAGE_SIZE = 100
const totalCount = ref(0)
const hasMore = ref(false)
const loadingMore = ref(false)
const folderId = ref(null)
const trail = ref([])
const loading = ref(false)
const syncing = ref(false)
const importing = ref(false)
const loaded = ref(false)
const loadError = ref('')
const selected = reactive(new Set())
const view = ref(localStorage.getItem('ff_view') === 'grid' ? 'grid' : 'list')
const sortKey = ref(['name', 'time', 'size'].includes(localStorage.getItem('ff_sort')) ? localStorage.getItem('ff_sort') : 'name')
const order = ref(localStorage.getItem('ff_order') === 'desc' ? 'desc' : 'asc')
const fileInput = ref(null)
const dragOver = ref(false)
const picker = reactive({ open: false, file: null, files: [], action: 'move' })
const menu = reactive({ open: false, x: 0, y: 0, items: [], title: '' })
const rootEl = ref(null)
let pendingScroll = null

let dragDepth = 0
let loadSeq = 0
let suppressClickUntil = 0

function scrollContainer() {
  return rootEl.value ? rootEl.value.closest('.page-scroll') : null
}
function resetPageScroll() {
  const el = scrollContainer()
  if (el) el.scrollTop = 0
}
async function applyPendingScroll() {
  if (pendingScroll == null) return
  const top = pendingScroll
  pendingScroll = null
  await nextTick()
  const el = scrollContainer()
  if (el) el.scrollTop = top
}
function rememberBrowse() {
  const el = scrollContainer()
  const prev = browseMemory.get(props.mode)
  const ok = loaded.value && el
  browseMemory.set(props.mode, {
    folderId: folderId.value,
    trail: trail.value.map((c) => ({ ...c })),
    scrollTop: ok ? el.scrollTop : (prev ? prev.scrollTop || 0 : 0),
  })
}

const rootTrail = () => [
  { id: null, name: state.user?.username || '' },
  { id: null, name: scope.value === 'vault' ? '加密文件' : '我的文件' },
]

function effectiveTime(f) {
  return isTrash.value ? f.trashed_at || f.updated_at : f.updated_at
}

const sortedEntries = computed(() => {
  const arr = [...entries.value]
  const dir = order.value === 'desc' ? -1 : 1
  arr.sort((a, b) => {
    if (!isTrash.value && a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1
    let cmp = 0
    if (sortKey.value === 'time') cmp = effectiveTime(a) - effectiveTime(b)
    else if (sortKey.value === 'size') cmp = (a.size || 0) - (b.size || 0)
    else cmp = String(a.name).localeCompare(String(b.name), 'zh-CN', { numeric: true, sensitivity: 'base' })
    if (cmp === 0) cmp = a.id - b.id
    return cmp * dir
  })
  return arr
})

// ---------- Search & filter ----------
const search = ref('')
const filterOpen = ref(false)
const filter = reactive({ type: 'all', exts: [] })
const TYPE_OPTIONS = [
  { value: 'all', label: '全部' },
  { value: 'dir', label: '文件夹' },
  { value: 'image', label: '图片' },
  { value: 'video', label: '视频' },
  { value: 'audio', label: '音频' },
  { value: 'doc', label: '文档' },
  { value: 'archive', label: '压缩包' },
  { value: 'text', label: '代码 / 文本' },
  { value: 'other', label: '其他' },
]
const EXT_OPTIONS = [
  'jpg', 'png', 'gif', 'webp', 'mp4', 'mov', 'mkv', 'mp3', 'wav', 'flac',
  'pdf', 'docx', 'xlsx', 'pptx', 'txt', 'md', 'py', 'js', 'ts', 'json', 'html', 'css', 'zip', 'rar', '7z', 'apk', 'exe',
]
const ARCHIVE_EXT = new Set(['zip', 'rar', '7z', 'tar', 'gz', 'bz2', 'xz', 'iso'])
const DOC_EXT = new Set(['pdf', 'doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'rtf', 'odt', 'ods', 'odp', 'epub'])

function typeLabel(v) {
  const t = TYPE_OPTIONS.find((x) => x.value === v)
  return t ? t.label : v
}

function matchType(f) {
  const t = filter.type
  if (t === 'all') return true
  if (t === 'dir') return !!f.is_dir
  if (f.is_dir) return false
  const ext = extOf(f.name)
  const kind = fileKind(f)
  if (t === 'doc') return DOC_EXT.has(ext) || ['pdf', 'docx', 'pptx'].includes(kind)
  if (t === 'archive') return ARCHIVE_EXT.has(ext)
  if (t === 'text') return kind === 'text'
  if (t === 'other') return kind === 'other' && !ARCHIVE_EXT.has(ext)
  return kind === t
}

function matchFilter(f) {
  if (!matchType(f)) return false
  if (filter.exts.length) {
    if (f.is_dir) return false
    return filter.exts.includes(extOf(f.name))
  }
  return true
}

const visibleEntries = computed(() => {
  const q = search.value.trim().toLowerCase()
  return sortedEntries.value.filter((f) => {
    if (q && !String(f.name || '').toLowerCase().includes(q)) return false
    return matchFilter(f)
  })
})

const filterCount = computed(() => (filter.type !== 'all' ? 1 : 0) + filter.exts.length)

function toggleExt(ext) {
  const i = filter.exts.indexOf(ext)
  if (i >= 0) filter.exts.splice(i, 1)
  else filter.exts.push(ext)
}

function clearFilter() {
  filter.type = 'all'
  filter.exts = []
}

function resetSearchFilter() {
  search.value = ''
  clearFilter()
}

const allSelected = computed(() => visibleEntries.value.length > 0 && visibleEntries.value.every((f) => selected.has(f.id)))
const selectedFileCount = computed(() => visibleEntries.value.filter((f) => selected.has(f.id) && !f.is_dir).length)

function setView(v) {
  view.value = v
  localStorage.setItem('ff_view', v)
}
function toggleOrder() {
  order.value = order.value === 'asc' ? 'desc' : 'asc'
  localStorage.setItem('ff_order', order.value)
}
watch(sortKey, (v) => localStorage.setItem('ff_sort', v))

function clearSelection() {
  selected.clear()
}
function toggleSelect(id) {
  if (selected.has(id)) selected.delete(id)
  else selected.add(id)
}
function toggleSelectAll() {
  if (allSelected.value) visibleEntries.value.forEach((f) => selected.delete(f.id))
  else visibleEntries.value.forEach((f) => selected.add(f.id))
}

async function fetchPage(parentId, offset) {
  if (isTrash.value) return api(`/api/files?scope=normal&trashed=1&limit=${PAGE_SIZE}&offset=${offset}`)
  const q = parentId ? `&parent_id=${parentId}` : ''
  return api(`/api/files?scope=${scope.value}${q}&limit=${PAGE_SIZE}&offset=${offset}`)
}

async function load(parentId = null, keepSelection = false) {
  const seq = ++loadSeq
  if (scope.value === 'vault' && !isTrash.value && !state.vault.unlocked) {
    entries.value = []
    loaded.value = false
    loading.value = false
    totalCount.value = 0
    hasMore.value = false
    return
  }
  loading.value = true
  loadingMore.value = false
  loadError.value = ''
  try {
    const r = await fetchPage(parentId, 0)
    if (seq !== loadSeq) return
    entries.value = r.items || []
    totalCount.value = typeof r.total === 'number' ? r.total : entries.value.length
    hasMore.value = !!r.has_more
    if (!isTrash.value) folderId.value = parentId ?? null
    if (!keepSelection) selected.clear()
    else {
      const ids = new Set(entries.value.map((e) => e.id))
      for (const id of Array.from(selected)) if (!ids.has(id)) selected.delete(id)
    }
    loaded.value = true
    if (isTrash.value) {
      trail.value = [{ id: null, name: '回收站' }]
    } else if (parentId) {
      try {
        const p = await api(`/api/files/${parentId}/path`)
        if (seq !== loadSeq) return
        trail.value = [{ id: null, name: state.user?.username || '' }].concat((p.items || []).map((c) => ({ id: c.id ?? null, name: c.name })))
      } catch (e) {
        trail.value = rootTrail()
      }
    } else {
      trail.value = rootTrail()
    }
  } catch (e) {
    if (seq !== loadSeq) return
    if (handleVaultError(e)) {
      entries.value = []
      loaded.value = false
    } else if (e && e.status === 404 && parentId) {
      // Current folder no longer exists (e.g. removed directly on the server).
      toast('当前文件夹已在服务端被删除，已返回根目录', 'err')
      await load(null, false)
    } else if (e && e.status === 403 && e.code === 'folder_locked') {
      // Folder (or an ancestor) requires an access password.
      entries.value = []
      totalCount.value = 0
      hasMore.value = false
      loaded.value = false
      const fid = (e.data && e.data.folder_id) || parentId
      const fname = (e.data && e.data.folder_name) || ''
      promptUnlockFolder({ id: fid, name: fname }).then((ok) => {
        if (ok) load(parentId, keepSelection)
      })
    } else {
      loadError.value = e.message || '加载失败'
    }
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

async function loadMore() {
  if (loading.value || loadingMore.value || !hasMore.value) return
  const seq = loadSeq
  loadingMore.value = true
  try {
    const r = await fetchPage(isTrash.value ? null : folderId.value, entries.value.length)
    if (seq !== loadSeq) return
    const seen = new Set(entries.value.map((e) => e.id))
    const next = (r.items || []).filter((e) => !seen.has(e.id))
    entries.value = entries.value.concat(next)
    totalCount.value = typeof r.total === 'number' ? r.total : entries.value.length
    hasMore.value = !!r.has_more && next.length > 0
  } catch (e) {
    if (seq !== loadSeq) return
    if (!handleVaultError(e) && !(e && e.status === 403 && e.code === 'folder_locked')) toast(e.message || '加载更多失败', 'err')
  } finally {
    if (seq === loadSeq) loadingMore.value = false
  }
}

function onPageScroll(e) {
  if (!hasMore.value || loadingMore.value || loading.value) return
  const el = e.target
  if (el && el.scrollTop + el.clientHeight >= el.scrollHeight - 320) loadMore()
}

function reload(keepSelection = true) {
  return load(isTrash.value ? null : folderId.value, keepSelection)
}

// Refresh also reconciles with the server's storage directory so files or
// folders deleted directly on the server disappear from the list.
async function refreshFromDisk() {
  if (syncing.value || loading.value) return
  if (scope.value === 'normal' && !isTrash.value) {
    syncing.value = true
    try {
      const r = await http.post('/api/system/reconcile', {})
      if (r && r.removed) {
        toast(`已同步服务端变更，清理 ${r.removed} 个已删除项目`)
        state.refreshSharesTick++
      }
    } catch (e) {
      // ignore sync errors and still refresh the listing
    } finally {
      syncing.value = false
    }
  }
  await reload(false)
}

async function promptUnlockFolder(f) {
  let hint = ''
  while (true) {
    const pw = await askPrompt({
      title: '访问密码',
      label: (hint ? hint + ' — ' : '') + `请输入文件夹「${f.name || ''}」的访问密码`,
      placeholder: '请输入访问密码',
      confirmText: '解锁',
      password: true,
      maxlength: 72,
    })
    if (pw == null) return false
    try {
      await http.post(`/api/files/${f.id}/access-password/unlock`, { password: pw })
      toast(`已解锁文件夹「${f.name || ''}」`)
      return true
    } catch (e) {
      if (e && e.code === 'bad_access_password') {
        hint = '访问密码错误，请重试'
        continue
      }
      if (e && e.code === 'not_dir') {
        toast('该文件夹不存在或不是文件夹', 'err')
        return false
      }
      if (!handleVaultError(e)) toast(e.message || '解锁失败', 'err')
      return false
    }
  }
}

async function setFolderPassword(f) {
  const editing = !!f.has_access_password
  const pw = await askPrompt({
    title: editing ? '修改访问密码' : '添加访问密码',
    label: editing ? `为文件夹「${f.name}」设置新的访问密码` : `为文件夹「${f.name}」设置访问密码`,
    placeholder: '请输入访问密码（最长 72 字节）',
    confirmText: editing ? '保存' : '添加',
    password: true,
    maxlength: 72,
  })
  if (pw == null) return
  if (!pw.trim()) {
    toast('访问密码不能为空', 'err')
    return
  }
  try {
    await http.post(`/api/files/${f.id}/access-password`, { password: pw })
    toast(editing ? `已修改「${f.name}」的访问密码` : `已为「${f.name}」添加访问密码`)
    await load(folderId.value, true)
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '设置访问密码失败', 'err')
  }
}

async function clearFolderPassword(f) {
  const ok = await askConfirm({
    title: '移除访问密码',
    message: `移除后进入「${f.name}」不再需要输入密码，文件夹内的文件保持原样（不会被加密或移动）。确定移除吗？`,
    confirmText: '移除',
    danger: true,
  })
  if (!ok) return
  try {
    await http.del(`/api/files/${f.id}/access-password`)
    toast(`已移除「${f.name}」的访问密码`)
    await load(folderId.value, true)
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '移除访问密码失败', 'err')
  }
}

function enterFolder(f) {
  search.value = ''
  filterOpen.value = false
  resetPageScroll()
  pendingScroll = null
  if (f && f.is_dir && f.has_access_password && f.locked) {
    promptUnlockFolder(f).then((ok) => {
      if (ok) load(f.id)
    })
    return
  }
  load(f.id)
}
function goCrumb(i) {
  if (i >= trail.value.length - 1) return
  const c = trail.value[i]
  search.value = ''
  filterOpen.value = false
  resetPageScroll()
  pendingScroll = null
  load(c.id ?? null)
}

// ---------- Open / preview / download ----------
function openFile(f) {
  if (f.is_dir) {
    enterFolder(f)
    return
  }
  if (f.scope === 'vault' && !state.vault.unlocked) {
    openVaultUnlock(() => {
      if (isTrash.value) reload(true)
      else openPreview(f)
    })
    return
  }
  openPreview(f)
}

function onRowClick(e, f) {
  if (Date.now() < suppressClickUntil) return
  openFile(f)
}

// ---------- Upload ----------
function pickFiles() {
  if (scope.value === 'vault' && !state.vault.unlocked) {
    openVaultUnlock()
    return
  }
  if (fileInput.value) fileInput.value.click()
}
async function scanImport() {
  if (importing.value) return
  importing.value = true
  try {
    const r = await http.post('/api/system/import', {})
    if (r && (r.imported_files || r.imported_dirs || r.removed_files || r.removed_dirs)) {
      toast(r.message || '扫描导入完成')
      state.refreshSharesTick++
      await load(folderId.value, true)
    } else {
      toast('没有发现需要导入或清理的本地文件')
    }
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '扫描导入失败', 'err')
  } finally {
    importing.value = false
  }
}
function onFilePicked(e) {
  const files = e.target.files
  if (files && files.length) addUploads(files, folderId.value, scope.value)
  e.target.value = ''
}
function onDragEnter(e) {
  if (isTrash.value) return
  if (!e.dataTransfer || !Array.from(e.dataTransfer.types || []).includes('Files')) return
  dragDepth++
  dragOver.value = true
}
function onDragOver(e) {
  if (isTrash.value) return
  if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy'
}
function onDragLeave(e) {
  if (isTrash.value) return
  dragDepth = Math.max(0, dragDepth - 1)
  if (dragDepth === 0) dragOver.value = false
}
function onDrop(e) {
  dragDepth = 0
  dragOver.value = false
  if (isTrash.value) return
  const files = e.dataTransfer && e.dataTransfer.files
  if (files && files.length) addUploads(files, folderId.value, scope.value)
}

// ---------- Toolbar actions ----------
async function newFolder() {
  const name = await askPrompt({
    title: '新建文件夹',
    label: '文件夹名称',
    value: '新建文件夹',
    placeholder: '输入文件夹名称',
    confirmText: '创建',
  })
  if (!name) return
  try {
    await http.post('/api/folders', { name, parent_id: folderId.value, scope: scope.value })
    toast(`文件夹「${name}」已创建`)
    await load(folderId.value, true)
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '创建文件夹失败', 'err')
  }
}

const EMPTY_SHA256 = 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'
async function createEmptyFile(name) {
  const parentId = folderId.value
  const base = { hash: EMPTY_SHA256, size: 0, name, parent_id: parentId, scope: scope.value }
  const hit = await http.post('/api/upload/check', base)
  if (hit && hit.hit && hit.file) return hit.file
  const init = await http.post('/api/upload/init', base)
  try {
    const done = await http.post(`/api/upload/${init.session_id}/complete`, { hash: EMPTY_SHA256, name, parent_id: parentId })
    return done.file || null
  } catch (e) {
    try {
      await http.del(`/api/upload/${init.session_id}`)
    } catch (err) {
      /* ignore cleanup failure */
    }
    throw e
  }
}
async function newFile() {
  if (scope.value === 'vault' && !state.vault.unlocked) {
    openVaultUnlock()
    return
  }
  const name = await askPrompt({
    title: '新建文件',
    label: '文件名称',
    value: '新建文件.txt',
    placeholder: '输入文件名（含扩展名，如 笔记.txt）',
    confirmText: '创建',
  })
  if (!name) return
  try {
    const f = await createEmptyFile(name)
    toast(`已新建文件「${(f && f.name) || name}」`)
    state.refreshSharesTick++
    await load(folderId.value, true)
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '新建文件失败', 'err')
  }
}

function downloadSelected() {
  const files = entries.value.filter((f) => selected.has(f.id) && !f.is_dir)
  if (!files.length) {
    toast('请先选择要下载的文件', 'err')
    return
  }
  downloadFiles(files)
}

async function trashSelected() {
  const list = entries.value.filter((f) => selected.has(f.id))
  if (!list.length) return
  let ok = 0
  for (const f of list) {
    try {
      await http.post(`/api/files/${f.id}/trash`, {})
      ok++
    } catch (e) {
      if (handleVaultError(e)) break
      toast(`「${f.name}」移入回收站失败：${e.message}`, 'err')
    }
  }
  if (ok) toast(`已将 ${ok} 项移入回收站`)
  selected.clear()
  await load(folderId.value, true)
}

async function permDeleteSelected() {
  const list = entries.value.filter((f) => selected.has(f.id))
  if (!list.length) return
  const ok = await askConfirm({
    title: '永久删除',
    message: `将永久删除所选的 ${list.length} 项，服务器上的文件会同步物理删除，无法恢复（不会经过回收站）。确定继续吗？`,
    confirmText: '永久删除',
    danger: true,
  })
  if (!ok) return
  let done = 0
  for (const f of list) {
    try {
      await http.del(`/api/files/${f.id}/permanent`)
      done++
    } catch (e) {
      if (handleVaultError(e)) break
      toast(`「${f.name}」删除失败：${e.message}`, 'err')
    }
  }
  if (done) toast(`已永久删除 ${done} 项`)
  selected.clear()
  state.refreshSharesTick++
  await load(isTrash.value ? null : folderId.value, true)
}

async function restoreSelected() {
  const list = entries.value.filter((f) => selected.has(f.id))
  if (!list.length) return
  let done = 0
  for (const f of list) {
    try {
      await http.post(`/api/trash/${f.id}/restore`, {})
      done++
    } catch (e) {
      if (handleVaultError(e)) break
      toast(`「${f.name}」还原失败：${e.message}`, 'err')
    }
  }
  if (done) toast(`已还原 ${done} 项到原位置`)
  selected.clear()
  await load(null, true)
}

// ---------- Context menu ----------
function nativeShareAvailable() {
  const native = window.FireflyNative
  return !!(native && typeof native.shareFile === 'function')
}

function shareToApps(f) {
  const native = window.FireflyNative
  if (!native || typeof native.shareFile !== 'function') {
    toast('当前环境不支持系统分享', 'err')
    return
  }
  const abs = new URL(downloadUrl(f, true), window.location.origin).href
  try {
    native.shareFile(abs, f.name, mimeOfExt(f.name))
    toast(`正在准备分享：${f.name}`)
  } catch (e) {
    toast(`无法分享：${f.name}`, 'err')
  }
}

function buildItems(f) {
  const items = []
  const vaultLocked = f.scope === 'vault' && !state.vault.unlocked
  if (isTrash.value) {
    if (!f.is_dir) items.push({ label: '预览', icon: Eye, disabled: vaultLocked, action: () => openFile(f) })
    items.push({ label: '还原', icon: RotateCcw, disabled: vaultLocked, action: () => restoreSingle(f) })
    items.push({ separator: true })
    items.push({ label: '永久删除', icon: Trash, danger: true, disabled: vaultLocked, action: () => permDeleteSingle(f) })
    return items
  }
  if (f.is_dir) items.push({ label: '打开', icon: FolderOpen, action: () => enterFolder(f) })
  else items.push({ label: '打开 / 预览', icon: Eye, action: () => openFile(f) })
  items.push({ label: '下载到设备', icon: Download, disabled: f.is_dir || vaultLocked, action: () => downloadFiles([f]) })
  if (!f.is_dir && f.scope === 'normal' && nativeShareAvailable()) {
    items.push({ label: '发送到其他应用', icon: Share2, action: () => shareToApps(f) })
  }
  items.push({ label: '重命名', icon: Pencil, disabled: vaultLocked, action: () => renameItem(f) })
  items.push({ label: '移动到…', icon: FolderInput, disabled: vaultLocked, action: () => openPicker(f, 'move') })
  items.push({ label: '复制到…', icon: Copy, disabled: vaultLocked, action: () => openPicker(f, 'copy') })
  if (!f.is_dir && f.scope === 'normal') items.push({ label: '分享链接', icon: Share2, action: () => openShare(f) })
  if (f.scope === 'normal') items.push({ label: '隐藏', icon: EyeOff, action: () => hideItem(f) })
  if (f.scope === 'vault') items.push({ label: '解除隐藏', icon: LockOpen, disabled: vaultLocked, action: () => unhideItem(f) })
  if (f.is_dir && !vaultLocked) {
    if (f.has_access_password) {
      items.push({ label: '修改访问密码', icon: KeyRound, action: () => setFolderPassword(f) })
      items.push({ label: '移除访问密码', icon: LockOpen, action: () => clearFolderPassword(f) })
    } else {
      items.push({ label: '添加访问密码', icon: KeyRound, action: () => setFolderPassword(f) })
    }
  }
  items.push({ separator: true })
  items.push({ label: '移入回收站', icon: Trash2, danger: true, disabled: vaultLocked, action: () => trashSingle(f) })
  items.push({ label: '永久删除', icon: Trash, danger: true, disabled: vaultLocked, action: () => permDeleteSingle(f) })
  return items
}

function openMenu(x, y, f) {
  menu.items = buildItems(f)
  menu.title = f.name
  menu.x = x
  menu.y = y
  menu.open = true
}
function openContext(e, f) {
  openMenu(e.clientX, e.clientY, f)
}
function openMenuFromButton(e, f) {
  const r = e.currentTarget.getBoundingClientRect()
  openMenu(r.right - 216, r.bottom + 6, f)
}

async function renameItem(f) {
  const name = await askPrompt({ title: '重命名', label: '新名称', value: f.name, confirmText: '保存' })
  if (!name || name === f.name) return
  try {
    await http.patch(`/api/files/${f.id}`, { name })
    toast('重命名成功')
    await load(folderId.value, true)
  } catch (e) {
    if (handleVaultError(e)) return
    if (e.code === 'name_conflict') toast('当前文件夹中已存在同名文件，请换一个名称', 'err')
    else toast(e.message || '重命名失败', 'err')
  }
}

function openPicker(f, action) {
  picker.file = f
  picker.files = [f]
  picker.action = action
  picker.open = true
}

function openPickerForSelection(action) {
  if (!selected.size) return
  const list = visibleEntries.value.filter((f) => selected.has(f.id))
  if (!list.length) return
  picker.file = null
  picker.files = list
  picker.action = action
  picker.open = true
}

function moveSelected() {
  openPickerForSelection('move')
}
function copySelected() {
  openPickerForSelection('copy')
}

const pickerHint = computed(() => {
  if (picker.files.length > 1) {
    return picker.action === 'move' ? `将把所选的 ${picker.files.length} 个项目移动到此处（同名项目会跳过）` : `将把所选的 ${picker.files.length} 个项目复制到此处`
  }
  const f = picker.files[0]
  if (f && f.is_dir) {
    return picker.action === 'move' ? '不能把文件夹移动到它自己或子文件夹中' : '不能把文件夹复制到它自己或子文件夹中'
  }
  return ''
})

async function handlePick(parentId) {
  const list = picker.files.slice()
  const action = picker.action
  if (!list.length) return
  let done = 0
  let lastErr = null
  for (const f of list) {
    try {
      if (action === 'move') await http.post(`/api/files/${f.id}/move`, { parent_id: parentId })
      else await http.post(`/api/files/${f.id}/copy`, { parent_id: parentId })
      done++
    } catch (e) {
      if (handleVaultError(e)) return
      lastErr = e
    }
  }
  if (done) {
    if (list.length === 1) {
      toast(action === 'move' ? `已移动「${list[0].name}」` : `已复制「${list[0].name}」`)
    } else {
      toast(action === 'move' ? `已移动 ${done} 项` : `已复制 ${done} 项`)
    }
  }
  if (lastErr) {
    const msg = lastErr.code === 'name_conflict' ? '目标文件夹中已有同名项目，请先重命名或选择其他位置' : (lastErr.message || '操作失败')
    if (!done) toast(msg, 'err')
    else toast(`有 ${list.length - done} 项未处理：${msg}`, 'err')
  }
  selected.clear()
  await load(folderId.value, true)
}

async function hideItems(list) {
  if (!list.length) return
  const one = list.length === 1
  const ok = await askConfirm({
    title: '隐藏到加密文件夹',
    message: one
      ? `隐藏后「${list[0].name}」${list[0].is_dir ? '及其中的所有内容' : ''}会移入加密文件夹并以 AES-256 加密存储，在「我的文件」中不再显示，需要解锁加密空间后才能查看。确定隐藏吗？`
      : `隐藏后所选的 ${list.length} 项会移入加密文件夹并以 AES-256 加密存储，在「我的文件」中不再显示。确定隐藏吗？`,
    confirmText: '隐藏',
  })
  if (!ok) return
  const run = async (items) => {
    let done = 0
    for (let i = 0; i < items.length; i++) {
      const f = items[i]
      try {
        await http.post(`/api/files/${f.id}/hide`, {})
        done++
        selected.delete(f.id)
      } catch (e) {
        if (e && e.status === 423) {
          state.vault.unlocked = false
          if (done) {
            state.refreshSharesTick++
            await load(folderId.value, true)
          }
          openVaultUnlock(() => run(items.slice(i)))
          return
        }
        toast(`「${f.name}」隐藏失败：${e.message || '未知错误'}`, 'err')
      }
    }
    if (done) {
      toast(done === 1 ? `已隐藏「${items[0].name}」到加密文件夹` : `已隐藏 ${done} 项到加密文件夹`)
      state.refreshSharesTick++
      await load(folderId.value, true)
    }
  }
  if (!state.vault.unlocked) {
    openVaultUnlock(() => run(list))
    return
  }
  await run(list)
}
function hideItem(f) {
  return hideItems([f])
}
function hideSelected() {
  const list = entries.value.filter((f) => selected.has(f.id) && f.scope === 'normal')
  return hideItems(list)
}

async function unhideItems(list) {
  if (!list.length) return
  const one = list.length === 1
  const ok = await askConfirm({
    title: '解除隐藏',
    message: one
      ? `解除隐藏后「${list[0].name}」${list[0].is_dir ? '及其中的所有内容' : ''}会移回「我的文件」，服务器上的加密文件将还原为普通文件存储。确定解除隐藏吗？`
      : `解除隐藏后所选的 ${list.length} 项会移回「我的文件」，服务器上的加密文件将还原为普通文件存储。确定解除隐藏吗？`,
    confirmText: '解除隐藏',
  })
  if (!ok) return
  const run = async (items) => {
    let done = 0
    for (let i = 0; i < items.length; i++) {
      const f = items[i]
      try {
        await http.post(`/api/files/${f.id}/unhide`, {})
        done++
        selected.delete(f.id)
      } catch (e) {
        if (e && e.status === 423) {
          state.vault.unlocked = false
          if (done) await load(folderId.value, true)
          openVaultUnlock(() => run(items.slice(i)))
          return
        }
        toast(`「${f.name}」解除隐藏失败：${e.message || '未知错误'}`, 'err')
      }
    }
    if (done) {
      toast(done === 1 ? `已解除隐藏「${items[0].name}」` : `已解除隐藏 ${done} 项`)
      await load(folderId.value, true)
    }
  }
  if (!state.vault.unlocked) {
    openVaultUnlock(() => run(list))
    return
  }
  await run(list)
}
function unhideItem(f) {
  return unhideItems([f])
}
function unhideSelected() {
  const list = entries.value.filter((f) => selected.has(f.id) && f.scope === 'vault')
  return unhideItems(list)
}

async function trashSingle(f) {
  try {
    await http.post(`/api/files/${f.id}/trash`, {})
    toast(`「${f.name}」已移入回收站`)
    selected.delete(f.id)
    await load(folderId.value, true)
    state.refreshSharesTick++
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '移入回收站失败', 'err')
  }
}

async function permDeleteSingle(f) {
  const ok = await askConfirm({
    title: '永久删除',
    message: `确定永久删除「${f.name}」${f.is_dir ? '及其中的所有内容' : ''}吗？服务器会同步物理删除，无法恢复。`,
    confirmText: '永久删除',
    danger: true,
  })
  if (!ok) return
  try {
    await http.del(`/api/files/${f.id}/permanent`)
    toast(`已永久删除「${f.name}」`)
    selected.delete(f.id)
    await load(isTrash.value ? null : folderId.value, true)
    state.refreshSharesTick++
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '永久删除失败', 'err')
  }
}

async function restoreSingle(f) {
  try {
    await http.post(`/api/trash/${f.id}/restore`, {})
    toast(`已还原「${f.name}」`)
    selected.delete(f.id)
    await load(null, true)
  } catch (e) {
    if (!handleVaultError(e)) toast(e.message || '还原失败', 'err')
  }
}

// ---------- Long press (touch) ----------
let lpTimer = null
let lpStart = null
function onPointerDown(e, f) {
  if (e.pointerType === 'mouse') return
  lpStart = { x: e.clientX, y: e.clientY }
  clearTimeout(lpTimer)
  lpTimer = setTimeout(() => {
    lpTimer = null
    suppressClickUntil = Date.now() + 700
    if (navigator.vibrate) {
      try {
        navigator.vibrate(10)
      } catch (err) {
        /* ignore */
      }
    }
    openMenu(e.clientX, e.clientY, f)
  }, 520)
}
function cancelLongPress() {
  clearTimeout(lpTimer)
  lpTimer = null
}
function onPointerMove(e) {
  if (lpTimer && lpStart && (Math.abs(e.clientX - lpStart.x) > 10 || Math.abs(e.clientY - lpStart.y) > 10)) cancelLongPress()
}

// Bind pointer handlers once on the root via capture to avoid duplicating them on each row/card.
function findItemFromEvent(e) {
  const el = e.target && e.target.closest ? e.target.closest('.fb-row, .fb-card') : null
  if (!el) return null
  const nameEl = el.querySelector('.file-name, .card-name')
  if (!nameEl) return null
  const name = nameEl.getAttribute('title') || nameEl.textContent
  return entries.value.find((x) => x.name === name) || null
}

function onRootPointerDown(e) {
  if (e.pointerType === 'mouse') return
  if (e.target.closest('input, button, label')) return
  const f = findItemFromEvent(e)
  if (f) onPointerDown(e, f)
}
function onRootPointerMove(e) {
  if (lpTimer) onPointerMove(e)
}

// ---------- Watchers / lifecycle ----------
watch(
  () => state.vault.unlocked,
  (unlocked) => {
    if (scope.value !== 'vault' || isTrash.value) return
    if (unlocked) {
      load(folderId.value, false).then(() => applyPendingScroll())
    } else {
      entries.value = []
      loaded.value = false
      selected.clear()
      loadSeq++
    }
  }
)
watch(
  () => state.refreshTick,
  () => {
    if (scope.value === 'vault' && !isTrash.value && !state.vault.unlocked) return
    load(isTrash.value ? null : folderId.value, true)
  }
)

let unregisterBack = null
let scrollEl = null
onMounted(async () => {
  scrollEl = scrollContainer()
  if (scrollEl) scrollEl.addEventListener('scroll', onPageScroll, { passive: true })
  // Android back key: close open menus, otherwise go up to the parent folder.
  unregisterBack = registerBackHandler(() => {
    if (filterOpen.value) {
      filterOpen.value = false
      return true
    }
    if (menu.open) {
      menu.open = false
      return true
    }
    if (picker.open) {
      picker.open = false
      return true
    }
    if (isTrash.value) return false
    if (folderId.value == null) return false
    if (trail.value.length > 2) {
      const parent = trail.value[trail.value.length - 2]
      load(parent ? parent.id ?? null : null)
      return true
    }
    // Fallback: the folder path is not loaded yet; go to the root of this scope.
    load(null)
    return true
  }, 50)

  // Restore the folder + scroll position from the last visit of this mode.
  const memo = browseMemory.get(props.mode)
  if (memo) {
    folderId.value = memo.folderId ?? null
    trail.value = Array.isArray(memo.trail) && memo.trail.length ? memo.trail.map((c) => ({ ...c })) : rootTrail()
  }
  pendingScroll = memo && typeof memo.scrollTop === 'number' ? memo.scrollTop : 0
  await load(folderId.value)
  const vaultStillLocked = !isTrash.value && scope.value === 'vault' && !state.vault.unlocked
  if (vaultStillLocked) {
    // pendingScroll stays queued until the vault unlock watcher runs.
  } else {
    await applyPendingScroll()
  }
})
onBeforeUnmount(() => {
  rememberBrowse()
  if (unregisterBack) unregisterBack()
  if (scrollEl) scrollEl.removeEventListener('scroll', onPageScroll)
  scrollEl = null
  loadSeq++
  cancelLongPress()
})
</script>
