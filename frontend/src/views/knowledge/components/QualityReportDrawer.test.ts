import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test, { type TestContext } from 'node:test'
import { compileScript, parse } from '@vue/compiler-sfc'
import * as vue from 'vue'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

type Report = {
  knowledge_id: string
  status: '' | 'pass' | 'warn' | 'fail' | 'unknown'
  score: number
  doc_type: string
  doc_type_source: string
  error_count: number
  warning_count: number
  checked_at: string
  issues: Array<{ code: string; severity: 'error' | 'warning'; category: string; message: string; suggestion?: string; line?: number }>
}

type ReadRequest = { id: string; resolve: (report: Report | null) => void; reject: (error: Error) => void }
type WriteRequest = { id: string; resolve: () => void; reject: (error: Error) => void }

const { descriptor } = parse(readFileSync(new URL('./QualityReportDrawer.vue', import.meta.url), 'utf8'))
const script = compileScript(descriptor, { id: 'quality-report-test' }).content
  .replace('__expose();', '')
  .replace('return __returned__', '__expose(__returned__); return __returned__')

const plain = <T>(value: T): T => JSON.parse(JSON.stringify(value))

function report(overrides: Partial<Report> = {}): Report {
  return {
    knowledge_id: 'doc',
    status: 'warn',
    score: 72,
    doc_type: 'spec',
    doc_type_source: 'model',
    error_count: 0,
    warning_count: 1,
    checked_at: '2026-12-04T10:00:00Z',
    issues: [
      { code: 'missing_heading', severity: 'warning', category: 'structure', message: '缺少一级标题', suggestion: '补充标题', line: 3 },
    ],
    ...overrides,
  }
}

/** 使用生产脚本和真实 Vue 生命周期；接口返回顺序由测试控制。 */
async function drawerFixture(
  t: TestContext,
  initial: Partial<{ visible: boolean; knowledgeId: string; canRecheck: boolean }> = {},
) {
  const f = fixture(t)
  const reads: ReadRequest[] = []
  const writes: WriteRequest[] = []
  const messages: { kind: string; message: unknown }[] = []
  const props = vue.reactive({ visible: false, knowledgeId: 'doc', canRecheck: true, ...initial })
  const compiled = f.evaluate(script, {
    vue,
    'vue-i18n': { useI18n: () => ({ t: (key: string) => key, te: () => false }) },
    'tdesign-vue-next': {
      MessagePlugin: Object.fromEntries(['success', 'error', 'warning', 'info'].map(kind => [
        kind, (message: unknown) => messages.push({ kind, message }),
      ])),
    },
    '@/api/knowledge-base': {
      getKnowledgeQuality: (id: string) => new Promise<Report | null>((resolve, reject) => {
        reads.push({ id, resolve, reject })
      }),
      recheckKnowledgeQuality: (id: string) => new Promise<void>((resolve, reject) => {
        writes.push({ id, resolve, reject })
      }),
    },
    '@/utils/knowledgeQuality': {
      qualityColor: () => 'warning',
      qualityI18nKey: (status: string) => (status === '' ? 'unchecked' : status),
      qualityIcon: () => 'error-circle',
    },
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
    vm, props, reads, writes, messages, close,
    async update(next: Partial<typeof props>) { Object.assign(props, next); await flush() },
    async resolveRead(request: ReadRequest, value: Report | null = report()) {
      assert.ok(request, '应已发出预期的报告查询')
      request.resolve(value)
      await flush()
    },
    async rejectRead(request: ReadRequest) {
      assert.ok(request)
      request.reject(new Error('synthetic read failure'))
      await flush()
    },
    async resolveWrite(request: WriteRequest) {
      assert.ok(request, '应已发出预期的重检请求')
      request.resolve()
      await flush()
    },
  }
}

for (const visible of [false, true]) {
  test(`初始 visible=${visible} 时只在可见状态加载一次`, async t => {
    const f = await drawerFixture(t, { visible })
    assert.equal(f.reads.length, visible ? 1 : 0)
    if (visible) {
      assert.equal(f.reads[0].id, 'doc')
      await f.resolveRead(f.reads[0])
      assert.equal(f.vm.loading, false)
      assert.equal(f.vm.report?.score, 72)
    }
  })
}

test('没有知识库 ID 时不加载；补齐 ID 后按新 ID 读取', async t => {
  const f = await drawerFixture(t, { visible: true, knowledgeId: '' })
  assert.equal(f.reads.length, 0)
  await f.update({ knowledgeId: 'doc-2' })
  assert.equal(f.reads.length, 1)
  assert.equal(f.reads[0].id, 'doc-2')
})

test('切换知识库后旧响应不能覆盖新报告', async t => {
  const f = await drawerFixture(t, { visible: true, knowledgeId: 'doc-a' })
  await f.update({ knowledgeId: 'doc-b' })
  assert.equal(f.reads.length, 2)
  // Newer request resolves first, then the stale one arrives late.
  await f.resolveRead(f.reads[1], report({ knowledge_id: 'doc-b', score: 88 }))
  await f.resolveRead(f.reads[0], report({ knowledge_id: 'doc-a', score: 10 }))
  assert.equal(f.vm.report?.knowledge_id, 'doc-b')
  assert.equal(f.vm.report?.score, 88)
})

test('空报告显示未检查状态且没有问题', async t => {
  const f = await drawerFixture(t, { visible: true })
  await f.resolveRead(f.reads[0], null)
  assert.equal(f.vm.report, null)
  assert.equal(f.vm.loading, false)
  assert.equal(f.vm.error, '')
})

test('加载失败记录错误并清空报告', async t => {
  const f = await drawerFixture(t, { visible: true })
  await f.rejectRead(f.reads[0])
  assert.equal(f.vm.report, null)
  assert.equal(f.vm.loading, false)
  assert.equal(f.vm.error, 'synthetic read failure')
})

test('问题按严重程度分组，且空分组不出现', async t => {
  const f = await drawerFixture(t, { visible: true })
  await f.resolveRead(f.reads[0], report({
    issues: [
      { code: 'a', severity: 'warning', category: 'structure', message: 'w1' },
      { code: 'b', severity: 'error', category: 'metadata', message: 'e1' },
      { code: 'c', severity: 'warning', category: 'link', message: 'w2' },
    ],
  }))
  const groups = plain(f.vm.groupedIssues)
  assert.deepEqual(groups.map((g: any) => g.severity), ['error', 'warning'])
  assert.equal(groups[0].issues.length, 1)
  assert.equal(groups[1].issues.length, 2)
})

test('未知类别回退为原始类别标识', async t => {
  const f = await drawerFixture(t, { visible: true })
  assert.equal(f.vm.categoryLabel('structure'), 'structure')
})

test('重检按钮仅在 canRecheck 时可用；重检成功后重新加载', async t => {
  const f = await drawerFixture(t, { visible: true, canRecheck: true })
  await f.resolveRead(f.reads[0], report())
  assert.equal(f.reads.length, 1)

  const pending = f.vm.onRecheck()
  assert.equal(f.writes.length, 1)
  assert.equal(f.writes[0].id, 'doc')
  await f.resolveWrite(f.writes[0])
  // A fresh read follows the recheck to pick up the new report.
  assert.equal(f.reads.length, 2)
  await f.resolveRead(f.reads[1], report({ status: 'pass', score: 100, issues: [] }))
  await pending
  assert.equal(f.vm.report?.status, 'pass')
  assert.equal(f.vm.rechecking, false)
})

test('没有重检权限时 onRecheck 不发请求', async t => {
  const f = await drawerFixture(t, { visible: true, canRecheck: false })
  await f.resolveRead(f.reads[0], report())
  await f.vm.onRecheck()
  assert.equal(f.writes.length, 0)
})

test('重检失败提示错误且不再加载', async t => {
  const f = await drawerFixture(t, { visible: true, canRecheck: true })
  await f.resolveRead(f.reads[0], report())
  const pending = f.vm.onRecheck()
  f.writes[0].reject(new Error('boom'))
  await pending
  await flush()
  assert.equal(f.reads.length, 1)
  assert.deepEqual(f.messages.map(m => m.kind), ['error'])
  assert.equal(f.vm.rechecking, false)
})
