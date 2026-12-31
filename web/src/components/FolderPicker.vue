<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="open" class="modal-mask" @mousedown.self="$emit('close')">
        <div class="modal-card modal-md" role="dialog" aria-modal="true">
          <div class="modal-head">
            <h3 class="modal-title">{{ title }}</h3>
            <button class="icon-btn" @click="$emit('close')"><X :size="18" /></button>
          </div>
          <div class="folder-trail">
            <button
              v-for="(c, i) in trail"
              :key="i"
              class="trail-crumb"
              :class="{ active: i === trail.length - 1 }"
              @click="jump(i)"
            >
              {{ c.name }}
            </button>
          </div>
          <div class="folder-list">
            <button class="folder-row folder-new" :disabled="creating" @click="createFolder">
              <FolderPlus :size="18" class="folder-ico" />
              <span class="folder-name">新建文件夹</span>
              <LoaderCircle v-if="creating" class="spin" :size="15" />
            </button>
            <div v-if="loading" class="folder-empty"><LoaderCircle class="spin" :size="20" /> 正在读取文件夹…</div>
            <template v-else>
              <button v-if="currentId !== null && trail.length > 1" class="folder-row" @click="jump(trail.length - 2)">
                <CornerLeftUp :size="18" class="folder-ico muted" />
                <span>返回上一级</span>
              </button>
              <button v-for="f in folders" :key="f.id" class="folder-row" @click="enter(f)">
                <Folder :size="18" class="folder-ico" />
                <span class="folder-name">{{ f.name }}</span>
                <ChevronRight :size="16" class="muted" />
              </button>
              <div v-if="!folders.length && !(currentId !== null && trail.length > 1)" class="folder-empty">
                <FolderOpen :size="26" />
                <span>这里没有子文件夹</span>
              </div>
            </template>
          </div>
          <p v-if="hint" class="modal-hint">{{ hint }}</p>
          <div class="modal-actions">
            <button class="btn btn-ghost" @click="$emit('close')">取消</button>
            <button class="btn btn-primary" :disabled="!canPick || loading" @click="pick">{{ confirmText }}</button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup>
import { ref, watch } from 'vue'
import { Folder, FolderOpen, FolderPlus, ChevronRight, CornerLeftUp, LoaderCircle, X } from 'lucide-vue-next'
import { api, http } from '../api'
import { askPrompt, toast } from '../store'

const props = defineProps({
  open: Boolean,
  scope: { type: String, default: 'normal' },
  title: { type: String, default: '选择文件夹' },
  confirmText: { type: String, default: '移动到此处' },
  excludeId: { type: Number, default: 0 },
  hint: { type: String, default: '' },
})
const emit = defineEmits(['close', 'select'])

const folders = ref([])
const loading = ref(false)
const currentId = ref(null)
const trail = ref([{ id: null, name: '根目录' }])

async function load() {
  loading.value = true
  try {
    const q = currentId.value ? `&parent_id=${currentId.value}` : ''
    const r = await api(`/api/files?scope=${props.scope}${q}`)
    folders.value = (r.items || []).filter((i) => i.is_dir && i.id !== props.excludeId)
  } catch (e) {
    folders.value = []
  } finally {
    loading.value = false
  }
}

watch(
  () => props.open,
  (v) => {
    if (!v) return
    currentId.value = null
    trail.value = [{ id: null, name: '根目录' }]
    load()
  }
)

function enter(f) {
  currentId.value = f.id
  trail.value.push({ id: f.id, name: f.name })
  load()
}
function jump(i) {
  trail.value = trail.value.slice(0, i + 1)
  currentId.value = trail.value[i].id
  load()
}

const creating = ref(false)
async function createFolder() {
  if (creating.value) return
  const name = await askPrompt({
    title: '新建文件夹',
    label: '文件夹名称',
    value: '新建文件夹',
    placeholder: '输入文件夹名称',
    confirmText: '创建',
  })
  if (!name) return
  creating.value = true
  try {
    const r = await http.post('/api/folders', { name, parent_id: currentId.value, scope: props.scope })
    const f = r && r.file
    if (f && f.id != null) {
      trail.value.push({ id: f.id, name: f.name || name })
      currentId.value = f.id
    }
    await load()
    toast(`文件夹「${(f && f.name) || name}」已创建`)
  } catch (e) {
    toast(e.message || '创建文件夹失败', 'err')
  } finally {
    creating.value = false
  }
}
function pick() {
  emit('select', currentId.value)
  emit('close')
}
const canPick = ref(true)
</script>
