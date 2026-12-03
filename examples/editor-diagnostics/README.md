# Editor diagnostics adapter prototype

This Node.js example adapts the [version 1 compiler protocol](../../docs/cli-json-diagnostics.md)
to editor positions. It does not install or publish the Aevix VS Code extension.

Run the isolated tests with Node 20 or later on macOS or Linux:

```sh
node --test examples/editor-diagnostics/adapter.test.mjs
```

An extension can call `runCheck` on the installed compiler, then use
`editorDiagnostics` to produce zero-based UTF-16 positions suitable for VS Code.
Supply the exact saved snapshot by source path. If it is unavailable or stale,
show the compiler message in an output channel instead of inventing a squiggle:

```js
import { editorDiagnostics, runCheck } from './adapter.mjs';

const report = await runCheck(compilerPath, { cwd: projectRoot, file, signal });
const translated = editorDiagnostics(report, path => verifiedSnapshots.get(path));
const severities = {
  error: vscode.DiagnosticSeverity.Error,
  warning: vscode.DiagnosticSeverity.Warning,
  note: vscode.DiagnosticSeverity.Information,
};

for (const item of translated) {
  if (!item.range) {
    outputChannel.appendLine(item.code + ': ' + item.message);
    continue;
  }
  const { start, end } = item.range;
  const range = new vscode.Range(start.line, start.character, end.line, end.character);
  const diagnostic = new vscode.Diagnostic(range, item.message, severities[item.severity]);
  diagnostic.code = item.code;
  diagnostic.source = 'Aevix';
  // Collect by vscode.Uri.file(item.source); replace the previous run's group.
}
```

For an extension, start a check on save, cancel the previous invocation if a
new one starts, and use a generation ID to drop late results. Clear diagnostics
on a successful clean recheck. When using an editor buffer, match its saved
version (line endings included) to the compiler input before translating ranges.
Never translate an imported module's range with the entry file's text.
The prototype leaves editor UI state and snapshot acquisition to its caller.
