import test from 'node:test';
import assert from 'node:assert/strict';
import { currentWorkshop, relatedToWorkshop, workshopIds, publicSkillTags, withWorkshopTags, scopeSkillCatalog } from '../web/src/features/integrations/workshopScope.ts';

test('each embedded workshop resolves from its product route', () => {
  for (const id of ['visual-workshop', 'video-editor', 'presentation-workshop', 'thought-workshop', 'galgame-workshop', 'audio-annotation']) {
    assert.equal(currentWorkshop({ name: 'custom title', projectsUrl: `/apps/${id}` }), id);
  }
  assert.equal(currentWorkshop(), null);
});

test('declared associations override compatibility names; descriptions and topics do not associate', () => {
  assert.deepEqual(workshopIds({ name: 'ppt-authoring', targets: ['视觉工坊'] }), ['visual-workshop']);
  assert.deepEqual(workshopIds({ name: 'ppt-authoring', targets: ['Other app'] }), []);
  assert.deepEqual(workshopIds({ name: 'custom', tags: ['视频生成'] }), []);
  assert.equal(relatedToWorkshop({ id: 'audio-annotation-project-and-document', targets: ['FPL 工坊'] }, 'visual-workshop'), false);
  assert.equal(relatedToWorkshop({ id: 'visual-canvas-editing', targets: ['FPL 工坊'] }, 'visual-workshop'), true);
  assert.equal(relatedToWorkshop({ id: 'unknown' }, null), true);
});

test('custom scope selection stays separate from public tags and can explicitly remove associations', () => {
  const tags = withWorkshopTags(['镜头', 'workshop:audio-annotation'], ['visual-workshop', 'video-editor']);
  assert.deepEqual(publicSkillTags(tags), ['镜头']);
  assert.deepEqual(workshopIds({ tags }), ['visual-workshop', 'video-editor']);
  assert.deepEqual(workshopIds({ name: 'ppt-authoring', tags: withWorkshopTags([], []) }), []);
});

test('renamed imports, old receipts, explicit overrides and counters use the same scope', () => {
  const item = (id, name, enabled, count, tags = []) => ({ id, name, enabled, version_count: count, tags });
  const catalog = { items: [item('a', 'renamed', true, 2), item('b', 'renamed-old', false, 3), item('c', 'visual-canvas-editing', true, 9, withWorkshopTags([], ['audio-annotation'])), item('d', 'unknown', true, 7)] };
  const receipts = [{ resources: [{ integration_id: 'a', kind: 'skills', resource_id: 'unknown', targets: ['视觉创作工坊'] }, { integration_id: 'b', kind: 'skills', resource_id: 'visual-canvas-editing' }] }];
  const scoped = scopeSkillCatalog(catalog, receipts, 'visual-workshop');
  assert.deepEqual(scoped.items.map(i => i.id), ['a', 'b']);
  assert.equal(scoped.enabled_count, 1);
  assert.equal(scoped.draft_count, 1);
  assert.equal(scoped.version_count, 5);
  assert.equal(scopeSkillCatalog(catalog, receipts, null).items.length, 4);
});

test('latest import association wins regardless of receipt order', () => {
  const catalog = { items: [{ id: 'a', name: 'renamed', enabled: true, version_count: 2, tags: [] }] };
  const receipt = (created_at, targets) => ({ created_at, resources: [{ integration_id: 'a', kind: 'skills', targets }] });
  const receipts = [receipt('2026-11-27', ['视频剪辑工坊']), receipt('2026-11-26', ['视觉创作工坊'])];
  assert.equal(scopeSkillCatalog(catalog, receipts, 'visual-workshop').items.length, 0);
  assert.equal(scopeSkillCatalog(catalog, receipts, 'video-editor').items.length, 1);
});
