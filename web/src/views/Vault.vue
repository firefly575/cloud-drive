<template>
  <div class="page vault-page">
    <div class="page-head">
      <div>
        <h1>加密文件</h1>
        <p>使用登录密码派生密钥（AES-256-GCM 分块加密），服务端只保存密文，缓存与预览均不落盘。</p>
      </div>
      <div class="head-actions" v-if="state.vault.unlocked">
        <span class="tag on"><ShieldCheck :size="13" /> 已解锁</span>
        <button class="btn btn-ghost sm" @click="lock"><Lock :size="15" /> 锁定</button>
      </div>
    </div>

    <template v-if="state.vault.unlocked">
      <div class="fb-selbar" style="margin-bottom: 12px">
        <ShieldCheck :size="15" />
        <span>加密空间已解锁，解锁状态会在每次操作时自动续期 30 分钟。</span>
      </div>
      <FileBrowser mode="vault" />
    </template>

    <div v-else class="vault-locked">
      <div class="vault-badge"><LockKeyhole :size="34" /></div>
      <h3>加密文件夹已锁定</h3>
      <p>
        进入加密空间需要输入你的<strong>登录密码</strong>。密码在浏览器内派生密钥后，服务端以 AES-256-GCM
        逐块加密后再写入独立的 encryption 目录；未解锁时任何人（包括管理员）都无法读取内容。
      </p>
      <button class="btn btn-primary" @click="unlock"><KeyRound :size="16" /> 输入密码解锁</button>
      <router-link to="/files" class="link-btn">返回我的文件</router-link>
    </div>
  </div>
</template>

<script setup>
import { onMounted } from 'vue'
import { ShieldCheck, Lock, LockKeyhole, KeyRound } from 'lucide-vue-next'
import FileBrowser from '../components/FileBrowser.vue'
import { state, openVaultUnlock, lockVault, refreshVaultStatus, toast } from '../store'

function unlock() {
  openVaultUnlock()
}

async function lock() {
  await lockVault()
  toast('已锁定加密空间')
}

onMounted(() => {
  refreshVaultStatus()
})
</script>

<style scoped>
.vault-locked {
  display: flex; flex-direction: column; align-items: center; text-align: center; gap: 12px;
  padding: 64px 20px; border-radius: var(--radius); border: 1px dashed var(--line);
  background: rgba(255, 255, 255, 0.015);
}
.vault-locked .vault-badge {
  width: 84px; height: 84px; border-radius: 26px; display: flex; align-items: center; justify-content: center;
  background: linear-gradient(135deg, rgba(255, 194, 71, 0.24), rgba(255, 138, 31, 0.08));
  border: 1px solid var(--amber-line); color: var(--amber);
}
.vault-locked h3 { margin: 6px 0 0; font-size: 18px; }
.vault-locked p { margin: 0 0 6px; max-width: 480px; color: var(--muted); font-size: 13px; line-height: 1.65; }
.vault-locked .link-btn { text-decoration: none; }
</style>
