import type { LifecycleStatus } from '@/api/knowledge-base';

/** TDesign theme token per lifecycle status. */
export function lifecycleColor(status: LifecycleStatus): 'success' | 'warning' | 'default' | 'primary' {
  switch (status) {
    case 'active': return 'success';
    case 'pending': return 'warning';
    case 'historical': return 'primary';
    case 'expired': return 'default';
    case 'superseded': return 'default';
    default: return 'default';
  }
}

/** i18n key suffix under `knowledgeBase.lifecycle.*`. */
export function lifecycleI18nKey(status: LifecycleStatus): string {
  return status;
}
