import { createApp } from 'vue'
import App from './App.vue'
import router from './router'
import './style.css'
import { initApp, initAuth, onUnauthorized, state } from './store'
import { scheduleAutoClearOnClose } from './cache'
import { installBackBridge } from './back'

async function boot() {
  // Kick off auth check early so the router guard resolves fast.
  await initAuth()
  if (state.user) {
    initApp().catch(() => {})
  }
  scheduleAutoClearOnClose()
  installBackBridge()

  window.addEventListener('firefly:unauthorized', () => {
    onUnauthorized()
    if (router.currentRoute.value.meta && !router.currentRoute.value.meta.public) {
      router.replace({ path: '/login', query: { next: router.currentRoute.value.fullPath } })
    }
  })

  // Register the app-shell service worker (never caches /api or /s).
  if ('serviceWorker' in navigator && location.protocol !== 'file:') {
    window.addEventListener('load', () => {
      navigator.serviceWorker.register('./sw.js').catch(() => {})
    })
  }

  createApp(App).use(router).mount('#app')
}

boot()
