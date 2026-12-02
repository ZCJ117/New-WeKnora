<template>
  <div class="universal-doc-panel">
    <div class="universal-doc-empty">{{ $t('listSpaceSidebar.universal') }}</div>
  </div>
</template>

<script setup lang="ts">
defineProps<{ active: boolean }>()
</script>
