<template>
  <div class="project-selector">
    <t-select
      :value="selected"
      :options="options"
      :placeholder="$t('project.currentProject')"
      :loading="store.loading"
      filterable
      @change="onChange"
      @focus="onFocus"
    >
      <template #prefixIcon><t-icon name="folder" size="16px" /></template>
    </t-select>
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useProjectStore } from '@/stores/project'

const store = useProjectStore()
// 空选择用哨兵值表示「通用（无项目）」；null 在 t-select 里无法区分未选。
const selected = computed(() => store.currentProjectId ?? '__universal__')
const options = computed(() => [
  { label: '通用', value: '__universal__' },
  ...store.projects.map((p) => ({ label: p.name, value: p.id })),
])
function onChange(v: unknown) {
  const val = String(v ?? '')
  store.setCurrentProject(val === '__universal__' || val === '' ? null : val)
}
function onFocus() { if (store.projects.length === 0) store.fetchProjects() }
onMounted(() => store.fetchProjects())
</script>
<style scoped lang="less">
.project-selector { padding: 4px 8px; }
</style>
