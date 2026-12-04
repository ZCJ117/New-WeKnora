import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const editor = readFileSync(new URL('../views/agent/AgentEditorModal.vue', import.meta.url), 'utf8')
const modeApi = readFileSync(new URL('../api/agent/index.ts', import.meta.url), 'utf8')
const locales = ['en-US', 'zh-CN', 'ko-KR', 'ja-JP'].map(locale => ({
  locale,
  source: readFileSync(new URL(`../i18n/locales/${locale}/agent.ts`, import.meta.url), 'utf8'),
}))

test('the editor offers the deep-retrieval mode', () => {
  assert.match(editor, /value="deep-retrieval"/)
  assert.match(editor, /agent\.editor\.deepDesc/)
  assert.match(modeApi, /'deep-retrieval'/)
})

test('deep mode hides smart-reasoning-only sections', () => {
  assert.match(editor, /currentSection === 'tools' && isSmartReasoningMode/)
  assert.match(editor, /currentSection === 'mcp' && isSmartReasoningMode/)
  assert.match(editor, /currentSection === 'skills' && isSmartReasoningMode/)
})

test('deep mode labels exist in all four locales', () => {
  for (const { locale, source } of locales) {
    assert.match(source, /deep:\s*'/, `${locale} is missing agent.type.deep`)
    assert.match(source, /deepDesc:/, `${locale} is missing agent.editor.deepDesc`)
  }
})
