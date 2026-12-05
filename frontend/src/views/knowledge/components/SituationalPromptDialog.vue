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
    :footer="false"
    :close-on-overlay-click="false"
    @close="store.chooseNo"
  >
    <div v-if="store.error" class="situational-prompt__error">{{ store.error }}</div>
    <div class="situational-prompt__actions">
      <t-button theme="default" :disabled="store.loading" @click="store.chooseNo">{{ t('knowledgeBase.situational.no') }}</t-button>
      <t-button theme="primary" :loading="store.loading" :disabled="store.loading" @click="store.chooseYes">
        {{ t('knowledgeBase.situational.yes') }}
      </t-button>
    </div>
  </t-dialog>
</template>

<style scoped>
.situational-prompt__error {
  color: var(--td-error-color);
  font-size: var(--app-text-sm);
  margin-bottom: 8px;
}
.situational-prompt__actions {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}
</style>
