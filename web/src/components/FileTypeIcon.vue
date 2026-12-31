<template>
  <component :is="icon" :size="size" :stroke-width="1.7" class="fti" :class="'fti-' + kind" />
</template>

<script setup>
import { computed } from 'vue'
import {
  Folder, FileImage, FileVideo, FileAudio, FileText, FileCode, FileArchive, FileSpreadsheet, File, Presentation, BookText,
} from 'lucide-vue-next'
import { extOf, fileKind } from '../utils'

const props = defineProps({
  file: { type: Object, required: true },
  size: { type: [Number, String], default: 24 },
})

const kind = computed(() => {
  const k = fileKind(props.file)
  const ext = extOf(props.file.name)
  if (k === 'text') {
    if (['xls', 'xlsx'].includes(ext)) return 'sheet'
    if (['doc', 'rtf'].includes(ext)) return 'doc'
  }
  return k
})

const icon = computed(() => {
  switch (kind.value) {
    case 'dir': return Folder
    case 'image': return FileImage
    case 'video': return FileVideo
    case 'audio': return FileAudio
    case 'pdf': return BookText
    case 'docx': return FileText
    case 'doc': return FileText
    case 'pptx': return Presentation
    case 'sheet': return FileSpreadsheet
    case 'text': return FileCode
    case 'sheet': return FileSpreadsheet
    default: {
      const ext = extOf(props.file.name)
      if (['zip', 'rar', '7z', 'tar', 'gz', 'bz2', 'xz'].includes(ext)) return FileArchive
      return File
    }
  }
})
</script>
