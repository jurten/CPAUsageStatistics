const { test } = require('node:test');
const fs = require('node:fs');
const vm = require('node:vm');

test('the inline dashboard script parses before deployment', () => {
  const html = fs.readFileSync(__dirname + '/dashboard.html', 'utf8');
  new vm.Script(html.split('<script>')[1].split('</script>')[0]);
});

test('dashboard reads the current panel session and legacy storage', () => {
  const assert = require('node:assert/strict');
  const html = fs.readFileSync(__dirname + '/dashboard.html', 'utf8');
  const reader = html.slice(html.indexOf('function decodeStoredValue'), html.indexOf('function ensureManagementKey'));
  const host = 'panel.example:8444';
  const userAgent = 'test-browser';
  const session = JSON.stringify({state: {managementKey: 'synthetic-panel-session'}});
  function read(raw) {
    return vm.runInNewContext(reader + 'readStoredManagementKey()', {
      TextEncoder, TextDecoder, atob, Uint8Array, location: {host}, navigator: {userAgent},
      localStorage: {getItem: name => name === 'cli-proxy-auth' ? raw : null}
    });
  }
  for (const version of [1, 2]) {
    const key = Buffer.from('cli-proxy-api-webui::secure-storage|' + host + (version === 1 ? '|' + userAgent : ''));
    const encoded = Buffer.from(session).map((byte, i) => byte ^ key[i % key.length]);
    assert.equal(read('enc::v' + version + '::' + encoded.toString('base64')), 'synthetic-panel-session');
  }
  assert.equal(read(session), 'synthetic-panel-session');
  assert.equal(read('enc::v2::!'), '');
});
