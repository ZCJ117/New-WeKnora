import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer, type ViteDevServer } from 'vite'
import { createPinia } from 'pinia'

let server: ViteDevServer
let useSituationalKnowledgeStore: typeof import('./situationalKnowledge').useSituationalKnowledgeStore

before(async () => {
  server = await createServer({
    configFile: false,
    plugins: [{
      name: 'stub-sks-api', enforce: 'pre',
      resolveId(id) { if (id.endsWith('/api/knowledge-base') || id.endsWith('/api/knowledge-base/index')) return '\0sks-api' },
      load(id) {
        if (id === '\0sks-api') {
          return `
            export const startSituationalSession = async () => ({ data: { session_id: 's1', status: 'active', turn_count: 1, max_turns: 5, can_finalize: false, messages: [{ role: 'assistant', content: 'q1', kind: 'question', turn: 1 }] } });
            export const answerSituationalQuestion = async () => ({ data: { session_id: 's1', status: 'completed', turn_count: 1, max_turns: 5, can_finalize: true, messages: [{ role: 'assistant', content: '情境判断知识提取完成', kind: 'notice', turn: 1 }] } });
            export const finalizeSituationalSession = async () => ({ data: { knowledge_id: 'gen-1', title: 'x情境判断知识' } });
            export const cancelSituationalSession = async () => ({});
            export const getSituationalSession = async () => ({ data: { session_id: 's1', status: 'active', turn_count: 1, max_turns: 5, can_finalize: false, messages: [{ role: 'assistant', content: 'q1', kind: 'question', turn: 1 }] } });
          `
        }
      },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: { alias: { '@': fileURLToPath(new URL('../', import.meta.url)) } },
    server: { middlewareMode: true, hmr: false }, appType: 'custom',
  })
  ;({ useSituationalKnowledgeStore } = await server.ssrLoadModule('/src/stores/situationalKnowledge.ts'))
})

after(async () => { await server?.close() })

// Pass an explicit pinia: the store is loaded through vite's own module graph,
// so setActivePinia from this file's pinia copy would not reach it (same
// convention as project.test.ts).
test('prompt then chooseYes opens dialog with first question', async () => {
  const s = useSituationalKnowledgeStore(createPinia())
  s.prompt({ kbId: 'kb1', knowledgeId: 'k1' })
  assert.equal(s.visible, true)
  assert.equal(s.step, 'prompt')
  await s.chooseYes()
  assert.equal(s.step, 'dialog')
  assert.equal(s.session?.messages[0].content, 'q1')
})

test('sendAnswer reaches completed and can_finalize', async () => {
  const s = useSituationalKnowledgeStore(createPinia())
  s.prompt({ kbId: 'kb1', knowledgeId: 'k1' })
  await s.chooseYes()
  await s.sendAnswer('因为历史原因')
  assert.equal(s.session?.status, 'completed')
  assert.equal(s.session?.can_finalize, true)
})

test('finalizeNow returns generated knowledge id', async () => {
  const s = useSituationalKnowledgeStore(createPinia())
  s.prompt({ kbId: 'kb1', knowledgeId: 'k1' })
  await s.chooseYes()
  const res: any = await s.finalizeNow()
  assert.equal(res.knowledge_id, 'gen-1')
})

test('chooseNo resets', () => {
  const s = useSituationalKnowledgeStore(createPinia())
  s.prompt({ kbId: 'kb1', knowledgeId: 'k1' })
  s.chooseNo()
  assert.equal(s.visible, false)
})

// A batch upload completes several docs at once; only the last prompt must not
// win. The first opens immediately and the rest wait their turn.
test('prompt queues while one is already visible', () => {
  const s = useSituationalKnowledgeStore(createPinia())
  s.prompt({ kbId: 'kb1', knowledgeId: 'k1' })
  s.prompt({ kbId: 'kb1', knowledgeId: 'k2' })
  assert.equal(s.visible, true)
  assert.equal(s.knowledgeId, 'k1')
  s.chooseNo()
  assert.equal(s.visible, true)
  assert.equal(s.knowledgeId, 'k2')
  s.chooseNo()
  assert.equal(s.visible, false)
})
