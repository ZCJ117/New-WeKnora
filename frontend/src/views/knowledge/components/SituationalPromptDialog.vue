<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useSituationalKnowledgeStore } from '@/stores/situationalKnowledge'

const { t } = useI18n()
const store = useSituationalKnowledgeStore()
</script>

<template>
  <t-dialog
    :visible="store.visible && store.step === 'prompt'"
    :header="t('knowledgeBase.situational.promptTitle')"
    width="420px"
    :close-on-overlay-click="false"
    @close="store.chooseNo"
  >
    <div class="situational-prompt__actions">
      <t-button theme="default" @click="store.chooseNo">{{ t('knowledgeBase.situational.no') }}</t-button>
      <t-button theme="primary" :loading="store.loading" @click="store.chooseYes">
        {{ t('knowledgeBase.situational.yes') }}
      </t-button>
    </div>
  </t-dialog>
</template>

<style scoped>
.situational-prompt__actions {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}
</style>
