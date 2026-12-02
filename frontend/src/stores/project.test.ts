import assert from 'node:assert/strict'
import { after, before, beforeEach, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer, type ViteDevServer } from 'vite'
import { createPinia } from 'pinia'

let server: ViteDevServer
let useProjectStore: typeof import('./project').useProjectStore
const savedStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
const items = new Map<string, string>()

before(async () => {
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => items.set(key, value),
    removeItem: (key: string) => items.delete(key),
  } })
  server = await createServer({
    configFile: false,
    plugins: [{ name: 'stub-project-api', enforce: 'pre',
      resolveId(id) { if (id.endsWith('/api/projects')) return '\0proj-api' },
      load(id) {
        if (id === '\0proj-api') {
          return 'export const listProjects=async()=>({data:[]}); export const createProject=async()=>({}); export const getProject=async()=>({}); export const updateProject=async()=>({}); export const deleteProject=async()=>({});'
        }
      },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: { alias: { '@': fileURLToPath(new URL('../', import.meta.url)) } },
    server: { middlewareMode: true, hmr: false }, appType: 'custom',
  })
  ;({ useProjectStore } = await server.ssrLoadModule('/src/stores/project.ts'))
})

beforeEach(() => items.clear())

after(async () => {
  await server?.close()
  if (savedStorage) Object.defineProperty(globalThis, 'localStorage', savedStorage)
  else Reflect.deleteProperty(globalThis, 'localStorage')
})

test('setCurrentProject persists to localStorage and clear removes it', () => {
  const store = useProjectStore(createPinia())
  store.setCurrentProject('proj-9')
  assert.equal(store.currentProjectId, 'proj-9')
  assert.equal(items.get('weknora_current_project'), 'proj-9')

  store.setCurrentProject(null)
  assert.equal(store.currentProjectId, null)
  assert.equal(items.get('weknora_current_project'), undefined)
})

test('currentProject and projectNameById resolve from the loaded list', () => {
  const store = useProjectStore(createPinia())
  store.projects = [
    { id: 'p1', tenant_id: 1, name: 'Alpha' },
    { id: 'p2', tenant_id: 1, name: 'Beta' },
  ]
  store.setCurrentProject('p2')
  assert.deepEqual(store.currentProject, { id: 'p2', tenant_id: 1, name: 'Beta' })
  assert.equal(store.projectNameById('p1'), 'Alpha')
  assert.equal(store.projectNameById(null), '')
  assert.equal(store.projectNameById('missing'), '')
})

test('fetchProjects drops a persisted selection that no longer exists', async () => {
  const store = useProjectStore(createPinia())
  store.setCurrentProject('ghost')
  await store.fetchProjects()
  assert.deepEqual(store.projects, [])
  assert.equal(store.currentProjectId, null)
  assert.equal(items.get('weknora_current_project'), undefined)
})
