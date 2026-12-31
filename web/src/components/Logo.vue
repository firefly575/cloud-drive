<template>
  <span class="ff-logo" :style="{ width: size + 'px', height: size + 'px' }" aria-hidden="true">
    <svg viewBox="0 0 64 64" fill="none">
      <path d="M28 33C21 24 12 25 5 31c8-1 13 2 17 8 2-3 4-4 6-6Z" fill="#e3a13b" fill-opacity=".32" />
      <path d="M36 33c7-9 16-8 23-2-8-1-13 2-17 8-2-3-4-4-6-6Z" fill="#e3a13b" fill-opacity=".32" />
      <circle cx="32" cy="32" r="13.5" fill="#e3a13b" />
      <circle cx="27.4" cy="27.2" r="3" fill="#ffffff" fill-opacity=".28" />
    </svg>
  </span>
</template>

<script setup>
defineProps({ size: { type: Number, default: 36 } })
</script>
