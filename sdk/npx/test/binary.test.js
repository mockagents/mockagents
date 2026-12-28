'use strict';
const test = require('node:test');
const assert = require('node:assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const bin = require('../lib/binary');

function withPlatform(platform, arch, fn) {
  const op = process.platform;
  const oa = process.arch;
  Object.defineProperty(process, 'platform', { value: platform, configurable: true });
  Object.defineProperty(process, 'arch', { value: arch, configurable: true });
  try {
    fn();
  } finally {
    Object.defineProperty(process, 'platform', { value: op, configurable: true });
    Object.defineProperty(process, 'arch', { value: oa, configurable: true });
  }
}

test('assetOsArch maps platform/arch to goreleaser tokens', () => {
  withPlatform('linux', 'x64', () => assert.deepStrictEqual(bin.assetOsArch(), { os: 'linux', arch: 'amd64' }));
  withPlatform('darwin', 'arm64', () => assert.deepStrictEqual(bin.assetOsArch(), { os: 'darwin', arch: 'arm64' }));
  withPlatform('win32', 'x64', () => assert.deepStrictEqual(bin.assetOsArch(), { os: 'windows', arch: 'amd64' }));
  withPlatform('sunos', 'x64', () => assert.throws(() => bin.assetOsArch(), /unsupported OS/));
});

test('binaryName is platform-specific', () => {
  withPlatform('win32', 'x64', () => assert.strictEqual(bin.binaryName(), 'mockagents.exe'));
  withPlatform('linux', 'x64', () => assert.strictEqual(bin.binaryName(), 'mockagents'));
});

test('findBinary honors MOCKAGENTS_BINARY but rejects a directory', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ma-npx-'));
  const f = path.join(tmp, 'fake-binary'); // not named "mockagents" (avoids AV heuristics)
  fs.writeFileSync(f, 'x');
  const orig = process.env.MOCKAGENTS_BINARY;
  try {
    process.env.MOCKAGENTS_BINARY = f;
    assert.strictEqual(bin.findBinary(), f);
    process.env.MOCKAGENTS_BINARY = tmp; // a directory must NOT be accepted
    assert.notStrictEqual(bin.findBinary(), tmp);
  } finally {
    if (orig === undefined) delete process.env.MOCKAGENTS_BINARY;
    else process.env.MOCKAGENTS_BINARY = orig;
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('versioned cache never returns a binary from another release', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ma-npx-cache-'));
  const oldCache = process.env.XDG_CACHE_HOME;
  const oldLocalAppData = process.env.LOCALAPPDATA;
  const explicit = process.env.MOCKAGENTS_BINARY;
  try {
    process.env.XDG_CACHE_HOME = tmp;
    process.env.LOCALAPPDATA = tmp;
    delete process.env.MOCKAGENTS_BINARY;
    const v1 = bin.versionedBinaryPath('v0.4.0');
    fs.mkdirSync(path.dirname(v1), { recursive: true });
    fs.writeFileSync(v1, 'old');
    assert.strictEqual(bin.findBinary('0.4.0'), v1);
    assert.strictEqual(bin.findBinary('0.5.0'), null);
  } finally {
    if (oldCache === undefined) delete process.env.XDG_CACHE_HOME;
    else process.env.XDG_CACHE_HOME = oldCache;
    if (oldLocalAppData === undefined) delete process.env.LOCALAPPDATA;
    else process.env.LOCALAPPDATA = oldLocalAppData;
    if (explicit === undefined) delete process.env.MOCKAGENTS_BINARY;
    else process.env.MOCKAGENTS_BINARY = explicit;
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('versioned cache layout includes release and platform', () => {
  withPlatform('linux', 'x64', () => {
    const location = bin.versionedBinaryPath('v0.5.0', path.join('cache', 'mockagents'));
    assert.strictEqual(location, path.join('cache', 'mockagents', '0.5.0', 'linux-amd64', 'mockagents'));
  });
});

test('findBinary accepts MOCKAGENTS_BINARY and MOCKAGENTS_BIN, BINARY first', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ma-npx-env-'));
  const a = path.join(tmp, 'fake-a');
  const b = path.join(tmp, 'fake-b');
  fs.writeFileSync(a, 'x');
  fs.writeFileSync(b, 'x');
  const saved = { BINARY: process.env.MOCKAGENTS_BINARY, BIN: process.env.MOCKAGENTS_BIN };
  const set = (binary, bin) => {
    if (binary === undefined) delete process.env.MOCKAGENTS_BINARY;
    else process.env.MOCKAGENTS_BINARY = binary;
    if (bin === undefined) delete process.env.MOCKAGENTS_BIN;
    else process.env.MOCKAGENTS_BIN = bin;
  };
  try {
    set(a, undefined);
    assert.strictEqual(bin.findBinary(), a);
    set(undefined, b);
    assert.strictEqual(bin.findBinary(), b);
    set(a, b);
    assert.strictEqual(bin.findBinary(), a);
    set(path.join(tmp, 'missing'), b);
    assert.strictEqual(bin.findBinary(), b);
    set(undefined, undefined);
    assert.strictEqual(bin.findBinary(), null);
  } finally {
    set(saved.BINARY, saved.BIN);
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('findBinary refuses this package\'s own command, which would restart itself forever', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ma-npx-self-'));
  const saved = { BINARY: process.env.MOCKAGENTS_BINARY, BIN: process.env.MOCKAGENTS_BIN };
  const launcher = path.join(__dirname, '..', 'bin', 'mockagents.js');
  const write = (name, text) => {
    const file = path.join(tmp, name);
    fs.writeFileSync(file, text);
    return file;
  };
  const own = [
    launcher,
    write('pnpm-shim', '#!/bin/sh\nexec node "$basedir/../global/5/node_modules/mockagents/bin/mockagents.js" "$@"\n'),
    write('npm-shim.cmd', '"%_prog%"  "%dp0%\\node_modules\\mockagents\\bin\\mockagents.js" %*\r\n'),
  ];
  fs.mkdirSync(path.join(tmp, 'mockagents', 'bin'), { recursive: true });
  own.push(write(path.join('mockagents', 'bin', 'mockagents.js'), '// another installed copy\n'));
  if (process.platform !== 'win32') {
    const link = path.join(tmp, 'npm-link');
    fs.symlinkSync(launcher, link);
    own.push(link);
  }
  try {
    for (const name of bin.BINARY_ENV_VARS) {
      for (const other of bin.BINARY_ENV_VARS) delete process.env[other];
      for (const file of own) {
        process.env[name] = file;
        assert.throws(() => bin.findBinary(), (e) => e.code === 'OWN_LAUNCHER' && e.message.startsWith(`${name} is set to ${file}`));
      }
      // Someone's own wrapper script around the binary keeps working.
      const custom = write('custom', '#!/bin/sh\nexec /opt/mockagents/bin/mockagents "$@"\n');
      process.env[name] = custom;
      assert.strictEqual(bin.findBinary(), custom);
    }
  } finally {
    for (const [key, value] of Object.entries(saved)) {
      if (value === undefined) delete process.env[`MOCKAGENTS_${key}`];
      else process.env[`MOCKAGENTS_${key}`] = value;
    }
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('tarCommand uses System32 bsdtar by absolute path on Windows', () => {
  assert.strictEqual(
    bin.tarCommand('win32', { SystemRoot: 'D:' + path.win32.sep + 'Win' }),
    path.win32.join('D:' + path.win32.sep + 'Win', 'System32', 'tar.exe'),
  );
  // Falls back to the default Windows root when SystemRoot is unset.
  assert.strictEqual(
    bin.tarCommand('win32', {}),
    path.win32.join('C:' + path.win32.sep + 'Windows', 'System32', 'tar.exe'),
  );
  assert.ok(path.win32.isAbsolute(bin.tarCommand('win32', {})), 'never a PATH lookup on Windows');
  assert.strictEqual(bin.tarCommand('linux', {}), 'tar');
  assert.strictEqual(bin.tarCommand('darwin', {}), 'tar');
});
