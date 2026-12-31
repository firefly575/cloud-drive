<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="state.dialogs.prompt.open" class="modal-mask prompt-mask" @mousedown.self="resolvePrompt(null)">
        <div class="modal-card modal-sm" role="dialog" aria-modal="true">
          <h3 class="modal-title">{{ state.dialogs.prompt.title }}</h3>
          <label v-if="state.dialogs.prompt.label" class="field-label">{{ state.dialogs.prompt.label }}</label>
          <input
            ref="inputEl"
            v-model="value"
            class="text-input"
            :type="state.dialogs.prompt.password ? 'password' : 'text'"
            :autocomplete="state.dialogs.prompt.password ? 'off' : 'on'"
            :placeholder="state.dialogs.prompt.placeholder"
            :maxlength="state.dialogs.prompt.maxlength"
            @keydown.enter.prevent="submit"
          />
          <div class="modal-actions">
            <button class="btn btn-ghost" @click="resolvePrompt(null)">取消</button>
            <button class="btn btn-primary" :disabled="!value.trim()" @click="submit">{{ state.dialogs.prompt.confirmText }}</button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup>
import { nextTick, ref, watch } from 'vue'
import { state, resolvePrompt } from '../store'

const value = ref('')
const inputEl = ref(null)

watch(
  () => state.dialogs.prompt.open,
  async (open) => {
    if (!open) return
    value.value = state.dialogs.prompt.value || ''
    await nextTick()
    if (inputEl.value) {
      inputEl.value.focus()
      const dot = value.value.lastIndexOf('.')
      if (dot > 0) inputEl.value.setSelectionRange(0, dot)
      else inputEl.value.select()
    }
  }
)
function submit() {
  const v = value.value.trim()
  if (!v) return
  resolvePrompt(v)
}
</script>
