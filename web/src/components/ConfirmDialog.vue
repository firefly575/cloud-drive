<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="state.dialogs.confirm.open" class="modal-mask" @mousedown.self="resolveConfirm(false)">
        <div class="modal-card modal-sm" role="dialog" aria-modal="true">
          <div class="confirm-icon" :class="{ danger: state.dialogs.confirm.danger }">
            <AlertTriangle v-if="state.dialogs.confirm.danger" :size="24" />
            <HelpCircle v-else :size="24" />
          </div>
          <h3 class="modal-title">{{ state.dialogs.confirm.title }}</h3>
          <p class="modal-text">{{ state.dialogs.confirm.message }}</p>
          <div class="modal-actions">
            <button class="btn btn-ghost" @click="resolveConfirm(false)">{{ state.dialogs.confirm.cancelText }}</button>
            <button class="btn" :class="state.dialogs.confirm.danger ? 'btn-danger' : 'btn-primary'" @click="resolveConfirm(true)">
              {{ state.dialogs.confirm.confirmText }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup>
import { onMounted, onUnmounted } from 'vue'
import { AlertTriangle, HelpCircle } from 'lucide-vue-next'
import { state, resolveConfirm } from '../store'

function onKey(e) {
  if (e.key === 'Escape' && state.dialogs.confirm.open) resolveConfirm(false)
}
onMounted(() => window.addEventListener('keydown', onKey))
onUnmounted(() => window.removeEventListener('keydown', onKey))
</script>
