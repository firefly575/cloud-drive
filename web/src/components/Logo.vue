<template>
  <span class="ff-logo" :style="{ width: size + 'px', height: size + 'px' }" aria-hidden="true">
    <svg viewBox="0 0 64 64" fill="none">
      <defs>
        <radialGradient id="ffOrb" cx="0" cy="0" r="1" gradientUnits="userSpaceOnUse" gradientTransform="translate(25 24) rotate(48) scale(26)">
          <stop offset="0" stop-color="#fff7d6" />
          <stop offset="0.45" stop-color="#ffc247" />
          <stop offset="1" stop-color="#e57d00" />
        </radialGradient>
        <radialGradient id="ffGlow" cx="0" cy="0" r="1" gradientUnits="userSpaceOnUse" gradientTransform="translate(32 32) rotate(90) scale(31)">
          <stop offset="0" stop-color="#ffb020" stop-opacity=".55" />
          <stop offset="1" stop-color="#ffb020" stop-opacity="0" />
        </radialGradient>
        <linearGradient id="ffWing" x1="8" y1="26" x2="30" y2="42" gradientUnits="userSpaceOnUse">
          <stop offset="0" stop-color="#ffe08a" stop-opacity=".85" />
          <stop offset="1" stop-color="#ffb020" stop-opacity=".15" />
        </linearGradient>
      </defs>
      <circle cx="32" cy="32" r="31" fill="url(#ffGlow)" />
      <path d="M28 33C21 24 12 25 5 31c8-1 13 2 17 8 2-3 4-4 6-6Z" fill="url(#ffWing)" />
      <path d="M36 33c7-9 16-8 23-2-8-1-13 2-17 8-2-3-4-4-6-6Z" fill="url(#ffWing)" />
      <circle cx="32" cy="32" r="13.5" fill="url(#ffOrb)" />
      <circle cx="27.4" cy="27.2" r="3.4" fill="#fffbe8" fill-opacity=".72" />
      <circle cx="13" cy="15" r="1.6" fill="#ffe6a6" />
      <circle cx="51" cy="20" r="1.2" fill="#ffe6a6" fill-opacity=".8" />
      <circle cx="46" cy="48" r="1.3" fill="#ffe6a6" fill-opacity=".65" />
    </svg>
  </span>
</template>

<script setup>
defineProps({ size: { type: Number, default: 36 } })
</script>
