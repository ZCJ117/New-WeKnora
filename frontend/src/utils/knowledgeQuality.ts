import type { QualityStatus } from '@/api/knowledge-base';

/** TDesign theme token per quality status. */
export function qualityColor(status: QualityStatus): 'success' | 'warning' | 'danger' | 'default' {
  switch (status) {
    case 'pass': return 'success';
    case 'warn': return 'warning';
    case 'fail': return 'danger';
    default: return 'default';
  }
}

/** i18n key suffix under `knowledgeBase.quality.status.*`. */
export function qualityI18nKey(status: QualityStatus): string {
  return status === '' ? 'unchecked' : status;
}

/** TDesign icon name per quality status. */
export function qualityIcon(status: QualityStatus): string {
  switch (status) {
    case 'pass': return 'check-circle';
    case 'fail': return 'close-circle';
    case 'warn': return 'error-circle';
    default: return 'help-circle';
  }
}

/** Only checked, actionable states show a badge; '' and 'unknown' stay quiet. */
export function qualityVisible(status: QualityStatus): boolean {
  return status === 'pass' || status === 'warn' || status === 'fail';
}
