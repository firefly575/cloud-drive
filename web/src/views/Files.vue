<template>
  <div class="page files-page">
    <div class="page-head hide-sm">
      <div>
        <h1>我的文件</h1>
        <p>支持拖拽上传、大文件断点续传、秒传与在线预览编辑。</p>
      </div>
    </div>
    <FileBrowser mode="normal" />
  </div>
</template>

<script setup>
import FileBrowser from '../components/FileBrowser.vue'
</script>
