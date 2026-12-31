<template>
  <div class="auth-page">
    <div class="auth-card">
      <div class="auth-brand">
        <h1>忘记密码</h1>
        <p>通过绑定邮箱验证身份后重置登录密码</p>
      </div>

      <form class="auth-form" @submit.prevent="submit">
        <label class="field-label" for="fg-user">用户名</label>
        <div class="input-with-icon">
          <User :size="16" />
          <input
            id="fg-user"
            v-model.trim="username"
            class="text-input"
            type="text"
            placeholder="请输入要找回密码的用户名"
            autocomplete="username"
            autocapitalize="off"
            spellcheck="false"
            maxlength="32"
          />
        </div>

        <label class="field-label" for="fg-code">邮箱验证码</label>
        <div class="code-row">
          <div class="input-with-icon">
            <ShieldCheck :size="16" />
            <input
              id="fg-code"
              v-model.trim="code"
              class="text-input"
              type="text"
              inputmode="numeric"
              placeholder="6 位验证码"
              autocomplete="one-time-code"
              maxlength="6"
            />
          </div>
          <button type="button" class="btn btn-soft code-btn" :disabled="codeBusy || cooldown > 0" @click="sendCode">
            <LoaderCircle v-if="codeBusy" class="spin" :size="14" />
            {{ cooldown > 0 ? `${cooldown}s 后重发` : (codeBusy ? '发送中…' : '获取验证码') }}
          </button>
        </div>
        <p v-if="codeMsg" class="code-hint" :class="{ err: codeErr }">
          <Mail :size="12" /> {{ codeMsg }}
        </p>

        <label class="field-label" for="fg-pass">新密码</label>
        <div class="input-with-icon">
          <KeyRound :size="16" />
          <input
            id="fg-pass"
            v-model="password"
            class="text-input"
            type="password"
            placeholder="请输入新密码（1–72 位，不含空格）"
            autocomplete="new-password"
            maxlength="72"
          />
        </div>

        <label class="field-label" for="fg-pass2">确认新密码</label>
        <div class="input-with-icon">
          <KeyRound :size="16" />
          <input
            id="fg-pass2"
            v-model="password2"
            class="text-input"
            type="password"
            placeholder="请再次输入新密码"
            autocomplete="new-password"
            maxlength="72"
          />
        </div>

        <p v-if="error" class="form-error">{{ error }}</p>
        <p v-else-if="mismatch" class="form-error">两次输入的新密码不一致</p>

        <button class="btn btn-primary" type="submit" :disabled="busy || !username || !code || !password || !password2">
          <LoaderCircle v-if="busy" class="spin" :size="16" />
          {{ busy ? '正在重置…' : '重置密码' }}
        </button>
      </form>

      <div class="auth-foot">
        <router-link to="/login">返回登录</router-link>
      </div>

      <div class="auth-note">
        <strong>提示：</strong>验证码会发送到该账号注册时绑定的邮箱，10 分钟内有效；重置成功后所有已登录设备需要重新登录。若账号未绑定邮箱，请登录后在「设置」页绑定邮箱。
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'
import { User, ShieldCheck, KeyRound, LoaderCircle, Mail } from 'lucide-vue-next'
import { http } from '../api'
import { toast } from '../store'

const router = useRouter()

const username = ref('')
const code = ref('')
const password = ref('')
const password2 = ref('')
const error = ref('')
const busy = ref(false)

const codeBusy = ref(false)
const cooldown = ref(0)
const codeMsg = ref('')
const codeErr = ref(false)
let cdTimer = null

const mismatch = computed(() => !!password2.value && password.value !== password2.value)

function startCooldown(sec) {
  cooldown.value = Math.max(1, sec || 60)
  if (cdTimer) clearInterval(cdTimer)
  cdTimer = setInterval(() => {
    cooldown.value -= 1
    if (cooldown.value <= 0) {
      clearInterval(cdTimer)
      cdTimer = null
      cooldown.value = 0
    }
  }, 1000)
}

async function sendCode() {
  if (codeBusy.value || cooldown.value > 0) return
  codeMsg.value = ''
  codeErr.value = false
  if (!username.value) {
    codeErr.value = true
    codeMsg.value = '请先输入用户名'
    return
  }
  codeBusy.value = true
  try {
    const r = await http.post('/api/auth/send-code', { purpose: 'reset', username: username.value.trim() })
    codeErr.value = false
    if (r && r.code) {
      code.value = r.code
      codeMsg.value = `服务端未配置发信邮箱，验证码：${r.code}（10 分钟内有效）`
    } else {
      codeMsg.value = `验证码已发送至绑定邮箱 ${r.masked_email || ''}，10 分钟内有效`
    }
    startCooldown(r.cooldown || 60)
  } catch (e) {
    codeErr.value = true
    codeMsg.value = (e && e.message) || '验证码发送失败'
  } finally {
    codeBusy.value = false
  }
}

async function submit() {
  if (busy.value) return
  error.value = ''
  if (!username.value) {
    error.value = '请输入用户名'
    return
  }
  if (!/^\d{6}$/.test(code.value)) {
    error.value = '请输入 6 位邮箱验证码'
    return
  }
  if (!password.value) {
    error.value = '请输入新密码'
    return
  }
  if (/\s/.test(password.value)) {
    error.value = '密码不能包含空白字符'
    return
  }
  if (password.value !== password2.value) {
    error.value = '两次输入的新密码不一致，请重新确认'
    return
  }
  busy.value = true
  try {
    await http.post('/api/auth/reset-password', {
      username: username.value.trim(),
      code: code.value,
      password: password.value,
      password2: password2.value,
    })
    toast('密码已重置，请使用新密码登录')
    router.replace('/login')
  } catch (e) {
    error.value = (e && e.message) || '重置失败，请稍后再试'
  } finally {
    busy.value = false
  }
}

onBeforeUnmount(() => {
  if (cdTimer) clearInterval(cdTimer)
})
</script>
