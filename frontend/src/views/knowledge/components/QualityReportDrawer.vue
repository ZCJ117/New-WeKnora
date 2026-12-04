<template>
  <t-drawer
    v-model:visible="drawerVisible"
    :header="t('knowledgeBase.quality.reportTitle')"
    size="480px"
    :footer="false"
  >
    <div v-if="loading" class="q-loading"><t-loading /></div>

    <div v-else-if="error" class="q-error">
      <span class="q-error-text">{{ error }}</span>
      <t-button size="small" variant="text" @click="load">{{ t('common.retry') }}</t-button>
    </div>

    <div v-else-if="!report" class="q-empty">
      {{ t(`knowledgeBase.quality.status.${qualityI18nKey('')}`) }}
    </div>

    <div v-else class="q-body">
      <div class="q-header">
        <t-tag :theme="qualityColor(report.status)" variant="light">
          <template #icon>
            <t-icon :name="qualityIcon(report.status)" />
          </template>
          {{ t(`knowledgeBase.quality.status.${qualityI18nKey(report.status)}`) }}
        </t-tag>
        <span class="q-score">
          {{ t('knowledgeBase.quality.score') }}: <strong>{{ report.score }}</strong>
        </span>
        <span class="q-type">
          {{ t('knowledgeBase.quality.docType') }}: {{ report.doc_type }}
          ({{ t(`knowledgeBase.quality.docTypeSource.${report.doc_type_source || 'default'}`) }})
        </span>
        <span v-if="report.checked_at" class="q-time">
          {{ t('knowledgeBase.quality.checkedAt') }}: {{ formatCheckedAt(report.checked_at) }}
        </span>
      </div>

      <div v-if="!report.issues.length" class="q-empty">{{ t('knowledgeBase.quality.noIssues') }}</div>

      <div v-for="group in groupedIssues" :key="group.severity" class="q-group">
        <div class="q-group-title">
          <t-icon :name="group.severity === 'error' ? 'close-circle' : 'error-circle'" />
          <span>{{ t(`knowledgeBase.quality.severity.${group.severity}`) }}</span>
          <span class="q-group-count">{{ group.issues.length }}</span>
        </div>
        <div
          v-for="issue in group.issues"
          :key="`${issue.code}:${issue.line ?? 0}:${issue.message}`"
          class="q-issue"
        >
          <div class="q-issue-body">
            <div class="q-issue-msg">
              <t-tag size="small" variant="outline" class="q-cat">{{ categoryLabel(issue.category) }}</t-tag>
              <span>{{ issue.message }}</span>
              <span v-if="issue.line" class="q-line"> · L{{ issue.line }}</span>
            </div>
            <div v-if="issue.suggestion" class="q-issue-suggest">{{ issue.suggestion }}</div>
          </div>
        </div>
      </div>

      <t-button
        v-if="canRecheck"
        theme="primary"
        variant="outline"
        class="q-recheck"
        :loading="rechecking"
        @click="onRecheck"
      >
        {{ t('knowledgeBase.quality.recheck') }}
      </t-button>
    </div>
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { MessagePlugin } from 'tdesign-vue-next';
import {
  getKnowledgeQuality,
  recheckKnowledgeQuality,
  type KnowledgeQualityReport,
  type QualityIssue,
} from '@/api/knowledge-base';
import { qualityColor, qualityI18nKey, qualityIcon } from '@/utils/knowledgeQuality';

// `canRecheck` gates the recheck button on Editor+ (spec §6.3: single-document
// recheck = Editor/Contributor). It defaults to true so the drawer stays usable
// standalone; KnowledgeBase.vue passes its own edit permission.
const props = withDefaults(defineProps<{
  visible: boolean;
  knowledgeId: string;
  canRecheck?: boolean;
}>(), {
  canRecheck: true,
});

const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>();

const { t, te } = useI18n();

const drawerVisible = computed({
  get: () => props.visible,
  set: (value: boolean) => emit('update:visible', value),
});

const loading = ref(false);
const rechecking = ref(false);
const error = ref('');
const report = ref<KnowledgeQualityReport | null>(null);

// Only the latest load may write state; a slow response for a previous document
// must not overwrite the report of the one now open.
let requestSeq = 0;

const groupedIssues = computed<Array<{ severity: 'error' | 'warning'; issues: QualityIssue[] }>>(() => {
  const groups: Record<'error' | 'warning', QualityIssue[]> = { error: [], warning: [] };
  for (const issue of report.value?.issues ?? []) {
    const bucket = issue.severity === 'error' ? groups.error : groups.warning;
    bucket.push(issue);
  }
  return (['error', 'warning'] as const)
    .filter((severity) => groups[severity].length > 0)
    .map((severity) => ({ severity, issues: groups[severity] }));
});

function categoryLabel(category: string): string {
  const key = `knowledgeBase.quality.category.${category}`;
  return te(key) ? t(key) : category;
}

function formatCheckedAt(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString();
}

async function load() {
  const id = props.knowledgeId;
  if (!id) {
    report.value = null;
    return;
  }
  const seq = ++requestSeq;
  loading.value = true;
  error.value = '';
  try {
    const data = await getKnowledgeQuality(id);
    if (seq !== requestSeq) return;
    report.value = data;
  } catch (err: any) {
    if (seq !== requestSeq) return;
    report.value = null;
    error.value = err?.message || t('common.operationFailed');
  } finally {
    if (seq === requestSeq) loading.value = false;
  }
}

async function onRecheck() {
  if (!props.canRecheck || !props.knowledgeId || rechecking.value) return;
  const id = props.knowledgeId;
  rechecking.value = true;
  try {
    await recheckKnowledgeQuality(id);
    // The server enqueues evaluation; reload to pick up the report it has now.
    if (props.knowledgeId === id) await load();
  } catch (err: any) {
    MessagePlugin.error(err?.message || t('common.operationFailed'));
  } finally {
    rechecking.value = false;
  }
}

watch(
  () => [props.visible, props.knowledgeId] as const,
  ([visible, id]) => {
    if (visible && id) void load();
  },
  { immediate: true },
);
</script>

<style scoped>
.q-loading {
  display: flex;
  justify-content: center;
  padding: 48px 0;
}

.q-error {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 24px 0;
  color: var(--td-text-color-secondary);
}

.q-error-text {
  flex: 1;
  font-size: var(--app-text-base);
}

.q-header {
  display: flex;
  gap: 12px;
  align-items: center;
  margin-bottom: 16px;
  flex-wrap: wrap;
}

.q-score strong {
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.q-type,
.q-time {
  font-size: var(--app-text-md);
  color: var(--td-text-color-secondary);
}

.q-group-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
  margin: 12px 0 6px;
}

.q-group-count {
  font-size: var(--app-text-sm);
  font-weight: 400;
  color: var(--td-text-color-placeholder);
}

.q-issue {
  display: flex;
  gap: 8px;
  padding: 6px 0;
  border-top: 1px solid var(--td-component-stroke);
}

.q-issue-body {
  flex: 1;
  min-width: 0;
}

.q-issue-msg {
  display: flex;
  align-items: baseline;
  gap: 6px;
  font-size: var(--app-text-base);
  word-break: break-word;
}

.q-cat {
  flex-shrink: 0;
}

.q-line {
  flex-shrink: 0;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-placeholder);
}

.q-issue-suggest {
  margin-top: 2px;
  font-size: var(--app-text-sm);
  color: var(--td-text-color-secondary);
}

.q-empty {
  color: var(--td-text-color-secondary);
  padding: 24px 0;
}

.q-recheck {
  margin-top: 16px;
}
</style>
