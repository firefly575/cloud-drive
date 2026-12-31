<template>
  <div class="page trash-page">
    <div class="page-head hide-sm">
      <div>
        <h1>回收站</h1>
        <p>删除的文件会先进入回收站，可随时还原；永久删除后服务器上的数据会被立即移除。</p>
      </div>
    </div>
    <FileBrowser mode="trash" />
  </div>
</template>

<script setup>
import FileBrowser from '../components/FileBrowser.vue'
</script>
