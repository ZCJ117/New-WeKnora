<template>
  <t-dialog
    :visible="visible"
    :header="$t('universalDocs.bindTitle')"
    width="520px"
    :confirm-btn="{ content: $t('common.confirm'), theme: 'primary', loading: saving }"
    :cancel-btn="{ content: $t('common.cancel') }"
    @confirm="onConfirm"
    @cancel="close"
    @update:visible="(v: boolean) => { if (!v) close() }"
  >
    <div class="bind-hint">{{ $t('universalDocs.bindHint') }}</div>
    <div v-if="loading" class="bind-loading"><t-loading size="small" /></div>
    <div v-else class="bind-list">
      <label v-for="kb in kbs" :key="kb.id" class="bind-row">
        <t-checkbox :checked="selected.includes(kb.id)" @change="(v: boolean) => toggle(kb.id, v)" />
        <span class="bind-name">{{ kb.name }}</span>
        <span v-if="kb.orgName" class="bind-org">{{ kb.orgName }}</span>
      </label>
      <div v-if="kbs.length === 0" class="bind-empty">{{ $t('universalDocs.empty') }}</div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { listKnowledgeBases } from '@/api/knowledge-base/index'
import { setUniversalBindings } from '@/api/universal-docs'
import { useOrganizationStore } from '@/stores/organization'
import { mergeBindableKbs, type BindableKB } from './universalDocBindSources'

const props = defineProps<{ visible: boolean; batchId: string; initialKbIds: string[] }>()
const emit = defineEmits<{ 'update:visible': [boolean]; saved: [] }>()

const { t } = useI18n()

const orgStore = useOrganizationStore()
const kbs = ref<BindableKB[]>([])
const selected = ref<string[]>([])
const loading = ref(false)
const saving = ref(false)

async function load() {
  loading.value = true
  try {
    const res: any = await listKnowledgeBases()
    await orgStore.fetchSharedKnowledgeBases().catch(() => [])
    kbs.value = mergeBindableKbs(res?.data ?? [], orgStore.sharedKnowledgeBases ?? [])
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('common.operationFailed'))
  } finally {
    loading.value = false
  }
}

watch(() => props.visible, (v) => {
  if (v) {
    selected.value = [...props.initialKbIds]
    load()
  }
})

function toggle(id: string, checked: boolean) {
  if (checked) {
    if (!selected.value.includes(id)) selected.value.push(id)
  } else {
    selected.value = selected.value.filter(x => x !== id)
  }
}

function close() {
  emit('update:visible', false)
}

async function onConfirm() {
  saving.value = true
  try {
    await setUniversalBindings(props.batchId, selected.value)
    MessagePlugin.success(t('common.saveSuccess'))
    emit('saved')
    close()
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('common.saveFailed'))
  } finally {
    saving.value = false
  }
}
</script>

<style scoped lang="less">
.bind-hint { color: var(--td-text-color-secondary); font-size: 12px; margin-bottom: 12px; }
.bind-list { max-height: 360px; overflow-y: auto; }
.bind-row { display: flex; align-items: center; gap: 8px; padding: 6px 0; cursor: pointer; }
.bind-name { font-size: 14px; }
.bind-org { font-size: var(--app-text-sm); color: var(--td-text-color-placeholder); margin-left: 4px; }
.bind-empty { color: var(--td-text-color-placeholder); text-align: center; padding: 24px 0; }
</style>
