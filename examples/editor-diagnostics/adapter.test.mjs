import assert from 'node:assert/strict';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { editorDiagnostics, editorPosition, runCheck } from './adapter.mjs';

const point = (line, column) => ({ line, column });
const packet = (diagnostic) => ({
  schema_version: 1, column_encoding: 'utf-8-bytes', diagnostics: [diagnostic],
});
const d = { code: 'AEVIX_PARSE', severity: 'error', message: 'missing value', source: '/lib.aev' };
const report = packet({ ...d, range: { start: point(1, 5), end: point(1, 6) } });

test('maps UTF-8 to editor UTF-16 with CRLF and EOF positions', () => {
  const text = '😀x\r\nй\n';
  assert.deepEqual(editorPosition(text, point(1, 5)), { line: 0, character: 2 });
  assert.deepEqual(editorPosition(text, point(1, 6)), { line: 0, character: 3 });
  assert.equal(editorPosition(text, point(1, 7)), null);
  assert.equal(editorPosition(text, point(1, 2)), null);
  assert.deepEqual(editorPosition(text, point(2, 3)), { line: 1, character: 1 });
  assert.deepEqual(editorPosition(text, point(3, 1)), { line: 2, character: 0 });
  assert.equal(editorPosition(text, point(4, 1)), null);
  assert.deepEqual(editorPosition('a\r', point(1, 3)), { line: 0, character: 2 });
});

test('does not invent ranges or use the entry snapshot for an import', () => {
  let lookedUp;
  const [x] = editorDiagnostics(report, (path) => { lookedUp = path; return '😀x'; });
  assert.equal(lookedUp, '/lib.aev');
  assert.deepEqual(x.range, { start: { line: 0, character: 2 }, end: { line: 0, character: 3 } });
  assert.equal(editorDiagnostics(report, () => undefined)[0].range, null);
  assert.equal(editorDiagnostics(packet(d), () => { throw Error('not needed'); })[0].range, null);
  const reversed = packet({ ...d, range: { start: point(1, 6), end: point(1, 5) } });
  assert.equal(editorDiagnostics(reversed, () => '😀x')[0].range, null);
  assert.throws(() => editorDiagnostics({ ...report, schema_version: 2 }, () => ''), /Unsupported/);
});

test('valid nonzero compiler reports, invalid output, missing executable, and cancellation', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'aevix-editor-'));
  try {
    const compiler = join(dir, 'compiler');
    await writeFile(compiler, '#!/bin/sh\nprintf "%s\\n" ' + "'" + JSON.stringify(report) + "'\nexit 1\n", { mode: 0o700 });
    assert.deepEqual(await runCheck(compiler, { cwd: dir }), report);
    const invalid = join(dir, 'invalid');
    await writeFile(invalid, '#!/bin/sh\nprintf broken\nexit 1\n', { mode: 0o700 });
    await assert.rejects(runCheck(invalid), /valid JSON diagnostic report/);
    await assert.rejects(runCheck(join(dir, 'missing')), { code: 'ENOENT' });
    const sleeper = join(dir, 'sleeper');
    await writeFile(sleeper, '#!/bin/sh\nexec sleep 5\n', { mode: 0o700 });
    const controller = new AbortController();
    const cancelled = runCheck(sleeper, { signal: controller.signal });
    controller.abort();
    await assert.rejects(cancelled, { name: 'AbortError' });
    await assert.rejects(runCheck(sleeper, { timeout: 50 }), error => error.killed === true);
  } finally {
    await rm(dir, { recursive: true, force: true });
  }
});
