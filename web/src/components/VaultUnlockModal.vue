<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="state.dialogs.vault" class="modal-mask" @mousedown.self="close">
        <div class="modal-card modal-sm vault-modal" role="dialog" aria-modal="true">
          <div class="vault-badge"><ShieldCheck :size="28" /></div>
          <h3 class="modal-title">进入加密文件夹</h3>
          <p class="modal-text">
            加密空间使用你的<strong>登录密码</strong>端到端派生密钥，服务端只保存密文。请输入密码以解锁。
          </p>
          <label class="field-label">登录密码</label>
          <div class="input-with-icon">
            <Lock :size="16" />
            <input
              ref="inputEl"
              v-model="token"
              type="password"
              class="text-input"
              placeholder="请输入登录密码"
              autocomplete="current-password"
              @keydown.enter.prevent="submit"
            />
          </div>
          <p v-if="state.vault.error" class="form-error">{{ state.vault.error }}</p>
          <div class="modal-actions">
            <button class="btn btn-ghost" @click="close">取消</button>
            <button class="btn btn-primary" :disabled="state.vault.busy || !token" @click="submit">
              {{ state.vault.busy ? '验证中…' : '解锁进入' }}
            </button>
          </div>
          <p class="modal-hint"><LockKeyhole :size="13" /> 解锁状态保持 30 分钟，可随时在加密空间右上角手动锁定。</p>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup>
import { nextTick, ref, watch } from 'vue'
import { Lock, ShieldCheck, LockKeyhole } from 'lucide-vue-next'
import { state, closeVaultUnlock, submitVaultUnlock } from '../store'

const token = ref('')
const inputEl = ref(null)

watch(
  () => state.dialogs.vault,
  async (open) => {
    if (!open) return
    token.value = ''
    await nextTick()
    inputEl.value && inputEl.value.focus()
  }
)

async function submit() {
  if (!token.value) return
  const ok = await submitVaultUnlock(token.value)
  if (ok) token.value = ''
}
function close() {
  closeVaultUnlock()
}
</script>
