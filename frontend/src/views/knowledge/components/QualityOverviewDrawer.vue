<template>
  <t-drawer :visible="visible" :header="t('knowledgeBase.quality.overviewTitle')" size="560px"
    :footer="false" @update:visible="(v: boolean) => emit('update:visible', v)">
    <div v-if="loading" class="ov-loading"><t-loading /></div>

    <div v-else-if="error" class="ov-error">
      <span class="ov-error-text">{{ error }}</span>
      <t-button size="small" variant="text" @click="load">{{ t('common.retry') }}</t-button>
    </div>

    <div v-else-if="overview">
      <div class="ov-passrate">
        <span class="ov-big">{{ Math.round(overview.pass_rate * 100) }}%</span>
        <span>{{ t('knowledgeBase.quality.passRate') }}</span>
        <span class="ov-counts">
          {{ t('knowledgeBase.quality.checkedCount', { checked: overview.checked, total: overview.total }) }}
          <template v-if="overview.unchecked > 0">
            · {{ t('knowledgeBase.quality.uncheckedCount', { count: overview.unchecked }) }}
          </template>
        </span>
      </div>

      <div class="ov-dist" :title="t('knowledgeBase.quality.distribution')">
        <span v-for="seg in distribution" :key="seg.status" class="ov-seg"
          :style="{ flex: seg.count, background: seg.color }" :title="`${seg.label}: ${seg.count}`" />
        <span v-if="!distribution.length" class="ov-seg ov-seg--empty" />
      </div>
      <div class="ov-legend">
        <span v-for="seg in distribution" :key="seg.status" class="ov-legend-item">
          <span class="ov-dot" :style="{ background: seg.color }" />
          {{ seg.label }} {{ seg.count }}
        </span>
      </div>

      <div class="ov-actions">
        <span class="ov-gate-label">{{ t('knowledgeBase.quality.gateMode') }}</span>
        <t-radio-group v-model="gateMode" size="small" :disabled="!canManage || savingGate"
          @change="onGateChange">
          <t-radio value="advisory">{{ t('knowledgeBase.quality.gateAdvisory') }}</t-radio>
          <t-radio value="enforce">{{ t('knowledgeBase.quality.gateEnforce') }}</t-radio>
        </t-radio-group>
        <t-button size="small" theme="primary" variant="outline" :loading="rechecking"
          :disabled="!canManage" @click="onRecheckAll">
          {{ t('knowledgeBase.quality.recheckAll') }}
        </t-button>
      </div>

      <div class="ov-section">
        <div class="ov-title">{{ t('knowledgeBase.quality.topIssues') }}</div>
        <div v-for="issue in overview.top_issues" :key="issue.name" class="ov-row">
          <span class="ov-row-name">{{ issueLabel(issue.name) }}</span>
          <span class="ov-bar">
            <span class="ov-bar-fill" :style="{ width: issueWidth(issue.count) }" />
          </span>
          <span class="ov-row-count">{{ issue.count }}</span>
        </div>
        <div v-if="!overview.top_issues.length" class="ov-empty">{{ t('knowledgeBase.quality.noIssues') }}</div>
      </div>

      <div class="ov-section">
        <div class="ov-title">{{ t('knowledgeBase.quality.toFix') }}</div>
        <div v-if="failLoading" class="ov-empty"><t-loading size="small" /></div>
        <div v-else-if="!failDocs.length" class="ov-empty">{{ t('knowledgeBase.quality.toFixEmpty') }}</div>
        <div v-for="doc in failDocs" :key="doc.knowledge_id" class="ov-fail-row">
          <div class="ov-fail-main">
            <span class="ov-fail-id" :title="doc.knowledge_id">{{ docTitle(doc.knowledge_id) }}</span>
            <span class="ov-fail-meta">{{ t('knowledgeBase.quality.score') }} {{ doc.score }}
              · {{ doc.error_count + doc.warning_count }} {{ t('knowledgeBase.quality.issues') }}</span>
          </div>
          <div class="ov-fail-actions">
            <t-button size="small" variant="text" @click="openReport(doc.knowledge_id)">
              {{ t('knowledgeBase.quality.viewReport') }}
            </t-button>
            <t-button size="small" variant="text" theme="primary" :disabled="!canManage"
              :loading="recheckingId === doc.knowledge_id" @click="onRecheckRow(doc.knowledge_id)">
              {{ t('knowledgeBase.quality.recheck') }}
            </t-button>
          </div>
        </div>
      </div>
    </div>

    <!-- Reused per-document report drawer; opened from a fail-doc row. -->
    <QualityReportDrawer :visible="reportVisible" :knowledge-id="reportKnowledgeId"
      :can-recheck="canManage" @update:visible="reportVisible = $event" />
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import {
  batchQueryKnowledge,
  getKbQualityOverview,
  getKnowledgeBaseById,
  listQualityReports,
  recheckKbQuality,
  resolveQualityConfig,
  updateKnowledgeBase,
  type KbQualityOverview,
  type KnowledgeQualityReport,
} from '@/api/knowledge-base';
import QualityReportDrawer from './QualityReportDrawer.vue';

const props = withDefaults(defineProps<{
  visible: boolean;
  kbId: string;
  canManage?: boolean;
}>(), {
  canManage: true,
});

const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>();
const { t, te } = useI18n();

const loading = ref(false);
const error = ref('');
const overview = ref<KbQualityOverview | null>(null);

const failDocs = ref<KnowledgeQualityReport[]>([]);
const failLoading = ref(false);
// knowledge_id -> display name (title || file_name). Reports only carry the
// id, so names are resolved in one batch; unresolved ids fall back to the id.
const docTitles = ref<Record<string, string>>({});

function docTitle(id: string): string {
  return docTitles.value[id] || id;
}

const rechecking = ref(false);
const recheckingId = ref('');

const gateMode = ref<'advisory' | 'enforce'>('advisory');
const savingGate = ref(false);

const reportVisible = ref(false);
const reportKnowledgeId = ref('');

// Only the latest load may write state.
let requestSeq = 0;

const distribution = computed(() => {
  const o = overview.value;
  if (!o) return [];
  const segs = [
    { status: 'pass', count: o.pass, color: 'var(--td-success-color)' },
    { status: 'warn', count: o.warn, color: 'var(--td-warning-color)' },
    { status: 'fail', count: o.fail, color: 'var(--td-error-color)' },
  ].filter((s) => s.count > 0);
  // Unchecked docs (not yet evaluated) still belong in the bar's proportions.
  if (o.unchecked > 0) {
    segs.push({ status: 'unchecked', count: o.unchecked, color: 'var(--td-component-stroke)' });
  }
  return segs.map((s) => ({
    ...s,
    label: t(`knowledgeBase.quality.status.${s.status}`),
  }));
});

const maxIssueCount = computed(() =>
  Math.max(1, ...(overview.value?.top_issues ?? []).map((i) => i.count)),
);

function issueWidth(count: number): string {
  return `${Math.max(4, Math.round((count / maxIssueCount.value) * 100))}%`;
}

// Top-issue rows carry the raw issue code (e.g. structure.missing_section).
// Render a localized label when one exists; fall back to the code otherwise.
function issueLabel(code: string): string {
  const key = `knowledgeBase.quality.issueCode.${code}`;
  return te(key) ? t(key) : code;
}

async function load() {
  if (!props.kbId) return;
  const seq = ++requestSeq;
  loading.value = true;
  error.value = '';
  try {
    const data = await getKbQualityOverview(props.kbId);
    if (seq !== requestSeq) return;
    overview.value = data;
    gateMode.value = data.gate_mode === 'enforce' ? 'enforce' : 'advisory';
  } catch (err: any) {
    if (seq !== requestSeq) return;
    overview.value = null;
    error.value = err?.message || t('common.operationFailed');
  } finally {
    if (seq === requestSeq) loading.value = false;
  }
}

async function loadFailDocs() {
  if (!props.kbId) return;
  failLoading.value = true;
  try {
    const docs = await listQualityReports(props.kbId, { status: 'fail', limit: 50 });
    failDocs.value = docs;
    void resolveTitles(docs.map((d) => d.knowledge_id));
  } catch {
    failDocs.value = [];
  } finally {
    failLoading.value = false;
  }
}

async function resolveTitles(ids: string[]) {
  const missing = ids.filter((id) => !docTitles.value[id]);
  if (!missing.length) return;
  try {
    const query = missing.map((id) => `ids=${encodeURIComponent(id)}`).join('&');
    const res: any = await batchQueryKnowledge(query, props.kbId);
    if (!res?.success || !Array.isArray(res.data)) return;
    const next = { ...docTitles.value };
    for (const item of res.data) {
      const name = item?.title || item?.file_name;
      if (item?.id && name) next[item.id] = name;
    }
    docTitles.value = next;
  } catch {
    // Name lookup is best-effort; rows keep showing the id.
  }
}

async function onRecheckAll() {
  if (!props.canManage || !props.kbId || rechecking.value) return;
  rechecking.value = true;
  try {
    const { enqueued } = await recheckKbQuality(props.kbId);
    MessagePlugin.success(t('knowledgeBase.quality.enqueued', { count: enqueued }));
    await Promise.all([load(), loadFailDocs()]);
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('common.operationFailed'));
  } finally {
    rechecking.value = false;
  }
}

async function onRecheckRow(id: string) {
  if (!props.canManage || !props.kbId || recheckingId.value) return;
  recheckingId.value = id;
  try {
    const { enqueued } = await recheckKbQuality(props.kbId, [id]);
    MessagePlugin.success(t('knowledgeBase.quality.enqueued', { count: enqueued }));
    await Promise.all([load(), loadFailDocs()]);
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('common.operationFailed'));
  } finally {
    recheckingId.value = '';
  }
}

function openReport(id: string) {
  reportKnowledgeId.value = id;
  reportVisible.value = true;
}

// Gate mode is stored on the KB, so a change is a KB update. The backend
// replaces the whole quality_config when non-nil, so send every field
// (resolveQualityConfig fills defaults for a null/partial stored config).
// The existing chunking_config rides along so this narrow update does not
// reset the chunker to zero values (config != nil rewrites it server-side).
async function onGateChange(mode: string | number | boolean) {
  if (!props.canManage || !props.kbId) return;
  const next = mode === 'enforce' ? 'enforce' : 'advisory';
  const previous = overview.value?.gate_mode ?? 'advisory';
  if (next === previous) return;
  savingGate.value = true;
  try {
    const kb: any = (await getKnowledgeBaseById(props.kbId))?.data ?? {};
    await updateKnowledgeBase(props.kbId, {
      name: kb.name || '',
      description: kb.description || '',
      config: {
        chunking_config: kb.chunking_config,
        quality_config: { ...resolveQualityConfig(kb.quality_config), gate_mode: next },
      },
    });
    if (overview.value) overview.value.gate_mode = next;
    MessagePlugin.success(t('common.saveSuccess'));
  } catch (err: any) {
    gateMode.value = previous;
    MessagePlugin.error(err?.message || t('common.operationFailed'));
  } finally {
    savingGate.value = false;
  }
}

watch(
  () => [props.visible, props.kbId] as const,
  ([visible]) => {
    if (visible) {
      void load();
      void loadFailDocs();
    }
  },
  { immediate: true },
);
</script>

<style scoped>
.ov-loading {
  display: flex;
  justify-content: center;
  padding: 48px 0;
}

.ov-error {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 24px 0;
  color: var(--td-text-color-secondary);
}

.ov-error-text {
  flex: 1;
  font-size: var(--app-text-base);
}

.ov-passrate {
  display: flex;
  align-items: baseline;
  gap: 8px;
  margin-bottom: 12px;
  flex-wrap: wrap;
}

.ov-big {
  font-size: var(--app-text-4xl);
  font-weight: 700;
}

.ov-counts {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.ov-dist {
  display: flex;
  height: 10px;
  border-radius: var(--app-radius-xs);
  overflow: hidden;
  margin-bottom: 8px;
}

.ov-seg {
  height: 100%;
}

.ov-seg--empty {
  flex: 1;
  background: var(--td-component-stroke);
}

.ov-legend {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 16px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.ov-legend-item {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.ov-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
}

.ov-actions {
  display: flex;
  gap: 12px;
  align-items: center;
  margin-bottom: 16px;
  flex-wrap: wrap;
}

.ov-gate-label {
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
}

.ov-section {
  margin-bottom: 20px;
}

.ov-title {
  font-weight: 600;
  margin-bottom: 8px;
}

.ov-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 0;
  font-size: var(--app-text-md);
}

.ov-row-name {
  flex: 0 0 40%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ov-bar {
  flex: 1;
  height: 6px;
  border-radius: var(--app-radius-xs);
  background: var(--td-component-stroke);
  overflow: hidden;
}

.ov-bar-fill {
  display: block;
  height: 100%;
  background: var(--td-warning-color);
}

.ov-row-count {
  flex: 0 0 auto;
  min-width: 24px;
  text-align: right;
  color: var(--td-text-color-secondary);
}

.ov-fail-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 8px 0;
  border-top: 1px solid var(--td-component-stroke);
}

.ov-fail-main {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.ov-fail-id {
  font-size: var(--app-text-md);
  font-family: var(--app-font-family-mono, monospace);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ov-fail-meta {
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.ov-fail-actions {
  display: flex;
  flex-shrink: 0;
}

.ov-empty {
  color: var(--td-text-color-secondary);
  padding: 8px 0;
}
</style>
