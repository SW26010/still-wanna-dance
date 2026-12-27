const assert = require('node:assert/strict');
const {execFile} = require('node:child_process');
const path = require('node:path');
const {promisify} = require('node:util');
const test = require('node:test');

const panel = path.resolve(process.argv[2]);
const runtime = path.resolve(process.argv[3]);

// Override every OpenVR path for the child only, including the path registry.
function start(root) {
  const env = {...process.env, VR_OVERRIDE: root, VR_CONFIG_PATH: runtime, VR_LOG_PATH: runtime,
    VR_PATHREG_OVERRIDE: path.join(runtime, 'unused.vrpath')};
  return promisify(execFile)(panel, ['http://127.0.0.1'], {env, windowsHide: true, timeout: 10000});
}

test('SteamVR shutdown during initialization is a normal exit', async () => {
  const {stdout} = await start(runtime);
  assert.match(stdout, /^info steamvr_shutting_down .* code=119$/m);
  assert.doesNotMatch(stdout, /^warn /m);
});

test('a missing SteamVR installation still warns and exits with status 5', async () => {
  await assert.rejects(start(path.join(runtime, 'missing')), err => {
    assert.equal(err.code, 5);
    assert.match(err.stdout, /^warn steamvr_init_failed .* code=100$/m);
    return true;
  });
});
