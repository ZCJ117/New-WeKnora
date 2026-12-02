<template>
  <div class="universal-doc-panel">
    <div class="universal-doc-toolbar">
      <KbUploadSourceDropdown
        :trigger-label="$t('universalDocs.addDocument')"
        trigger-icon="add"
        trigger-class="universal-add-btn"
        :include-url="false"
        :include-manual="false"
        :upload-label="$t('universalDocs.uploadDocument')"
        :upload-folder-label="$t('universalDocs.uploadFolder')"
        dropdown-trigger="hover"
        :tooltip="$t('universalDocs.addDocument')"
        @files="onFiles"
      />
    </div>

    <div v-if="loading" class="universal-doc-loading"><t-loading size="small" /></div>
    <div v-else-if="batches.length === 0" class="universal-doc-empty">
      {{ $t('universalDocs.empty') }}
    </div>
    <div v-else class="universal-doc-list">
      <div v-for="b in batches" :key="b.id" class="universal-doc-card">
        <div class="card-main">
          <div class="card-title">{{ b.display_name }}</div>
          <div class="card-meta">
            <span>{{ $t('universalDocs.docCount', { count: b.document_count }) }}</span>
            <span>·</span>
            <span>{{ $t('universalDocs.boundCount', { count: b.bound_kb_ids.length }) }}</span>
          </div>
        </div>
        <div class="card-actions">
          <t-button variant="text" size="small" @click="openBind(b)">
            {{ $t('universalDocs.effectiveKBs') }}
          </t-button>
          <t-button variant="text" size="small" theme="danger" @click="remove(b)">
            {{ $t('universalDocs.delete') }}
          </t-button>
        </div>
      </div>
    </div>

    <UniversalDocBindDialog
      v-model:visible="bindVisible"
      :batch-id="bindBatchId"
      :initial-kb-ids="bindInitialKbIds"
      @saved="reload"
    />
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import KbUploadSourceDropdown from './KbUploadSourceDropdown.vue'
import UniversalDocBindDialog from './UniversalDocBindDialog.vue'
import { describeUploadSelection } from './universalDocUpload'
import { useConfirmDelete } from '@/components/settings/useConfirmDelete'
import {
  listUniversalBatches, uploadUniversalFile, uploadUniversalFolder, deleteUniversalBatch,
  type UniversalDocBatchView,
} from '@/api/universal-docs'

defineProps<{ active: boolean }>()

const { t } = useI18n()
const confirmDelete = useConfirmDelete()

const batches = ref<UniversalDocBatchView[]>([])
const loading = ref(false)
const bindVisible = ref(false)
const bindBatchId = ref('')
const bindInitialKbIds = ref<string[]>([])

async function reload() {
  loading.value = true
  try {
    const res: any = await listUniversalBatches()
    batches.value = res?.data ?? []
  } finally {
    loading.value = false
  }
}

async function onFiles(files: File[]) {
  const sel = describeUploadSelection(files)
  if (sel.kind === 'none') return
  try {
    let res: any
    if (sel.kind === 'folder') {
      res = await uploadUniversalFolder(sel.files, sel.folderName)
    } else {
      res = await uploadUniversalFile(sel.file, sel.file.name)
    }
    MessagePlugin.success(t('universalDocs.uploaded'))
    await reload()
    openBind({ id: res?.data?.id, bound_kb_ids: [] } as any)
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('common.operationFailed'))
  }
}

function openBind(b: { id: string; bound_kb_ids: string[] }) {
  bindBatchId.value = b.id
  bindInitialKbIds.value = [...(b.bound_kb_ids ?? [])]
  bindVisible.value = true
}

function remove(b: UniversalDocBatchView) {
  confirmDelete({
    body: `${t('universalDocs.delete')}「${b.display_name}」?`,
    onConfirm: async () => {
      try {
        await deleteUniversalBatch(b.id)
        MessagePlugin.success(t('common.deleteSuccess'))
        await reload()
      } catch (e: any) {
        MessagePlugin.error(e?.message || t('common.deleteFailed'))
      }
    },
  })
}

reload()
</script>

<style scoped lang="less">
.universal-doc-panel { padding: 16px 0; }
.universal-doc-toolbar { display: flex; justify-content: flex-end; margin-bottom: 16px; }
.universal-doc-toolbar :deep(.universal-add-btn) {
  background: var(--td-brand-color);
  color: var(--td-text-color-anti);
}
.universal-doc-list { display: flex; flex-direction: column; gap: 12px; }
.universal-doc-card {
  display: flex; align-items: center; justify-content: space-between;
  padding: 12px 16px; border: 1px solid var(--td-component-stroke); border-radius: 8px;
}
.card-title { font-size: 14px; font-weight: 500; }
.card-meta { font-size: 12px; color: var(--td-text-color-secondary); margin-top: 4px; display: flex; gap: 6px; }
.universal-doc-empty { text-align: center; color: var(--td-text-color-placeholder); padding: 48px 0; }
</style>
