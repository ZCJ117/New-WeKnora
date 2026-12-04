import assert from 'node:assert/strict';
import test from 'node:test';

import { qualityColor, qualityI18nKey, qualityIcon, qualityVisible } from './knowledgeQuality.ts';

test('qualityColor 映射状态', () => {
  assert.equal(qualityColor('pass'), 'success');
  assert.equal(qualityColor('warn'), 'warning');
  assert.equal(qualityColor('fail'), 'danger');
  assert.equal(qualityColor('unknown'), 'default');
  assert.equal(qualityColor(''), 'default');
});

test('qualityI18nKey 返回状态作为 key', () => {
  assert.equal(qualityI18nKey('fail'), 'fail');
});

test('qualityIcon 映射图标名', () => {
  assert.equal(qualityIcon('pass'), 'check-circle');
  assert.equal(qualityIcon('fail'), 'close-circle');
  assert.equal(qualityIcon('warn'), 'error-circle');
});

test('qualityVisible 未检查不显示', () => {
  assert.equal(qualityVisible(''), false);
  assert.equal(qualityVisible('unknown'), false);
  assert.equal(qualityVisible('pass'), true);
  assert.equal(qualityVisible('fail'), true);
});
