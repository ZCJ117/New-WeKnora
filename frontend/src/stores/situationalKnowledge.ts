import { defineStore } from 'pinia'
import {
  startSituationalSession,
  answerSituationalQuestion,
  finalizeSituationalSession,
  cancelSituationalSession,
  type SituationalSessionDTO,
} from '@/api/knowledge-base'

export interface SituationalPromptOptions {
  kbId: string
  knowledgeId: string
  title?: string
  folderPath?: string
}

export const useSituationalKnowledgeStore = defineStore('situationalKnowledge', {
  state: () => ({
    visible: false,
    step: 'prompt' as 'prompt' | 'dialog',
    kbId: '',
    knowledgeId: '',
    title: '',
    session: null as SituationalSessionDTO | null,
    loading: false,
    error: '',
  }),
  actions: {
    prompt(opts: SituationalPromptOptions) {
      this.visible = true
      this.step = 'prompt'
      this.kbId = opts.kbId
      this.knowledgeId = opts.knowledgeId
      this.title = opts.title || ''
      this.session = null
      this.error = ''
    },
    chooseNo() {
      this.reset()
    },
    async chooseYes() {
      this.loading = true
      this.error = ''
      try {
        const res: any = await startSituationalSession(this.kbId, this.knowledgeId)
        this.session = (res?.data as SituationalSessionDTO) || null
        this.step = 'dialog'
      } catch (e: any) {
        this.error = e?.message || 'start failed'
        this.reset()
        throw e
      } finally {
        this.loading = false
      }
    },
    async sendAnswer(text: string) {
      if (!this.session) return
      this.loading = true
      this.error = ''
      try {
        const res: any = await answerSituationalQuestion(
          this.kbId, this.knowledgeId, this.session.session_id, text,
        )
        this.session = (res?.data as SituationalSessionDTO) || this.session
      } catch (e: any) {
        this.error = e?.message || 'answer failed'
      } finally {
        this.loading = false
      }
    },
    async finalizeNow() {
      if (!this.session) return null
      this.loading = true
      this.error = ''
      try {
        const res: any = await finalizeSituationalSession(
          this.kbId, this.knowledgeId, this.session.session_id,
        )
        return res?.data || null
      } catch (e: any) {
        this.error = e?.message || 'finalize failed'
        return null
      } finally {
        this.loading = false
      }
    },
    async cancel() {
      const sid = this.session?.session_id
      if (sid) {
        try { await cancelSituationalSession(this.kbId, this.knowledgeId, sid) } catch { /* ignore */ }
      }
      this.reset()
    },
    reset() {
      this.visible = false
      this.step = 'prompt'
      this.kbId = ''
      this.knowledgeId = ''
      this.title = ''
      this.session = null
      this.loading = false
      this.error = ''
    },
  },
})
