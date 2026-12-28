'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const { target } = require('./platform');
const { expectedArchives, verifyArtifactFiles } = require('./release-contract-test');

const root = path.join(__dirname, '..');

assert.deepEqual(target('linux', 'x64'), {
  os: 'linux',
  arch: 'amd64',
  ext: '',
  archiveExt: '.tar.gz',
});
assert.deepEqual(target('darwin', 'arm64'), {
  os: 'darwin',
  arch: 'arm64',
  ext: '',
  archiveExt: '.tar.gz',
});
assert.deepEqual(target('win32', 'x64'), {
  os: 'windows',
  arch: 'amd64',
  ext: '.exe',
  archiveExt: '.zip',
});
assert.throws(() => target('win32', 'arm64'), /windows\/arm64/);
assert.throws(() => target('freebsd', 'x64'), /Unsupported platform/);
assert.throws(() => target('linux', 'ia32'), /Unsupported architecture/);


assert.deepEqual(expectedArchives('1.0.0'), [
  'aget_1.0.0_linux_amd64.tar.gz',
  'aget_1.0.0_linux_arm64.tar.gz',
  'aget_1.0.0_darwin_amd64.tar.gz',
  'aget_1.0.0_darwin_arm64.tar.gz',
  'aget_1.0.0_windows_amd64.zip',
]);
verifyArtifactFiles([
  'aget_1.0.0_linux_amd64.tar.gz',
  'aget_1.0.0_linux_arm64.tar.gz',
  'aget_1.0.0_darwin_amd64.tar.gz',
  'aget_1.0.0_darwin_arm64.tar.gz',
  'aget_1.0.0_windows_amd64.zip',
  'checksums.txt',
], '1.0.0');
assert.throws(() => verifyArtifactFiles([
  'aget_0.0.0_linux_amd64.tar.gz',
  'checksums.txt',
], '1.0.0'), /missing snapshot archive/);

const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'aget smoke-'));
try {
  const pkg = path.join(temp, 'node_modules', 'agent-aget');
  for (const file of ['package.json', 'bin/aget.js', 'scripts/install.js', 'scripts/platform.js']) {
    const dest = path.join(pkg, file);
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    fs.copyFileSync(path.join(root, file), dest);
  }

  const entry = path.join(pkg, 'bin', 'aget.js');
  const install = () => execFileSync(process.execPath, ['scripts/install.js'], {
    cwd: pkg,
    env: { ...process.env, AGENT_AGET_SKIP_DOWNLOAD: '1', npm_config_user_agent: 'npm/10' },
  });
  const options = { cwd: temp, encoding: 'utf8' };

  // Even a checkout under node_modules must keep its source launcher.
  const sourceMarker = path.join(pkg, 'go.mod');
  fs.writeFileSync(sourceMarker, '');
  install();
  assert.equal(fs.lstatSync(entry).isSymbolicLink(), false);
  assert.equal(execFileSync(process.execPath, [entry, 'arg-one'], options).trim(), 'aget smoke arg-one');

  fs.unlinkSync(sourceMarker);
  install();
  if (process.platform === 'win32') {
    assert.equal(fs.lstatSync(entry).isSymbolicLink(), false);
  } else {
    assert.equal(fs.readlinkSync(entry), '../native/aget');
    assert.equal(execFileSync(entry, ['arg one', '$two'], options).trim(), 'aget smoke arg one $two');
  }

  console.log('smoke ok');
} finally {
  fs.rmSync(temp, { recursive: true, force: true });
}
