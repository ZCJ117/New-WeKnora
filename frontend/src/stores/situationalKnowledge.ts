import { defineStore } from 'pinia'
import {
  startSituationalSession,
  answerSituationalQuestion,
  finalizeSituationalSession,
  cancelSituationalSession,
  getSituationalSession,
  type SituationalSessionDTO,
} from '@/api/knowledge-base'

export interface SituationalPromptOptions {
  kbId: string
  knowledgeId: string
  title?: string
  folderPath?: string
}

// Pointer persisted to sessionStorage so a mid-dialog refresh can resume the
// conversation instead of silently losing it.
const POINTER_KEY = 'weknora:situational-session'

interface SituationalPointer {
  kbId: string
  knowledgeId: string
  sessionId: string
  title?: string
}

function readPointer(): SituationalPointer | null {
  if (typeof sessionStorage === 'undefined') return null
  try {
    const raw = sessionStorage.getItem(POINTER_KEY)
    return raw ? (JSON.parse(raw) as SituationalPointer) : null
  } catch {
    return null
  }
}

function writePointer(p: SituationalPointer | null): void {
  if (typeof sessionStorage === 'undefined') return
  try {
    if (p) sessionStorage.setItem(POINTER_KEY, JSON.stringify(p))
    else sessionStorage.removeItem(POINTER_KEY)
  } catch {
    /* storage unavailable — restore is best-effort */
  }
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
    // Pending prompts for docs that completed while a dialog/prompt was already
    // open (e.g. a batch upload). Consumed one at a time by _advance().
    queue: [] as SituationalPromptOptions[],
    // Increments each time a session is successfully finalized; the knowledge
    // list watches this to refresh even if a queued prompt opens immediately.
    generatedTick: 0,
  }),
  actions: {
    prompt(opts: SituationalPromptOptions) {
      // Never clobber an in-progress prompt/dialog — queue the new request.
      if (this.visible) {
        this.queue.push(opts)
        return
      }
      this._show(opts)
    },
    _show(opts: SituationalPromptOptions) {
      this.visible = true
      this.step = 'prompt'
      this.kbId = opts.kbId
      this.knowledgeId = opts.knowledgeId
      this.title = opts.title || ''
      this.session = null
      this.error = ''
    },
    _dismiss() {
      this.visible = false
      this.step = 'prompt'
      this.kbId = ''
      this.knowledgeId = ''
      this.title = ''
      this.session = null
      this.error = ''
    },
    // Close the current prompt/dialog and open the next queued one, if any.
    _advance() {
      this._dismiss()
      const next = this.queue.shift()
      if (next) this._show(next)
    },
    chooseNo() {
      this._advance()
    },
    async chooseYes() {
      this.loading = true
      this.error = ''
      try {
        const res: any = await startSituationalSession(this.kbId, this.knowledgeId)
        this.session = (res?.data as SituationalSessionDTO) || null
        this.step = 'dialog'
        if (this.session) {
          writePointer({
            kbId: this.kbId,
            knowledgeId: this.knowledgeId,
            sessionId: this.session.session_id,
            title: this.title,
          })
        }
      } catch (e: any) {
        // Stay on the prompt so the dialog can render the error; do not dismiss.
        this.error = e?.message || 'start failed'
      } finally {
        this.loading = false
      }
    },
    async sendAnswer(text: string): Promise<boolean> {
      if (!this.session) return false
      this.loading = true
      this.error = ''
      try {
        const res: any = await answerSituationalQuestion(
          this.kbId, this.knowledgeId, this.session.session_id, text,
        )
        this.session = (res?.data as SituationalSessionDTO) || this.session
        return true
      } catch (e: any) {
        this.error = e?.message || 'answer failed'
        return false
      } finally {
        this.loading = false
      }
    },
    async finalizeNow() {
      if (this.loading || !this.session) return null
      this.loading = true
      this.error = ''
      try {
        const res: any = await finalizeSituationalSession(
          this.kbId, this.knowledgeId, this.session.session_id,
        )
        writePointer(null)
        this.generatedTick++
        this._advance()
        return res?.data || null
      } catch (e: any) {
        // Keep the dialog open so the user can retry.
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
      writePointer(null)
      this._advance()
    },
    // Re-open a conversation that survived a page refresh. Best-effort: only
    // restores a session that the backend still considers active/completed.
    async restore() {
      const ptr = readPointer()
      if (!ptr?.sessionId) return
      try {
        const res: any = await getSituationalSession(ptr.kbId, ptr.knowledgeId, ptr.sessionId)
        const dto = (res?.data as SituationalSessionDTO) || null
        if (!dto || (dto.status !== 'active' && dto.status !== 'completed')) {
          writePointer(null)
          return
        }
        this.visible = true
        this.step = 'dialog'
        this.kbId = ptr.kbId
        this.knowledgeId = ptr.knowledgeId
        this.title = ptr.title || ''
        this.session = dto
        this.error = ''
      } catch {
        writePointer(null)
      }
    },
    reset() {
      writePointer(null)
      this.queue = []
      this._dismiss()
      this.loading = false
    },
  },
})
