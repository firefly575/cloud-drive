<template>
  <div class="fthumb" :class="[`fthumb-${size}`, { 'is-grid': grid }]">
    <template v-if="kind === 'image' && !imgFailed">
      <img :src="thumbUrl(file)" :alt="file.name" loading="lazy" draggable="false" @error="onImgError" />
    </template>
    <template v-else-if="kind === 'video' && !vidFailed">
      <video :src="videoSrc" muted preload="metadata" playsinline tabindex="-1" @error="vidFailed = true"></video>
      <span class="fthumb-play"><Play :size="grid ? 22 : 12" fill="currentColor" /></span>
    </template>
    <template v-else>
      <FileTypeIcon :file="file" :size="grid ? 46 : iconSize" />
    </template>
  </div>
</template>

<script setup>
import { computed, ref, watch } from 'vue'
import { Play } from 'lucide-vue-next'
import FileTypeIcon from './FileTypeIcon.vue'
import { fileKind, inlineUrl, thumbUrl } from '../utils'

const props = defineProps({
  file: { type: Object, required: true },
  size: { type: String, default: 'sm' }, // sm | md | cover
  grid: { type: Boolean, default: false },
})
const imgFailed = ref(false)
const vidFailed = ref(false)
const kind = computed(() => fileKind(props.file))
const videoSrc = computed(() => `${inlineUrl(props.file)}#t=0.5`)
const iconSize = computed(() => (props.size === 'md' ? 30 : 22))
watch(() => props.file.id, () => {
  imgFailed.value = false
  vidFailed.value = false
})
function onImgError() {
  imgFailed.value = true
}
</script>
