<template>
  <div class="project-list">
    <div class="header">
      <h2>{{ $t('project.title') }}</h2>
      <t-button theme="primary" @click="openCreate">{{ $t('project.create') }}</t-button>
    </div>
    <t-loading :loading="store.loading">
      <t-table row-key="id" :data="store.projects" :columns="columns" />
      <EmptyState v-if="!store.loading && store.projects.length === 0" icon="folder" :title="$t('project.empty')" />
    </t-loading>

    <t-dialog v-model:visible="dialogVisible" :header="editing ? $t('project.edit') : $t('project.create')" @confirm="onSubmit">
      <t-form label-align="top">
        <t-form-item :label="$t('project.name')"><t-input v-model="form.name" /></t-form-item>
        <t-form-item :label="$t('project.description')"><t-input v-model="form.description" /></t-form-item>
        <t-form-item :label="$t('project.color')"><t-input v-model="form.color" /></t-form-item>
      </t-form>
    </t-dialog>
  </div>
</template>
<script setup lang="ts">
import { h, ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { DialogPlugin, type PrimaryTableCol } from 'tdesign-vue-next'
import { useProjectStore } from '@/stores/project'
import EmptyState from '@/components/EmptyState.vue'

const { t } = useI18n()
const store = useProjectStore()
const dialogVisible = ref(false)
const editing = ref(false)
const editId = ref('')
const form = ref({ name: '', description: '', color: '' })

// 列标题随语言切换重算，避免切换语言后仍显示旧文案。
const columns = computed<PrimaryTableCol[]>(() => [
  { colKey: 'name', title: t('project.name') },
  { colKey: 'description', title: t('project.description') },
  {
    colKey: 'ops',
    title: t('project.ops'),
    cell: (_h, { row }) => [
      h('a', { onClick: () => openEdit(row) }, t('common.edit')),
      h('a', { style: 'margin-left:8px;color:var(--td-error-color)', onClick: () => confirmDelete(row) }, t('common.delete')),
    ],
  },
])

function openCreate() { editing.value = false; editId.value = ''; form.value = { name: '', description: '', color: '' }; dialogVisible.value = true }
function openEdit(row: any) { editing.value = true; editId.value = row.id; form.value = { name: row.name, description: row.description ?? '', color: row.color ?? '' }; dialogVisible.value = true }
async function onSubmit() {
  if (editing.value) await store.updateProject(editId.value, form.value)
  else await store.createProject(form.value)
  dialogVisible.value = false
}
function confirmDelete(row: any) {
  const dlg = DialogPlugin.confirm({
    header: t('project.deleteTitle'),
    body: t('project.deleteHint'), // 删除后该项目下的知识库将变为通用，不会被删除。
    onConfirm: async () => { await store.deleteProject(row.id); dlg.hide() },
  })
}
onMounted(() => store.fetchProjects())
</script>
<style scoped lang="less">
.project-list {
  padding: 24px;

  .header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 16px;

    h2 {
      margin: 0;
      font-size: var(--app-text-xl);
      font-weight: 600;
      color: var(--td-text-color-primary);
    }
  }
}
</style>
