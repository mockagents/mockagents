'use strict';
// The download path: fetch, fail-closed checksum, extraction and publication
// into the versioned cache. Release URLs are served by a local HTTP server; the
// real network is never contacted.
const test = require('node:test');
const assert = require('node:assert');
const crypto = require('crypto');
const { execFileSync, spawnSync } = require('child_process');
const fs = require('fs');
const http = require('http');
const https = require('https');
const os = require('os');
const path = require('path');
const bin = require('../lib/binary');

const VERSION = '9.9.9';
const PAYLOAD = 'fake mockagents payload';
const isWindows = process.platform === 'win32';
const sha256 = (data) => crypto.createHash('sha256').update(data).digest('hex');

function assetName() {
  const { os: o, arch } = bin.assetOsArch();
  return `mockagents_${VERSION}_${o}_${arch}.${isWindows ? 'zip' : 'tar.gz'}`;
}

// makeArchive packs `files` ({ name: content }) the way the release does, with
// the same tar the launcher extracts with.
function makeArchive(tmp, files) {
  const src = fs.mkdtempSync(path.join(tmp, 'src-'));
  for (const [name, content] of Object.entries(files)) fs.writeFileSync(path.join(src, name), content);
  const out = path.join(tmp, `archive-${path.basename(src)}${isWindows ? '.zip' : '.tar.gz'}`);
  execFileSync(bin.tarCommand(), [isWindows ? '-acf' : '-czf', out, '-C', src, ...Object.keys(files)]);
  return fs.readFileSync(out);
}

// sandbox gives the test an empty cache and a fake github.com. `routes` maps a
// file name to a Buffer/string (200) or a (req, res) handler; anything else is
// a 404. https requests are recorded and answered over plain HTTP locally;
// other protocols still reach the real https.get, which refuses them.
async function sandbox(t, routes) {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ma-npx-dl-'));
  const saved = {};
  const env = { XDG_CACHE_HOME: tmp, LOCALAPPDATA: tmp, HOME: tmp };
  for (const name of [...Object.keys(env), ...bin.BINARY_ENV_VARS]) {
    saved[name] = process.env[name];
    delete process.env[name];
  }
  Object.assign(process.env, env);

  const server = http.createServer((req, res) => {
    // A Map, so a path such as /constructor is a 404 and not Object.prototype's.
    // Built per request because tests add routes after the server starts.
    const route = new Map(Object.entries(routes)).get(path.posix.basename(req.url));
    if (typeof route === 'function') return route(req, res);
    if (route === undefined) res.statusCode = 404;
    res.end(route);
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const realGet = https.get;
  const requested = [];
  https.get = (url, opts, cb) => {
    const u = new URL(url);
    if (u.protocol !== 'https:') return realGet(url, opts, cb);
    requested.push({ url, opts });
    return http.get(`http://127.0.0.1:${server.address().port}${u.pathname}`, { ...opts, agent: false }, cb);
  };
  t.after(async () => {
    https.get = realGet;
    server.closeAllConnections?.();
    await new Promise((resolve) => server.close(resolve));
    for (const [name, value] of Object.entries(saved)) {
      if (value === undefined) delete process.env[name];
      else process.env[name] = value;
    }
    fs.rmSync(tmp, { recursive: true, force: true });
  });
  return { tmp, requested };
}

// Every failure must leave the cache unusable-by-accident: no binary at the
// final path and no half-written .install-* directory.
function assertNothingInstalled() {
  const out = bin.versionedBinaryPath(VERSION);
  assert.strictEqual(bin.findBinary(VERSION), null);
  const dir = path.dirname(out);
  assert.deepStrictEqual(fs.existsSync(dir) ? fs.readdirSync(dir) : [], []);
}

test('ensureBinary downloads, verifies, installs, and then serves from the cache', async (t) => {
  const routes = {};
  const { tmp, requested } = await sandbox(t, routes);
  const archive = makeArchive(tmp, { [bin.binaryName()]: PAYLOAD, 'README.md': 'docs' });
  routes[assetName()] = archive;
  routes['checksums.txt'] = `${'0'.repeat(64)}  mockagents_other.tar.gz\n${sha256(archive)}  ${assetName()}\n`;

  const out = await bin.ensureBinary(`v${VERSION}`);

  assert.strictEqual(out, bin.versionedBinaryPath(VERSION));
  assert.strictEqual(fs.readFileSync(out, 'utf8'), PAYLOAD);
  if (!isWindows) assert.strictEqual(fs.statSync(out).mode & 0o777, 0o755);
  // Only the binary is published: no archive, README or temp dir left over.
  assert.deepStrictEqual(fs.readdirSync(path.dirname(out)), [bin.binaryName()]);
  const base = `https://github.com/mockagents/mockagents/releases/download/v${VERSION}`;
  assert.deepStrictEqual(requested.map((r) => r.url), [`${base}/${assetName()}`, `${base}/checksums.txt`]);
  assert.ok(requested.every((r) => r.opts.timeout > 0), 'requests must be time-bounded');

  assert.strictEqual(await bin.ensureBinary(VERSION), out);
  assert.strictEqual(requested.length, 2, 'a cached binary must not be downloaded again');
});

test('download follows redirects and accepts binary-mode checksum lines', async (t) => {
  const routes = {
    [assetName()]: (req, res) => {
      res.writeHead(302, { location: 'https://objects.example.invalid/signed-asset' });
      res.end('moved');
    },
  };
  const { tmp, requested } = await sandbox(t, routes);
  const archive = makeArchive(tmp, { [bin.binaryName()]: PAYLOAD });
  routes['signed-asset'] = archive;
  routes['checksums.txt'] = `${sha256(archive)} *${assetName()}\n`;

  assert.strictEqual(fs.readFileSync(await bin.download(VERSION), 'utf8'), PAYLOAD);
  assert.strictEqual(requested[1].url, 'https://objects.example.invalid/signed-asset');
});

test('download gives up on a redirect loop', async (t) => {
  const { requested } = await sandbox(t, {
    loop: (req, res) => res.writeHead(302, { location: 'https://github.com/loop' }).end(),
    [assetName()]: (req, res) => res.writeHead(302, { location: 'https://github.com/loop' }).end(),
  });
  await assert.rejects(bin.download(VERSION), /too many redirects/);
  assert.strictEqual(requested.length, 6);
  assertNothingInstalled();
});

test('download refuses a redirect that downgrades to plain http', async (t) => {
  let hits = 0;
  const downgraded = http.createServer((req, res) => {
    hits++;
    res.end('insecure');
  });
  await new Promise((resolve) => downgraded.listen(0, '127.0.0.1', resolve));
  t.after(() => new Promise((resolve) => downgraded.close(resolve)));
  await sandbox(t, {
    [assetName()]: (req, res) =>
      res.writeHead(302, { location: `http://127.0.0.1:${downgraded.address().port}/x` }).end(),
  });
  await assert.rejects(bin.download(VERSION), { code: 'ERR_INVALID_PROTOCOL' });
  assert.strictEqual(hits, 0);
  assertNothingInstalled();
});

test('a missing release asset explains how else to install', async (t) => {
  await sandbox(t, {});
  await assert.rejects(bin.download(VERSION), (e) => {
    assert.ok(e.message.includes(`no release asset for ${assetName()}`), e.message);
    assert.ok(e.message.includes(bin.INSTALL_HINT));
    return true;
  });
  assertNothingInstalled();
});

test('a server error on the asset is reported as-is, not as a missing release', async (t) => {
  await sandbox(t, { [assetName()]: (req, res) => res.writeHead(503).end() });
  await assert.rejects(bin.download(VERSION), { message: 'HTTP 503', statusCode: 503 });
  assertNothingInstalled();
});

test('a connection reset before the response rejects', async (t) => {
  await sandbox(t, { [assetName()]: (req) => req.socket.destroy() });
  await assert.rejects(bin.download(VERSION), { code: 'ECONNRESET' });
  assertNothingInstalled();
});

test('checksum verification fails closed', async (t) => {
  const { tmp } = await sandbox(t, {});
  const archive = makeArchive(tmp, { [bin.binaryName()]: PAYLOAD });
  const good = sha256(archive);
  const cases = [
    ['unavailable checksums.txt', undefined, /could not fetch checksums\.txt.*HTTP 404.*Refusing to install unverified/],
    ['empty checksums.txt', '', /no checksum for .* refusing to install unverified/],
    ['no entry for this asset', `${good}  some_other_asset.tar.gz\n`, /no checksum for/],
    // Substring matches must not count as an entry for the asset.
    ['entry for a similarly named asset', `${good}  ${assetName()}.sbom\n`, /no checksum for/],
    ['mismatch', `${'0'.repeat(64)}  ${assetName()}\n`, /checksum mismatch for .*expected 0{64}, got /],
  ];
  for (const [name, checksums, message] of cases) {
    await t.test(name, async (st) => {
      const routes = { [assetName()]: archive };
      if (checksums !== undefined) routes['checksums.txt'] = checksums;
      await sandbox(st, routes);
      await assert.rejects(bin.download(VERSION), message);
      assertNothingInstalled();
    });
  }
});

test('a verified archive that cannot be extracted installs nothing', async (t) => {
  const { tmp } = await sandbox(t, {});
  const cases = {
    'archive without the binary': makeArchive(tmp, { 'README.md': 'docs' }),
    'corrupt archive': Buffer.from('this is not an archive'),
  };
  for (const [name, archive] of Object.entries(cases)) {
    await t.test(name, async (st) => {
      await sandbox(st, {
        [assetName()]: archive,
        'checksums.txt': `${sha256(archive)}  ${assetName()}\n`,
      });
      await assert.rejects(bin.download(VERSION), new RegExp(`failed to extract ${assetName()}`));
      assertNothingInstalled();
    });
  }
});

test('a missing tar executable is reported with install guidance', { skip: isWindows }, async (t) => {
  const routes = {};
  const { tmp } = await sandbox(t, routes);
  const archive = makeArchive(tmp, { [bin.binaryName()]: PAYLOAD });
  routes[assetName()] = archive;
  routes['checksums.txt'] = `${sha256(archive)}  ${assetName()}\n`;
  const savedPath = process.env.PATH;
  process.env.PATH = path.join(tmp, 'no-such-dir');
  try {
    await assert.rejects(bin.download(VERSION), /extraction needs 'tar', which was not found/);
  } finally {
    process.env.PATH = savedPath;
  }
  assertNothingInstalled();
});

test('cacheDir follows each platform convention', () => {
  const saved = Object.getOwnPropertyDescriptor(process, 'platform');
  const env = { XDG_CACHE_HOME: process.env.XDG_CACHE_HOME, LOCALAPPDATA: process.env.LOCALAPPDATA };
  const as = (platform) => {
    Object.defineProperty(process, 'platform', { ...saved, value: platform });
    return bin.cacheDir();
  };
  try {
    delete process.env.XDG_CACHE_HOME;
    delete process.env.LOCALAPPDATA;
    assert.strictEqual(as('linux'), path.join(os.homedir(), '.cache', 'mockagents'));
    assert.strictEqual(as('win32'), path.join(os.homedir(), 'AppData', 'Local', 'mockagents'));
    process.env.XDG_CACHE_HOME = 'xdg';
    process.env.LOCALAPPDATA = 'local';
    assert.strictEqual(as('linux'), path.join('xdg', 'mockagents'));
    assert.strictEqual(as('win32'), path.join('local', 'mockagents'));
    assert.strictEqual(as('darwin'), path.join(os.homedir(), 'Library', 'Caches', 'mockagents'));
  } finally {
    Object.defineProperty(process, 'platform', saved);
    for (const [name, value] of Object.entries(env)) {
      if (value === undefined) delete process.env[name];
      else process.env[name] = value;
    }
  }
});

// The bin shim end to end, with $MOCKAGENTS_BINARY standing in for the server.
const SHIM = path.join(__dirname, '..', 'bin', 'mockagents.js');
function runShim(binary, args) {
  return spawnSync(process.execPath, [SHIM, ...args], {
    encoding: 'utf8',
    env: { ...process.env, MOCKAGENTS_BINARY: binary },
  });
}

test('the bin shim passes arguments through and mirrors the exit code', () => {
  const script = 'console.log(JSON.stringify(process.argv.slice(1))); process.exit(7)';
  const r = runShim(process.execPath, ['-e', script, '--', 'start', '--port', '0', 'a b']);
  assert.strictEqual(r.status, 7, r.stderr);
  assert.deepStrictEqual(JSON.parse(r.stdout), ['start', '--port', '0', 'a b']);
});

test('the bin shim exits 1 when the binary cannot be run', { skip: isWindows }, () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ma-npx-shim-'));
  const notExecutable = path.join(tmp, 'plain-file');
  fs.writeFileSync(notExecutable, 'x', { mode: 0o644 });
  try {
    const r = runShim(notExecutable, []);
    assert.strictEqual(r.status, 1);
    assert.match(r.stderr, /mockagents: failed to run .*plain-file/);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});

test('the bin shim exits 1 instead of running itself', () => {
  const r = spawnSync(process.execPath, [SHIM, 'start'], {
    encoding: 'utf8',
    env: { ...process.env, MOCKAGENTS_BINARY: SHIM },
    timeout: 20000,
  });
  assert.strictEqual(r.status, 1, r.stderr);
  assert.match(r.stderr, /^mockagents: MOCKAGENTS_BINARY is set to .*own 'mockagents' command/);
  assert.ok(!r.stderr.includes(bin.INSTALL_HINT), r.stderr);
});

test('the bin shim reports a failed download with install guidance and exits 1', { skip: isWindows }, () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'ma-npx-shim-'));
  const preload = path.join(tmp, 'preload.js');
  fs.writeFileSync(
    preload,
    "const { EventEmitter } = require('events');\n" +
      "require('https').get = () => { const r = new EventEmitter();\n" +
      "  setImmediate(() => r.emit('error', new Error('offline'))); return r; };\n",
  );
  const env = { ...process.env, XDG_CACHE_HOME: tmp, HOME: tmp };
  for (const name of bin.BINARY_ENV_VARS) delete env[name];
  try {
    const r = spawnSync(process.execPath, ['-r', preload, SHIM, 'start'], { encoding: 'utf8', env });
    assert.strictEqual(r.status, 1);
    assert.ok(r.stderr.includes('mockagents: offline'), r.stderr);
    assert.ok(r.stderr.includes(bin.INSTALL_HINT), r.stderr);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
});
