<script setup lang="ts">
import { onMounted } from 'vue'
import SituationalPromptDialog from '@/views/knowledge/components/SituationalPromptDialog.vue'
import SituationalKnowledgeDialog from '@/views/knowledge/components/SituationalKnowledgeDialog.vue'
import { useSituationalKnowledgeStore } from '@/stores/situationalKnowledge'

const store = useSituationalKnowledgeStore()

// Resume an in-progress conversation that survived a page refresh.
onMounted(() => { void store.restore() })
</script>

<template>
  <SituationalPromptDialog />
  <SituationalKnowledgeDialog />
</template>
