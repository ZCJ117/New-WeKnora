import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

type Overview = {
  total: number
  checked: number
  unchecked: number
  pass: number
  warn: number
  fail: number
  pass_rate: number
  by_category: Record<string, number>
  top_issues: Array<{ name: string; count: number }>
  gate_mode: 'advisory' | 'enforce'
}

type Report = {
  knowledge_id: string
  status: string
  score: number
  doc_type: string
  doc_type_source: string
  error_count: number
  warning_count: number
  checked_at: string
  issues: unknown[]
}

type Pending<T> = { resolve: (value: T) => void; reject: (error: Error) => void }

const { descriptor } = parse(readFileSync(new URL('./QualityOverviewDrawer.vue', import.meta.url), 'utf8'))
const script = compileScript(descriptor, { id: 'quality-overview-test' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')

const plain = <T>(value: T): T => JSON.parse(JSON.stringify(value))

function overview(overrides: Partial<Overview> = {}): Overview {
  return {
    total: 10,
    checked: 8,
    unchecked: 2,
    pass: 5,
    warn: 2,
    fail: 1,
    pass_rate: 0.625,
    by_category: { structure: 3 },
    top_issues: [{ name: 'structure.missing_section', count: 4 }],
    gate_mode: 'advisory',
    ...overrides,
  }
}

function failDoc(overrides: Partial<Report> = {}): Report {
  return {
    knowledge_id: 'doc-fail',
    status: 'fail',
    score: 40,
    doc_type: 'how-to',
    doc_type_source: 'model',
    error_count: 2,
    warning_count: 1,
    checked_at: '2026-12-04T10:00:00Z',
    issues: [],
    ...overrides,
  }
}

async function drawerFixture(
  t: TestContext,
  initial: Partial<{ visible: boolean; kbId: string; canManage: boolean }> = {},
) {
  const f = fixture(t)
  const reads: Pending<Overview>[] = []
  const failReads: Pending<Report[]>[] = []
  const rechecks: { kbId: string; ids?: string[]; resolve: (v: { enqueued: number }) => void }[] = []
  const kbReads: Pending<any>[] = []
  const updates: Array<{ id: string; data: any }> = []
  const messages: { kind: string; message: unknown }[] = []
  const props = vue.reactive({ visible: false, kbId: 'kb', canManage: true, ...initial })
  const compiled = f.evaluate(script, {
    vue,
    'vue-i18n': {
      useI18n: () => ({
        t: (key: string, params?: any) => params ? `${key}:${JSON.stringify(params)}` : key,
        // Only the real issue codes resolve; unknown codes fall through.
        te: (key: string) => key === 'knowledgeBase.quality.issueCode.structure.missing_section',
      }),
    },
    'tdesign-vue-next': {
      MessagePlugin: Object.fromEntries(['success', 'error', 'warning', 'info'].map(kind => [
        kind, (message: unknown) => messages.push({ kind, message }),
      ])),
    },
    '@/api/knowledge-base': {
      batchQueryKnowledge: async () => ({ success: true, data: [] }),
      getKbQualityOverview: (_kbId: string) => new Promise<Overview>((resolve, reject) => reads.push({ resolve, reject })),
      listQualityReports: (_kbId: string, _params: unknown) => new Promise<Report[]>((resolve, reject) => failReads.push({ resolve, reject })),
      recheckKbQuality: (kbId: string, ids?: string[]) => new Promise<{ enqueued: number }>((resolve) => rechecks.push({ kbId, ids, resolve })),
      getKnowledgeBaseById: (_id: string) => new Promise<any>((resolve, reject) => kbReads.push({ resolve, reject })),
      updateKnowledgeBase: (id: string, data: any) => { updates.push({ id, data }); return Promise.resolve({}) },
      resolveQualityConfig: (raw?: any) => ({
        enabled: raw?.enabled ?? true,
        gate_mode: raw?.gate_mode === 'enforce' ? 'enforce' : 'advisory',
        required_metadata: Array.isArray(raw?.required_metadata) ? raw.required_metadata : [],
        required_sections: raw?.required_sections ?? {},
      }),
    },
    './QualityReportDrawer.vue': { default: { render: () => null } },
  })
  compiled.default.render = () => null
  const child = vue.ref<any>()
  const { close } = f.mount({
    setup: () => () => vue.h(compiled.default, {
      ...props,
      ref: child,
      'onUpdate:visible': (value: boolean) => { props.visible = value },
    }),
  })
  await flush()
  const vm = child.value
  return {
    vm, props, reads, failReads, rechecks, kbReads, updates, messages, close,
    async update(next: Partial<typeof props>) { Object.assign(props, next); await flush() },
    async resolveOverview(value: Overview) { assert.ok(reads[0]); reads.shift()!.resolve(value); await flush() },
    async resolveFails(value: Report[]) { assert.ok(failReads[0]); failReads.shift()!.resolve(value); await flush() },
    async resolveKb(value: any) { assert.ok(kbReads[0]); kbReads.shift()!.resolve({ data: value }); await flush() },
    async resolveRecheck(value: { enqueued: number }) { assert.ok(rechecks[0]); rechecks.shift()!.resolve(value); await flush() },
  }
}

test('可见时同时加载概览与待整改清单', async t => {
  const f = await drawerFixture(t, { visible: true })
  assert.equal(f.reads.length, 1)
  assert.equal(f.failReads.length, 1)
  await f.resolveOverview(overview())
  await f.resolveFails([failDoc()])
  assert.equal(f.vm.overview.pass_rate, 0.625)
  assert.equal(f.vm.failDocs.length, 1)
})

test('不可见时不加载', async t => {
  const f = await drawerFixture(t, { visible: false })
  assert.equal(f.reads.length, 0)
  assert.equal(f.failReads.length, 0)
})

test('状态分布按计数过滤并带本地化标签', async t => {
  const f = await drawerFixture(t, { visible: true })
  await f.resolveOverview(overview({ pass: 0, warn: 2, fail: 1 }))
  const dist = plain(f.vm.distribution)
  assert.deepEqual(dist.map((s: any) => s.status), ['warn', 'fail', 'unchecked'])
  assert.ok(dist[0].label.startsWith('knowledgeBase.quality.status.'))
})

test('高频问题名称本地化为中文（而非原始 code）', async t => {
  const f = await drawerFixture(t, { visible: true })
  await f.resolveOverview(overview({ top_issues: [{ name: 'structure.missing_section', count: 4 }] }))
  const label = f.vm.issueLabel('structure.missing_section')
  assert.equal(label, 'knowledgeBase.quality.issueCode.structure.missing_section')
  // Unknown code falls back to the raw code.
  assert.equal(f.vm.issueLabel('custom.unknown_code'), 'custom.unknown_code')
})

test('门禁模式切换发送完整 quality_config（保留其他字段）', async t => {
  const f = await drawerFixture(t, { visible: true })
  await f.resolveOverview(overview({ gate_mode: 'advisory' }))
  const pending = f.vm.onGateChange('enforce')
  await flush()
  await f.resolveKb({
    name: 'KB',
    description: 'd',
    chunking_config: { chunk_size: 512 },
    quality_config: { enabled: true, gate_mode: 'advisory', required_metadata: ['owner'], required_sections: { 'how-to': ['目标'] } },
  })
  await pending
  assert.equal(f.updates.length, 1)
  const qc = f.updates[0].data.config.quality_config
  assert.equal(qc.gate_mode, 'enforce')
  // Carry-forward: full object, not a partial patch.
  assert.equal(qc.enabled, true)
  assert.deepEqual(qc.required_metadata, ['owner'])
  assert.deepEqual(qc.required_sections, { 'how-to': ['目标'] })
  assert.deepEqual(f.updates[0].data.config.chunking_config, { chunk_size: 512 })
})

test('无管理权限时门禁与重检不发送请求', async t => {
  const f = await drawerFixture(t, { visible: true, canManage: false })
  await f.resolveOverview(overview())
  const gate = f.vm.onGateChange('enforce')
  await gate
  await f.vm.onRecheckAll()
  await f.vm.onRecheckRow('doc-fail')
  assert.equal(f.updates.length, 0)
  assert.equal(f.rechecks.length, 0)
})

test('全库重检入队后重新加载', async t => {
  const f = await drawerFixture(t, { visible: true })
  await f.resolveOverview(overview())
  await f.resolveFails([])
  void f.vm.onRecheckAll()
  await flush()
  assert.equal(f.rechecks[0].kbId, 'kb')
  assert.equal(f.rechecks[0].ids, undefined)
  await f.resolveRecheck({ enqueued: 8 })
  // A fresh overview + fail list follow the recheck.
  assert.equal(f.reads.length, 1)
  assert.equal(f.failReads.length, 1)
  await f.resolveOverview(overview())
  await f.resolveFails([])
})
