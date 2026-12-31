<template>
  <div class="auth-page">
    <div class="auth-card">
      <div class="auth-brand">
        <h1>firefly文件</h1>
        <p>自托管私有网盘 · 大文件分块 · 端到端加密空间</p>
      </div>

      <form class="auth-form" @submit.prevent="submit">
        <label class="field-label" for="login-user">用户名</label>
        <div class="input-with-icon">
          <User :size="16" />
          <input
            id="login-user"
            v-model.trim="username"
            class="text-input"
            type="text"
            placeholder="请输入用户名"
            autocomplete="username"
            autocapitalize="off"
            spellcheck="false"
            maxlength="32"
          />
        </div>

        <label class="field-label" for="login-token">密码</label>
        <div class="input-with-icon">
          <KeyRound :size="16" />
          <input
            id="login-token"
            v-model="token"
            class="text-input"
            type="password"
            placeholder="请输入密码"
            autocomplete="current-password"
            maxlength="72"
          />
        </div>

        <div class="auth-links">
          <router-link to="/forgot">忘记密码？</router-link>
        </div>

        <p v-if="error" class="form-error">{{ error }}</p>

        <button class="btn btn-primary" type="submit" :disabled="busy || !username || !token">
          <LoaderCircle v-if="busy" class="spin" :size="16" />
          {{ busy ? '正在登录…' : '登录' }}
        </button>
      </form>

      <div class="auth-foot">
        还没有账号？<router-link to="/register">注册新账号</router-link>
      </div>

      <div class="auth-note">
        <strong>说明：</strong>用户名与密码仅保存在你自己的服务器上。密码同时用于派生加密空间密钥，请妥善保管；注册时绑定的邮箱可用于找回密码。
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { User, KeyRound, LoaderCircle } from 'lucide-vue-next'
import { login, toast } from '../store'

const route = useRoute()
const router = useRouter()

const username = ref('')
const token = ref('')
const error = ref('')
const busy = ref(false)

async function submit() {
  if (busy.value) return
  error.value = ''
  if (!username.value || !token.value) {
    error.value = '请输入用户名和密码'
    return
  }
  busy.value = true
  try {
    await login(username.value, token.value)
    toast(`欢迎回来，${username.value}`)
    const next = typeof route.query.next === 'string' && route.query.next.startsWith('/') ? route.query.next : '/files'
    router.replace(next)
  } catch (e) {
    error.value = e && e.status === 401 ? '用户名或密码不正确' : (e.message || '登录失败')
  } finally {
    busy.value = false
  }
}
</script>
