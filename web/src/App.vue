<template>
  <template v-if="isPublic">
    <router-view />
  </template>

  <div v-else-if="state.user" class="app-shell">
    <!-- PC sidebar -->
    <aside class="sidebar no-print">
      <div class="sidebar-brand">
        <div>
          <div class="brand-name">firefly</div>
          <div class="brand-sub">网盘</div>
        </div>
      </div>

      <div class="nav-section">文件</div>
      <router-link to="/files" class="nav-item">
        <FolderClosed :size="18" /><span>我的文件</span>
      </router-link>
      <router-link to="/vault" class="nav-item vault-item">
        <LockKeyhole :size="18" /><span>加密文件</span>
        <span v-if="state.vault.unlocked" class="nav-badge" title="加密空间已解锁">开</span>
      </router-link>
      <router-link to="/trash" class="nav-item">
        <Trash2 :size="18" /><span>回收站</span>
      </router-link>

      <div class="nav-section">传输与共享</div>
      <router-link to="/transfers" class="nav-item">
        <ArrowUpDown :size="18" /><span>文件传输</span>
        <span v-if="activeCount" class="nav-badge">{{ activeCount }}</span>
      </router-link>
      <router-link to="/shares" class="nav-item">
        <Share2 :size="18" /><span>分享管理</span>
      </router-link>

      <div class="nav-section">系统</div>
      <router-link to="/settings" class="nav-item">
        <Settings :size="18" /><span>设置</span>
      </router-link>

      <div class="nav-foot">
        <div class="user-chip">
          <span class="avatar">{{ initial }}</span>
          <div>
            <div class="user-name" :title="state.user.username">{{ state.user.username }}</div>
            <div class="user-role">已登录 · {{ onlineLabel }}</div>
          </div>
          <button class="icon-btn" title="退出登录" @click="doLogout"><LogOut :size="17" /></button>
        </div>
      </div>
    </aside>

    <div class="main-area">
      <!-- Mobile top bar -->
      <header class="mobile-top no-print">
        <span class="brand-name">firefly</span>
        <span class="spacer"></span>
        <router-link to="/vault" class="icon-btn vault-btn" :title="state.vault.unlocked ? '加密文件（已解锁）' : '加密文件'">
          <LockKeyhole v-if="!state.vault.unlocked" :size="19" />
          <LockOpen v-else :size="19" />
        </router-link>
        <button class="icon-btn" title="退出登录" @click="doLogout"><LogOut :size="19" /></button>
        <span class="avatar sm" :title="state.user.username">{{ initial }}</span>
      </header>

      <main ref="pageScrollEl" class="page-scroll" :class="{ 'is-files': isFilesRoute }">
        <router-view />
      </main>

      <Transition name="fade">
        <button v-if="showBackTop" class="back-top no-print" title="回到页面顶部" aria-label="回到页面顶部" @click="scrollToTop">
          <ArrowUp :size="16" />
        </button>
      </Transition>
    </div>

    <!-- Mobile bottom nav -->
    <nav class="bottom-nav no-print">
      <div class="bn-inner">
        <router-link to="/files"><FolderClosed :size="19" /><span>文件</span></router-link>
        <router-link to="/trash"><Trash2 :size="19" /><span>回收站</span></router-link>
        <router-link to="/transfers">
          <ArrowUpDown :size="19" /><span>传输</span>
          <span v-if="activeCount" class="bn-badge">{{ activeCount }}</span>
        </router-link>
        <router-link to="/shares"><Share2 :size="19" /><span>分享</span></router-link>
        <router-link to="/settings"><Settings :size="19" /><span>设置</span></router-link>
      </div>
    </nav>

    <UploadQueue />
    <PreviewModal />
    <ShareDialog v-if="state.shareFile" />
  </div>

  <div v-else-if="allowOfflineRoute" class="app-shell offline-shell">
    <div class="main-area">
      <main class="page-scroll">
        <router-view />
      </main>
    </div>
  </div>

  <div v-else class="auth-page">
    <div class="fb-state"><LoaderCircle class="spin" :size="22" /><p>正在连接 Firefly 服务端…</p></div>
  </div>

  <!-- Global dialogs / toasts -->
  <VaultUnlockModal />
  <ConfirmDialog />
  <PromptDialog />

  <Transition name="fade">
    <div v-if="state.toast.show" class="toast no-print" :class="[state.toast.type, { show: state.toast.show }]" role="status">
      <CheckCircle2 v-if="state.toast.type !== 'err'" :size="17" />
      <AlertCircle v-else :size="17" />
      <span>{{ state.toast.msg }}</span>
    </div>
  </Transition>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  FolderClosed, LockKeyhole, LockOpen, Trash2, ArrowUpDown, Share2, Settings, LogOut, CheckCircle2, AlertCircle, LoaderCircle, ArrowUp,
} from 'lucide-vue-next'
import { state, activeTaskCount, logout, askConfirm, initApp, toast, resolveConfirm, resolvePrompt, closeVaultUnlock, closeShare } from './store'
import { registerBackHandler } from './back'
import UploadQueue from './components/UploadQueue.vue'
import PreviewModal from './components/PreviewModal.vue'
import ShareDialog from './components/ShareDialog.vue'
import VaultUnlockModal from './components/VaultUnlockModal.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import PromptDialog from './components/PromptDialog.vue'

const route = useRoute()
const router = useRouter()
const pageScrollEl = ref(null)
const showBackTop = ref(false)

function onPageScroll() {
  showBackTop.value = ((pageScrollEl.value && pageScrollEl.value.scrollTop) || 0) > 220
}
function scrollToTop() {
  const el = pageScrollEl.value
  if (el) el.scrollTo({ top: 0, behavior: 'smooth' })
}
watch(pageScrollEl, (el, old) => {
  if (old) old.removeEventListener('scroll', onPageScroll)
  if (el) {
    el.addEventListener('scroll', onPageScroll, { passive: true })
    onPageScroll()
  }
})
// Each route starts at the top of the page; the file browser restores its own
// saved scroll position once its folder listing has finished loading.
watch(
  () => route.name,
  async () => {
    await nextTick()
    if (pageScrollEl.value) pageScrollEl.value.scrollTop = 0
    onPageScroll()
  }
)

const isPublic = computed(() => !!(route.meta && route.meta.public))
const allowOfflineRoute = computed(() => !!(route.meta && route.meta.allowOffline))
const isFilesRoute = computed(() => ['files', 'vault', 'trash'].includes(route.name))
const initial = computed(() => {
  const n = state.user && state.user.username ? String(state.user.username) : '?'
  return n.slice(0, 1)
})
const activeCount = computed(() => activeTaskCount())
const onlineLabel = computed(() => (state.vault.unlocked ? '加密空间已解锁' : '本地 / Tailscale'))

const modalOpen = computed(() => !!(
  state.preview || state.shareFile || state.dialogs.vault ||
  state.dialogs.confirm.open || state.dialogs.prompt.open
))

watch(modalOpen, (v) => {
  document.body.classList.toggle('modal-open', v)
}, { immediate: true })

watch(() => route.fullPath, () => {
  state.preview = null
  state.shareFile = null
})

onMounted(() => {
  if (state.user) {
    refreshVaultView()
  }
})

function refreshVaultView() {
  // initApp already ran at boot; re-run is cheap and keeps status fresh after login redirects.
  initApp().catch(() => {})
}

async function doLogout() {
  const ok = await askConfirm({
    title: '退出登录',
    message: '退出后，本机浏览器中尚未完成的上传任务会被取消；已保存的系统下载文件不受影响。',
    confirmText: '退出登录',
    danger: true,
  })
  if (!ok) return
  try {
    await logout()
  } catch (e) {
    /* ignore */
  }
  toast('已退出登录')
  router.replace('/login')
}

function onKey(e) {
  if (e.key === 'Escape') {
    if (state.preview) state.preview = null
    else if (state.shareFile) state.shareFile = null
  }
}
onMounted(() => window.addEventListener('keydown', onKey))
onBeforeUnmount(() => window.removeEventListener('keydown', onKey))

// Back key on Android: close the top-most dialog first (preview / share are
// handled by their own components with slightly lower priority).
let unregisterBack = null
onMounted(() => {
  unregisterBack = registerBackHandler(() => {
    if (state.dialogs.confirm.open) {
      resolveConfirm(false)
      return true
    }
    if (state.dialogs.prompt.open) {
      resolvePrompt(null)
      return true
    }
    if (state.dialogs.vault) {
      closeVaultUnlock()
      return true
    }
    if (state.shareFile) {
      closeShare()
      return true
    }
    return false
  }, 100)
})
onBeforeUnmount(() => {
  if (unregisterBack) unregisterBack()
})
</script>
