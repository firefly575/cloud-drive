import { createRouter, createWebHashHistory } from 'vue-router'
import { state, initAuth } from './store'

import Login from './views/Login.vue'
import Register from './views/Register.vue'
import Forgot from './views/Forgot.vue'
import Files from './views/Files.vue'
import Vault from './views/Vault.vue'
import Trash from './views/Trash.vue'
import Transfers from './views/Transfers.vue'
import Shares from './views/Shares.vue'
import Settings from './views/Settings.vue'
import CachePage from './views/CachePage.vue'

const routes = [
  { path: '/', redirect: '/files' },
  { path: '/login', name: 'login', component: Login, meta: { public: true, title: '登录' } },
  { path: '/register', name: 'register', component: Register, meta: { public: true, title: '注册' } },
  { path: '/forgot', name: 'forgot', component: Forgot, meta: { public: true, title: '忘记密码' } },
  { path: '/files', name: 'files', component: Files, meta: { title: '我的文件' } },
  { path: '/vault', name: 'vault', component: Vault, meta: { title: '加密文件' } },
  { path: '/trash', name: 'trash', component: Trash, meta: { title: '回收站' } },
  { path: '/transfers', name: 'transfers', component: Transfers, meta: { title: '文件传输' } },
  { path: '/shares', name: 'shares', component: Shares, meta: { title: '分享管理' } },
  { path: '/settings', name: 'settings', component: Settings, meta: { title: '设置', allowOffline: true } },
  { path: '/settings/cache', name: 'cache', component: CachePage, meta: { title: '清理缓存', allowOffline: true } },
  { path: '/:pathMatch(.*)*', redirect: '/files' },
]

const router = createRouter({
  history: createWebHashHistory(),
  routes,
  scrollBehavior() {
    return { top: 0 }
  },
})

router.beforeEach(async (to) => {
  if (!state.authChecked) {
    try {
      await initAuth()
    } catch (e) {
      /* ignore */
    }
  }
  if (!to.meta.public && !state.user) {
    if (to.meta.allowOffline) return true
    return { path: '/login', query: to.fullPath && to.fullPath !== '/files' ? { next: to.fullPath } : {} }
  }
  if (to.meta.public && state.user) {
    return { path: '/files' }
  }
  return true
})

router.afterEach(() => {
  document.title = 'firefly文件'
})

export default router
