<template>
  <div class="universal-doc-panel">
    <div class="universal-doc-toolbar">
      <div class="universal-doc-toolbar-left">
        <t-button v-if="activeFolder" variant="text" size="small" class="universal-back-btn" @click="backToBatches">
          <template #icon><t-icon name="chevron-left" /></template>
          {{ $t('universalDocs.backToAll') }}
        </t-button>
        <span v-if="activeFolder" class="universal-folder-name" :title="activeFolder.display_name">
          {{ activeFolder.display_name }}
        </span>
      </div>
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

    <!-- 批次列表：与「本空间」知识库同款小卡片 -->
    <template v-if="!activeFolder">
      <div v-if="loading" class="universal-doc-loading"><t-loading size="small" /></div>
      <div v-else-if="batches.length === 0" class="universal-doc-empty">
        {{ $t('universalDocs.empty') }}
      </div>
      <div v-else class="kb-card-wrap">
        <template v-for="(b, index) in visibleBatches.display" :key="b.id">
          <div v-if="index === visibleBatches.own.length && visibleBatches.shared.length > 0"
            class="universal-doc-section-title">
            {{ $t('universalDocs.fromSharedSection') }}
          </div>
          <div class="kb-card universal-card" role="link" tabindex="0"
            @click="openBatch(b)" @keydown.enter.self.prevent="openBatch(b)" @keydown.space.self.prevent="openBatch(b)">
          <div class="card-header">
            <span class="universal-card-avatar" :class="`is-${b.batch_kind}`">
              <t-icon :name="b.batch_kind === 'folder' ? 'folder' : 'file'" size="16px" />
            </span>
            <span class="card-title" :title="b.display_name">
              <span class="card-title-text">{{ b.display_name }}</span>
            </span>
            <t-popup :visible="openMenuId === b.id" @visible-change="(visible: boolean) => setOpenMenu(b.id, visible)"
              overlayClassName="card-more-popup" trigger="click" destroy-on-close placement="bottom-right">
              <button type="button" :aria-label="$t('common.expand')" class="more-wrap" @click.stop
                :class="{ 'active-more': openMenuId === b.id }" :aria-expanded="openMenuId === b.id" aria-haspopup="true">
                <t-icon name="ellipsis" size="16px" aria-hidden="true" />
              </button>
              <template #content>
                <div class="popup-menu" @click.stop>
                  <div class="popup-menu-item" @click.stop="downloadBatch(b)">
                    <t-icon class="menu-icon" name="download" />
                    <span>{{ $t('universalDocs.download') }}</span>
                  </div>
                  <template v-if="canManageUniversalBatch(b)">
                    <div class="popup-menu-item" @click.stop="openBind(b)">
                      <t-icon class="menu-icon" name="link" />
                      <span>{{ $t('universalDocs.effectiveKBs') }}</span>
                    </div>
                    <div class="popup-menu-item delete" @click.stop="remove(b)">
                      <t-icon class="menu-icon" name="delete" />
                      <span>{{ $t('universalDocs.delete') }}</span>
                    </div>
                  </template>
                </div>
              </template>
            </t-popup>
          </div>

          <div class="card-content">
            <div class="card-description">
              {{ $t('universalDocs.docCount', { count: b.document_count }) }}
              <template v-if="b.bound_kb_ids.length === 0">· {{ $t('universalDocs.unbound') }}</template>
            </div>
          </div>

          <div v-if="b.from_shared || b.creator_name" class="universal-card-people">
            <span v-if="b.from_shared" class="universal-shared-badge">
              <t-icon name="share" size="12px" />
              {{ $t('universalDocs.fromShared', { name: b.owner_tenant_name || '' }) }}
            </span>
            <span v-if="b.creator_name" class="universal-uploader">
              {{ $t('universalDocs.uploadedBy', { name: b.creator_name }) }}
            </span>
          </div>

          <div class="card-bottom">
            <div class="bottom-left">
              <div class="feature-badges">
                <t-tooltip :content="$t('universalDocs.docCount', { count: b.document_count })" placement="top">
                  <div class="feature-badge is-count">
                    <t-icon name="file" size="14px" />
                    <span class="badge-count">{{ b.document_count }}</span>
                  </div>
                </t-tooltip>
                <t-tooltip :content="$t('universalDocs.boundCount', { count: b.bound_kb_ids.length })" placement="top">
                  <div class="feature-badge is-count">
                    <t-icon name="link" size="14px" />
                    <span class="badge-count">{{ b.bound_kb_ids.length }}</span>
                  </div>
                </t-tooltip>
              </div>
            </div>
          </div>
          </div>
        </template>
      </div>
    </template>

    <!-- 文件夹内容：同样的小卡片，点开走「本空间」的文档预览 -->
    <template v-else>
      <div v-if="docsLoading" class="universal-doc-loading"><t-loading size="small" /></div>
      <div v-else-if="documents.length === 0" class="universal-doc-empty">
        {{ $t('universalDocs.folderEmpty') }}
      </div>
      <div v-else class="kb-card-wrap">
        <div v-for="doc in documents" :key="doc.id" class="kb-card universal-card" role="link" tabindex="0"
          @click="openPreview(doc)" @keydown.enter.self.prevent="openPreview(doc)"
          @keydown.space.self.prevent="openPreview(doc)">
          <div class="card-header">
            <span class="universal-card-avatar is-file">
              <t-icon :name="getFileIcon(doc)" size="16px" />
            </span>
            <span class="card-title" :title="doc.relative_path">
              <span class="card-title-text">{{ doc.file_name }}</span>
            </span>
          </div>

          <div class="card-content">
            <div class="card-description" :title="doc.relative_path">{{ doc.relative_path }}</div>
            <div v-if="doc.uploader_name" class="universal-uploader">
              {{ $t('universalDocs.uploadedBy', { name: doc.uploader_name }) }}
            </div>
          </div>

          <div class="card-bottom">
            <div class="bottom-left">
              <div class="feature-badges">
                <t-tooltip :content="parseStatusLabel(doc.parse_status)" placement="top">
                  <div class="feature-badge is-count">
                    <t-icon :name="parseStatusIcon(doc.parse_status)"
                      :class="{ 'is-spinning': isParseInFlight(doc.parse_status) }" size="14px" />
                    <span class="badge-count">{{ parseStatusLabel(doc.parse_status) }}</span>
                  </div>
                </t-tooltip>
                <div v-if="doc.file_type" class="feature-badge is-count">
                  <span class="badge-count">{{ String(doc.file_type).toUpperCase() }}</span>
                </div>
                <div v-if="formatFileSize(doc.file_size)" class="feature-badge is-count">
                  <span class="badge-count">{{ formatFileSize(doc.file_size) }}</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </template>

    <!-- 复用「本空间」的预览抽屉：同样的 details 结构与分页接口 -->
    <DocContent :visible="previewVisible" :details="details" :canEditKB="false" :canDownloadKB="false"
      @closeDoc="closePreview" @getDoc="getDoc" />

    <UniversalDocBindDialog v-model:visible="bindVisible" :batch-id="bindBatchId"
      :initial-kb-ids="bindInitialKbIds" @saved="reload" />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import KbUploadSourceDropdown from './KbUploadSourceDropdown.vue'
import UniversalDocBindDialog from './UniversalDocBindDialog.vue'
import DocContent from '@/components/doc-content.vue'
import useKnowledgeBase from '@/hooks/useKnowledgeBase'
import { describeUploadSelection } from './universalDocUpload'
import { canManageUniversalBatch, splitUniversalBatches } from './universalDocVisibility'
import { useConfirmDelete } from '@/components/settings/useConfirmDelete'
import { formatFileSize, getFileIcon } from '@/utils/files'
import { downKnowledgeDetails } from '@/api/knowledge-base'
import {
  listUniversalBatches, listUniversalBatchDocuments, uploadUniversalFile, uploadUniversalFolder,
  deleteUniversalBatch, downloadUniversalBatch,
  type UniversalDocBatchView, type UniversalDocDocumentView,
} from '@/api/universal-docs'

defineProps<{ active: boolean }>()

const { t } = useI18n()
const confirmDelete = useConfirmDelete()

// The preview path is the 本空间 one: the same hook that backs the KB document
// cards fills `details` from getKnowledgeDetails/getKnowledgeDetailsCon, and
// the same DocContent drawer renders it.
const { details, getCardDetails, getfDetails } = useKnowledgeBase()

const batches = ref<UniversalDocBatchView[]>([])
const visibleBatches = computed(() => splitUniversalBatches(batches.value))
const loading = ref(false)
const openMenuId = ref('')

const activeFolder = ref<UniversalDocBatchView | null>(null)
const documents = ref<UniversalDocDocumentView[]>([])
const docsLoading = ref(false)

const previewVisible = ref(false)

const bindVisible = ref(false)
const bindBatchId = ref('')
const bindInitialKbIds = ref<string[]>([])

const parseStatusI18nKeys: Record<string, string> = {
  pending: 'parseStatusPending',
  processing: 'parseStatusProcessing',
  completed: 'parseStatusCompleted',
  finalizing: 'parseStatusFinalizing',
  failed: 'parseStatusFailed',
  cancelled: 'parseStatusCancelled',
  draft: 'parseStatusDraft',
}

function parseStatusLabel(status?: string) {
  const key = status ? parseStatusI18nKeys[status] : ''
  return key ? t(`knowledgeBase.${key}`) : (status || '')
}

function isParseInFlight(status?: string) {
  return status === 'pending' || status === 'processing' || status === 'finalizing'
}

function parseStatusIcon(status?: string) {
  if (status === 'completed') return 'check-circle'
  if (status === 'failed' || status === 'cancelled') return 'close-circle'
  return 'loading'
}

async function reload() {
  loading.value = true
  try {
    const res: any = await listUniversalBatches()
    batches.value = res?.data ?? []
  } finally {
    loading.value = false
  }
}

function setOpenMenu(batchId: string, visible: boolean) {
  if (visible) {
    openMenuId.value = batchId
  } else if (openMenuId.value === batchId) {
    openMenuId.value = ''
  }
}

async function loadDocuments(batchId: string): Promise<UniversalDocDocumentView[]> {
  docsLoading.value = true
  try {
    const res: any = await listUniversalBatchDocuments(batchId)
    documents.value = res?.data ?? []
  } catch (e: any) {
    documents.value = []
    MessagePlugin.error(e?.message || t('common.operationFailed'))
  } finally {
    docsLoading.value = false
  }
  return documents.value
}

async function openBatch(b: UniversalDocBatchView) {
  if (b.batch_kind === 'folder') {
    activeFolder.value = b
    documents.value = []
    await loadDocuments(b.id)
    return
  }
  // A file batch opens the 本空间-style preview directly.
  const docs = await loadDocuments(b.id)
  if (docs.length === 0) {
    MessagePlugin.warning(t('universalDocs.emptyBatch'))
    return
  }
  openPreview(docs[0])
}

function backToBatches() {
  activeFolder.value = null
  documents.value = []
  closePreview()
}

function openPreview(doc: UniversalDocDocumentView) {
  getCardDetails({ id: doc.id, tags: [] })
  previewVisible.value = true
}

function closePreview() {
  previewVisible.value = false
}

function getDoc(page: number) {
  getfDetails(details.id, page)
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
    // Folder uploads skip files whose content already belongs to a live
    // universal entry, mirroring the 本空间 per-file tolerance.
    const skipped = Number(res?.data?.skipped_duplicates) || 0
    if (skipped > 0) {
      MessagePlugin.warning(t('universalDocs.uploadedSkipped', { count: skipped }))
    } else {
      MessagePlugin.success(t('universalDocs.uploaded'))
    }
    await reload()
    openBind({ id: res?.data?.id, bound_kb_ids: [] } as any)
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('common.operationFailed'))
  }
}

// Keep user-visible download names legal on Windows; the 本空间 download works
// the same way (client-side name, blob URL).
function safeDownloadName(name: string, fallback: string) {
  const cleaned = String(name || '')
    .replace(/[\\/:*?"<>|]/g, '_')
    .replace(/[\r\n\t]/g, '')
    .trim()
  return cleaned || fallback
}

function saveBlob(blob: Blob, fileName: string) {
  const objectUrl = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.style.display = 'none'
  link.href = objectUrl
  link.download = fileName
  document.body.appendChild(link)
  link.click()
  nextTick(() => {
    link.remove()
    URL.revokeObjectURL(objectUrl)
  })
}

// Mirrors the 本空间 download: a single document streams the original file
// as-is, a folder arrives as one ZIP produced by the batch-download helpers.
async function downloadBatch(b: UniversalDocBatchView) {
  openMenuId.value = ''
  try {
    if (b.batch_kind === 'folder') {
      const blob = await downloadUniversalBatch(b.id)
      saveBlob(blob, `${safeDownloadName(b.display_name, 'folder')}.zip`)
      return
    }
    const docId = b.document_ids?.[0]
    if (!docId) {
      MessagePlugin.warning(t('universalDocs.emptyBatch'))
      return
    }
    const blob = await downKnowledgeDetails(docId)
    saveBlob(blob, safeDownloadName(b.display_name, docId))
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('universalDocs.downloadFailed'))
  }
}

function openBind(b: { id: string; bound_kb_ids: string[] }) {
  openMenuId.value = ''
  bindBatchId.value = b.id
  bindInitialKbIds.value = [...(b.bound_kb_ids ?? [])]
  bindVisible.value = true
}

function remove(b: UniversalDocBatchView) {
  openMenuId.value = ''
  confirmDelete({
    body: `${t('universalDocs.delete')}「${b.display_name}」?`,
    onConfirm: async () => {
      try {
        await deleteUniversalBatch(b.id)
        MessagePlugin.success(t('common.deleteSuccess'))
        if (activeFolder.value?.id === b.id) {
          backToBatches()
        }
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
@import (reference) '@/components/css/resource-card.less';

.universal-doc-panel { padding: 16px 0; }

.universal-doc-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 16px;
}

.universal-doc-toolbar-left {
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

.universal-back-btn { flex-shrink: 0; color: var(--td-text-color-secondary); }

.universal-folder-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.universal-doc-toolbar :deep(.universal-add-btn) {
  background: var(--td-brand-color);
  color: var(--td-text-color-anti);
}

.kb-card-wrap {
  .resource-card-grid();
}

.kb-card {
  .resource-card();
  .resource-card-footer();
}

.universal-card-avatar {
  flex-shrink: 0;
  width: 28px;
  height: 28px;
  display: flex;
  align-items: center;
  justify-content: center;
  border-radius: var(--app-radius-sm);
  background: color-mix(in srgb, var(--td-brand-color) 8%, transparent);
  color: var(--td-brand-color);

  &.is-folder {
    background: color-mix(in srgb, var(--td-warning-color) 12%, transparent);
    color: var(--td-warning-color);
  }
}

.universal-doc-loading { padding: 48px 0; display: flex; justify-content: center; }
.universal-doc-empty { text-align: center; color: var(--td-text-color-placeholder); padding: 48px 0; }

.universal-doc-section-title {
  grid-column: 1 / -1;
  margin: 8px 0 -4px;
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.universal-card-people { display: flex; flex-direction: column; gap: 2px; margin-top: 4px; }

.universal-shared-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--app-text-sm);
  color: var(--td-brand-color);
}

.universal-uploader { font-size: var(--app-text-sm); color: var(--td-text-color-placeholder); }

.feature-badge .is-spinning { animation: universal-doc-spin 1s linear infinite; }

@keyframes universal-doc-spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}
</style>
