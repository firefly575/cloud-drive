<template>
  <Teleport to="body">
    <div v-if="open" class="ctx-layer" @mousedown.self="$emit('close')" @contextmenu.prevent="$emit('close')">
      <div class="context-menu" :style="style" role="menu">
        <div v-if="title" class="ctx-title">{{ title }}</div>
        <template v-for="(item, i) in items" :key="i">
          <div v-if="item.separator" class="ctx-sep"></div>
          <button
            v-else
            class="ctx-item"
            :class="{ danger: item.danger, disabled: item.disabled }"
            :disabled="item.disabled"
            role="menuitem"
            @click="run(item)"
          >
            <component :is="item.icon" v-if="item.icon" :size="16" />
            <span>{{ item.label }}</span>
          </button>
        </template>
      </div>
    </div>
  </Teleport>
</template>

<script setup>
import { computed } from 'vue'

const props = defineProps({
  open: Boolean,
  x: { type: Number, default: 0 },
  y: { type: Number, default: 0 },
  items: { type: Array, default: () => [] },
  title: { type: String, default: '' },
})
const emit = defineEmits(['close'])

const style = computed(() => {
  const w = 216
  const h = 16 + (props.title ? 26 : 0) + props.items.reduce((s, it) => s + (it.separator ? 9 : 40), 0)
  let left = props.x
  let top = props.y
  if (typeof window !== 'undefined') {
    left = Math.max(8, Math.min(left, window.innerWidth - w - 8))
    top = Math.max(8, Math.min(top, window.innerHeight - h - 8))
  }
  return { left: `${left}px`, top: `${top}px` }
})

function run(item) {
  if (item.disabled) return
  emit('close')
  if (item.action) item.action()
}
</script>
