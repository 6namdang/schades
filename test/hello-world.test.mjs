import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

test('schades prints one greeting and exits successfully', () => {
  const bin = fileURLToPath(new URL('../bin/schades.mjs', import.meta.url));
  const result = spawnSync(process.execPath, [bin], { encoding: 'utf8' });
  assert.ifError(result.error);
  assert.equal(result.status, 0, result.stderr);
  assert.equal(result.stderr, '');
  assert.equal(result.stdout, 'Hello, world!\n');
});
