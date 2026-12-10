import test from 'node:test';
import assert from 'node:assert/strict';
import {configureDesktopPermissions} from '../packages/js/runtime/desktop/permissions.mjs';

const origin = 'http://127.0.0.1:19760';
function setup() {
  let request, check;
  configureDesktopPermissions({
    setPermissionRequestHandler(handler) { request = handler; },
    setPermissionCheckHandler(handler) { check = handler; },
  }, origin);
  return { request, check };
}
const contents = { getURL: () => origin + '/apps/visual-workshop/' };

test('allows native fullscreen requests and permission checks for app pages', () => {
  const { request, check } = setup();
  let allowed;
  request(contents, 'fullscreen', value => { allowed = value; }, {requestingUrl:origin + '/player'});
  assert.equal(allowed, true);
  assert.equal(check(contents, 'fullscreen', origin), true);
});

test('rejects other permissions, foreign frames and missing request identity', () => {
  const { request, check } = setup();
  for (const permission of ['media', 'notifications', 'automatic-fullscreen', 'geolocation']) {
    request(contents, permission, value => assert.equal(value, false), {requestingUrl:origin});
    assert.equal(check(contents, permission, origin), false);
  }
  for (const requestingUrl of ['https://example.com', 'http://127.0.0.1:19761', 'invalid', undefined]) {
    request(contents, 'fullscreen', value => assert.equal(value, false), {requestingUrl});
    assert.equal(check(contents, 'fullscreen', requestingUrl), false);
  }
  request(null, 'fullscreen', value => assert.equal(value, false), {requestingUrl:origin});
  request({getURL: () => 'https://example.com'}, 'fullscreen', value => assert.equal(value, false), {requestingUrl:origin});
});
