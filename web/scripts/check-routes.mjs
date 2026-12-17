import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import assert from 'node:assert/strict';
import { runnerImport } from 'vite';

const routes = fileURLToPath(new URL('../src/NavigationRoutes.tsx', import.meta.url));
const { module: { pagePaths } } = await runnerImport(routes);
const go = readFileSync(new URL('../../server/internal/webui/webui.go', import.meta.url), 'utf8');
const block = go.match(/var applicationPaths = \[\]string\{([\s\S]*?)\}/)?.[1];
assert.ok(block, 'missing backend route inventory');
const backend = [...block.matchAll(/"([^"\n]+)"/g)].map(x => x[1]);
const frontend = Object.values(pagePaths);
assert.equal(new Set(frontend).size, frontend.length, 'duplicate frontend routes');
assert.equal(new Set(backend).size, backend.length, 'duplicate backend routes');
assert.deepEqual([...frontend].sort(), backend.sort(), 'frontend/backend page routes diverged');
