<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { useSituationalKnowledgeStore } from '@/stores/situationalKnowledge'

const { t } = useI18n()
const store = useSituationalKnowledgeStore()
const input = ref('')
const scroller = ref<HTMLElement | null>(null)

const visible = computed({
  get: () => store.visible && store.step === 'dialog',
  set: (v: boolean) => { if (!v) store.cancel() },
})

const messages = computed(() => store.session?.messages || [])
const isActive = computed(() => store.session?.status === 'active')
const canConfirm = computed(() => store.session?.can_finalize === true)
const hasAnswer = computed(() => messages.value.some(m => m.kind === 'answer'))

watch(messages, async () => {
  await nextTick()
  if (scroller.value) scroller.value.scrollTop = scroller.value.scrollHeight
}, { deep: true })

const send = async () => {
  const text = input.value.trim()
  if (!text || store.loading) return
  // Clear the box only once the answer is safely accepted; on failure the text
  // stays so the user can retry without retyping.
  const ok = await store.sendAnswer(text)
  if (ok) input.value = ''
}

const confirm = async () => {
  // finalizeNow() advances/closes the store on success; on failure the dialog
  // stays open so the user can retry.
  const res: any = await store.finalizeNow()
  if (res) {
    MessagePlugin.success(t('knowledgeBase.situational.success'))
  } else if (store.error) {
    MessagePlugin.error(t('knowledgeBase.situational.error'))
  }
}

const close = async () => {
  await store.cancel()
}
</script>

<template>
  <t-dialog
    v-model:visible="visible"
    :header="t('knowledgeBase.situational.dialogTitle')"
    width="760px"
    :close-on-overlay-click="false"
    :footer="false"
    @close="close"
  >
    <div ref="scroller" class="situational-chat">
      <div
        v-for="(m, i) in messages"
        :key="i"
        class="situational-chat__row"
        :class="`situational-chat__row--${m.role}`"
      >
        <div class="situational-chat__bubble" :class="{ 'is-notice': m.kind === 'notice' }">
          {{ m.content }}
        </div>
      </div>
      <div v-if="store.error" class="situational-chat__error">{{ store.error }}</div>
    </div>

    <div class="situational-chat__input">
      <t-textarea
        v-model="input"
        :placeholder="t('knowledgeBase.situational.inputPlaceholder')"
        :autosize="{ minRows: 3, maxRows: 8 }"
        :disabled="!isActive || store.loading"
        @keydown.enter.exact.prevent="send"
      />
      <t-button theme="primary" :loading="store.loading" :disabled="!isActive || store.loading" @click="send">
        {{ t('knowledgeBase.situational.send') }}
      </t-button>
    </div>

    <div class="situational-chat__footer">
      <t-button theme="default" variant="outline" @click="close">
        {{ t('knowledgeBase.situational.cancel') }}
      </t-button>
      <t-button
        v-if="isActive && hasAnswer"
        theme="default"
        :loading="store.loading"
        :disabled="store.loading"
        @click="confirm"
      >
        {{ t('knowledgeBase.situational.endAndGenerate') }}
      </t-button>
      <t-button theme="primary" :disabled="!canConfirm || store.loading" :loading="store.loading" @click="confirm">
        {{ t('knowledgeBase.situational.confirm') }}
      </t-button>
    </div>
  </t-dialog>
</template>

<style scoped>
.situational-chat { max-height: 520px; min-height: 240px; overflow-y: auto; padding: 4px; }
.situational-chat__row { display: flex; margin: 8px 0; }
.situational-chat__row--user { justify-content: flex-end; }
.situational-chat__bubble {
  max-width: 80%; padding: 8px 12px; border-radius: 8px;
  background: var(--td-bg-color-component); white-space: pre-wrap; line-height: 1.5;
}
.situational-chat__row--user .situational-chat__bubble { background: var(--td-brand-color-light); }
.situational-chat__bubble.is-notice { background: var(--td-success-color-light); color: var(--td-success-color); }
.situational-chat__error { color: var(--td-error-color); font-size: var(--app-text-sm); margin-top: 8px; }
.situational-chat__input { display: flex; gap: 8px; margin-top: 12px; align-items: flex-end; }
.situational-chat__input :deep(.t-textarea) { flex: 1; }
.situational-chat__footer { display: flex; justify-content: flex-end; gap: 8px; margin-top: 12px; }
</style>
