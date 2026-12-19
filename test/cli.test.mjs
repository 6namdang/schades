import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const bin = fileURLToPath(new URL('../bin/schades.mjs', import.meta.url));

function workspace(t) {
  const cwd = mkdtempSync(join(tmpdir(), 'schades test '));
  t.after(() => rmSync(cwd, { force: true, recursive: true }));
  return cwd;
}

function cli(cwd, ...args) {
  const result = spawnSync(process.execPath, [bin, ...args], { cwd, encoding: 'utf8' });
  if (result.error) throw result.error;
  return result;
}

function git(cwd, ...args) {
  const result = spawnSync('git', args, { cwd, encoding: 'utf8' });
  assert.equal(result.status, 0, result.stderr);
  return result.stdout.trim();
}

function commit(cwd) {
  git(cwd, 'init', '--initial-branch=main');
  writeFileSync(join(cwd, 'README.md'), 'schades\n');
  git(cwd, 'add', 'README.md');
  git(cwd, '-c', 'user.name=Test', '-c', 'user.email=test@example.com',
    '-c', 'commit.gpgsign=false', 'commit', '-m', 'Initial commit');
}

test('help identifies schades and its two commands', (t) => {
  const result = cli(workspace(t), '--help');
  assert.equal(result.status, 0, result.stderr);
  assert.match(result.stdout, /schades init/);
  assert.match(result.stdout, /schades push/);
});

test('unsupported commands fail without running a provider', (t) => {
  const result = cli(workspace(t), 'deploy');
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /unknown command/i);
});

test('init refuses an existing path and names that are not plain package names', (t) => {
  const cwd = workspace(t);
  mkdirSync(join(cwd, 'schades'));
  const existing = cli(cwd, 'init', 'schades');
  assert.notEqual(existing.status, 0);
  assert.match(existing.stderr, /already exists/i);
  const traversal = cli(cwd, 'init', '../schades');
  assert.notEqual(traversal.status, 0);
  assert.match(traversal.stderr, /project name/i);
});

test('init invokes the official scaffold and initializes an independent Git repo', async (t) => {
  const cwd = workspace(t);
  git(cwd, 'init');
  const { main } = await import('../src/cli.mjs');
  main(['init', 'schades'], {
    cwd,
    run(command, args, options) {
      if (command === 'npm') {
        assert.deepEqual(args.slice(0, 6), [
          'exec', '--yes', '--package=create-next-app@16', '--', 'create-next-app', 'schades',
        ]);
        assert.ok(args.includes('--use-npm'));
        assert.ok(args.includes('--disable-git'));
        mkdirSync(join(options.cwd, 'schades'));
        writeFileSync(join(options.cwd, 'schades', 'package.json'), '{"name":"schades"}');
      } else {
        git(options.cwd, ...args);
      }
    },
  });
  assert.ok(existsSync(join(cwd, 'schades', '.git')));
  assert.equal(git(join(cwd, 'schades'), 'branch', '--show-current'), 'main');
});

test('push sends only the current committed branch to origin from a subdirectory', (t) => {
  const cwd = workspace(t);
  const repo = join(cwd, 'project');
  const origin = join(cwd, 'origin.git');
  mkdirSync(repo);
  git(cwd, 'init', '--bare', origin);
  commit(repo);
  git(repo, 'switch', '-c', 'topic');
  git(repo, 'remote', 'add', 'origin', origin);
  git(repo, 'config', 'push.followTags', 'true');
  git(repo, '-c', 'user.name=Test', '-c', 'user.email=test@example.com',
    '-c', 'tag.gpgSign=false', 'tag', '-a', 'local-only', '-m', 'Do not publish');
  const nested = join(repo, 'nested');
  mkdirSync(nested);
  writeFileSync(join(nested, 'untracked.txt'), 'do not stage me');

  const result = cli(nested, 'push');
  assert.equal(result.status, 0, result.stderr);
  assert.equal(git(origin, 'for-each-ref', '--format=%(refname)'), 'refs/heads/topic');
  assert.equal(git(origin, 'rev-parse', 'topic'), git(repo, 'rev-parse', 'HEAD'));
  assert.equal(git(repo, 'status', '--short'), '?? nested/');
});

test('push diagnoses a missing origin and refuses a detached HEAD', (t) => {
  const cwd = workspace(t);
  commit(cwd);
  const missing = cli(cwd, 'push');
  assert.notEqual(missing.status, 0);
  assert.match(missing.stderr, /--create/);
  git(cwd, 'switch', '--detach');
  const detached = cli(cwd, 'push');
  assert.notEqual(detached.status, 0);
  assert.match(detached.stderr, /detached HEAD/i);
});

test('push --create creates a private GitHub origin, with normal push as retry path', async (t) => {
  const cwd = workspace(t);
  const repo = join(cwd, 'project');
  const origin = join(cwd, 'origin.git');
  mkdirSync(repo);
  commit(repo);
  const { main } = await import('../src/cli.mjs');
  const run = (command, args, options) => {
    if (command !== 'gh') return git(options.cwd, ...args);
    assert.deepEqual(args, [
      'repo', 'create', 'example/schades', '--private', '--source=.', '--remote=origin',
    ]);
    git(repo, 'remote', 'add', 'origin', origin);
  };

  assert.throws(() => main(['push', '--create', 'example/schades'], { cwd: repo, run }));
  assert.equal(git(repo, 'remote'), 'origin');
  git(cwd, 'init', '--bare', origin);
  const result = cli(repo, 'push');
  assert.equal(result.status, 0, result.stderr);
  assert.equal(git(origin, 'rev-parse', 'refs/heads/main'), git(repo, 'rev-parse', 'HEAD'));
});

test('push --create does not create an origin before there is a commit or replace one', async (t) => {
  const cwd = workspace(t);
  const { main } = await import('../src/cli.mjs');
  const run = (command, args, options) => {
    assert.equal(command, 'git', 'must not contact GitHub');
    return git(options.cwd, ...args);
  };
  git(cwd, 'init', '--initial-branch=main');
  assert.throws(() => main(['push', '--create', 'example/schades'], { cwd, run }), /commit/i);
  commit(cwd);
  git(cwd, 'remote', 'add', 'origin', 'https://github.com/example/existing.git');
  assert.throws(() => main(['push', '--create', 'example/schades'], { cwd, run }), /origin.*exists/i);
});
