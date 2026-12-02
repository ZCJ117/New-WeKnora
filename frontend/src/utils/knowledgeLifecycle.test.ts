import assert from 'node:assert/strict';
import test from 'node:test';

import { lifecycleColor, lifecycleI18nKey } from './knowledgeLifecycle';

test('lifecycleColor 映射五态', () => {
  assert.equal(lifecycleColor('active'), 'success');
  assert.equal(lifecycleColor('pending'), 'warning');
  assert.equal(lifecycleColor('expired'), 'default');
  assert.equal(lifecycleColor('historical'), 'primary');
  assert.equal(lifecycleColor('superseded'), 'default');
});

test('lifecycleI18nKey 直接返回状态值作为 key 后缀', () => {
  assert.equal(lifecycleI18nKey('active'), 'active');
  assert.equal(lifecycleI18nKey('expired'), 'expired');
});
