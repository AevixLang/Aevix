// Compiler diagnostic contract v1 adapter; deliberately independent of VS Code.
import { execFile } from 'node:child_process';

const codePattern = /^AEVIX_[A-Z0-9_]+$/;
const severities = new Set(['error', 'warning', 'note']);

/** Convert a one-based UTF-8 byte position into a zero-based UTF-16 position. */
export function editorPosition(source, pos) {
  if (!pos || !Number.isSafeInteger(pos.line) || !Number.isSafeInteger(pos.column)
      || pos.line < 1 || pos.column < 1) return null;
  const lines = source.split('\n');
  const line = lines[pos.line - 1];
  if (line === undefined) return null;
  // The lexer treats LF as the newline. A CR belonging to CRLF is not part
  // of an editor line, but a diagnostic right before CR maps to editor EOL.
  const text = pos.line < lines.length && line.endsWith('\r') ? line.slice(0, -1) : line;
  const bytes = Buffer.from(text, 'utf8');
  const offset = pos.column - 1;
  if (offset > bytes.length || (offset < bytes.length && (bytes[offset] & 0xc0) === 0x80)) {
    return null;
  }
  return { line: pos.line - 1, character: bytes.subarray(0, offset).toString('utf8').length };
}

/** getSnapshot(path) returns the exact on-disk text checked, or undefined. */
export function editorDiagnostics(report, getSnapshot) {
  if (report?.schema_version !== 1 || report.column_encoding !== 'utf-8-bytes'
      || !Array.isArray(report.diagnostics)) {
    throw new Error('Unsupported Aevix diagnostic report');
  }
  return report.diagnostics.map(d => {
    if (typeof d?.code !== 'string' || !codePattern.test(d.code)
        || !severities.has(d.severity) || typeof d.message !== 'string') {
      throw new Error('Invalid Aevix diagnostic');
    }
    const source = typeof d.source === 'string' ? d.source : null;
    const text = source && d.range && getSnapshot(source);
    const start = typeof text === 'string' && editorPosition(text, d.range.start);
    const end = typeof text === 'string' && editorPosition(text, d.range.end);
    const ordered = start && end && (end.line > start.line
      || (end.line === start.line && end.character >= start.character));
    return { code: d.code, severity: d.severity, message: d.message, source,
      range: ordered ? { start, end } : null };
  });
}

/** Launch the compiler without a shell. A valid exit-1 report is not a spawn error. */
export function runCheck(executable, { cwd, file, signal, timeout = 10_000 } = {}) {
  return new Promise((resolve, reject) => {
    const args = ['check', '--format', 'json'];
    if (file) args.push(file);
    execFile(executable, args, { cwd, signal, timeout, maxBuffer: 1_048_576,
      encoding: 'utf8', windowsHide: true }, (error, stdout) => {
      if (error && (error.code !== 1 || error.killed || error.signal)) {
        reject(error);
        return;
      }
      try {
        const report = JSON.parse(stdout);
        // Validate shape on both success and expected compiler rejection.
        editorDiagnostics(report, () => undefined);
        resolve(report);
      } catch (cause) {
        reject(new Error('Aevix did not return a valid JSON diagnostic report', { cause }));
      }
    });
  });
}
