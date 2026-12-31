<template>
  <div class="auth-page">
    <div class="auth-card">
      <div class="auth-brand">
        <h1>注册新账号</h1>
        <p>创建后立即拥有独立的文件空间与加密空间</p>
      </div>

      <form class="auth-form" @submit.prevent="submit">
        <label class="field-label" for="reg-user">用户名</label>
        <div class="input-with-icon">
          <User :size="16" />
          <input
            id="reg-user"
            v-model.trim="username"
            class="text-input"
            type="text"
            placeholder="1–32 位字母、数字、下划线或中文"
            autocomplete="username"
            autocapitalize="off"
            spellcheck="false"
            maxlength="32"
          />
        </div>

        <label class="field-label" for="reg-email">邮箱（用于找回密码，需验证）</label>
        <div class="input-with-icon">
          <Mail :size="16" />
          <input
            id="reg-email"
            v-model.trim="email"
            class="text-input"
            type="email"
            placeholder="请输入常用邮箱"
            autocomplete="email"
            autocapitalize="off"
            spellcheck="false"
            maxlength="254"
          />
        </div>

        <label class="field-label" for="reg-code">邮箱验证码</label>
        <div class="code-row">
          <div class="input-with-icon">
            <ShieldCheck :size="16" />
            <input
              id="reg-code"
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
        <p v-if="codeMsg" class="code-hint" :class="{ err: codeErr }">{{ codeMsg }}</p>

        <label class="field-label" for="reg-token">密码</label>
        <div class="input-with-icon">
          <KeyRound :size="16" />
          <input
            id="reg-token"
            v-model="token"
            class="text-input"
            type="password"
            placeholder="最长 72 位，不含空格（也用作加密空间密钥）"
            autocomplete="new-password"
            maxlength="72"
          />
        </div>

        <label class="field-label" for="reg-token2">确认密码</label>
        <div class="input-with-icon">
          <ShieldCheck :size="16" />
          <input
            id="reg-token2"
            v-model="token2"
            class="text-input"
            type="password"
            placeholder="请再次输入密码"
            autocomplete="new-password"
            maxlength="72"
          />
        </div>

        <p v-if="error" class="form-error">{{ error }}</p>
        <p v-else-if="mismatch" class="form-error">两次输入的密码不一致</p>

        <button class="btn btn-primary" type="submit" :disabled="busy || !username || !email || !code || !token || !token2">
          <LoaderCircle v-if="busy" class="spin" :size="16" />
          {{ busy ? '正在创建…' : '注册并登录' }}
        </button>
      </form>

      <div class="auth-foot">
        已有账号？<router-link to="/login">返回登录</router-link>
      </div>

      <div class="auth-note">
        <strong>请记住密码：</strong>服务端只保存不可逆哈希；忘记密码时可通过绑定邮箱验证后重置。邮箱将用于接收验证码，请确保填写正确。
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'
import { User, KeyRound, ShieldCheck, LoaderCircle, Mail } from 'lucide-vue-next'
import { http } from '../api'
import { register, toast } from '../store'

const router = useRouter()

const username = ref('')
const email = ref('')
const code = ref('')
const token = ref('')
const token2 = ref('')
const error = ref('')
const busy = ref(false)

const codeBusy = ref(false)
const cooldown = ref(0)
const codeMsg = ref('')
const codeErr = ref(false)
let cdTimer = null

const mismatch = computed(() => !!token2.value && token.value !== token2.value)
const emailOk = computed(() => /^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/.test(email.value))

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
  if (!emailOk.value) {
    codeErr.value = true
    codeMsg.value = '请先输入正确的邮箱地址'
    return
  }
  codeBusy.value = true
  try {
    const r = await http.post('/api/auth/send-code', { purpose: 'register', email: email.value.trim() })
    codeErr.value = false
    if (r && r.code) {
      code.value = r.code
      codeMsg.value = `服务端未配置发信邮箱，验证码：${r.code}（10 分钟内有效）`
    } else {
      codeMsg.value = `验证码已发送至 ${r.masked_email || email.value.trim()}，10 分钟内有效`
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
  if (!emailOk.value) {
    error.value = '请输入正确的邮箱地址'
    return
  }
  if (!/^\d{6}$/.test(code.value)) {
    error.value = '请输入 6 位邮箱验证码'
    return
  }
  if (!token.value) {
    error.value = '请输入密码'
    return
  }
  if (/\s/.test(token.value)) {
    error.value = '密码不能包含空白字符'
    return
  }
  if (token.value !== token2.value) {
    error.value = '两次输入的密码不一致，请重新确认'
    return
  }
  busy.value = true
  try {
    await register(username.value, token.value, token2.value, email.value.trim(), code.value)
    toast('注册成功，已自动登录')
    router.replace('/files')
  } catch (e) {
    if (e && e.code === 'username_taken') error.value = '该用户名已被占用，请换一个'
    else if (e && e.code === 'email_taken') error.value = '该邮箱已被其他账号绑定'
    else error.value = (e && e.message) || '注册失败'
  } finally {
    busy.value = false
  }
}

onBeforeUnmount(() => {
  if (cdTimer) clearInterval(cdTimer)
})
</script>
