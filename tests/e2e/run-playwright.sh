#!/usr/bin/env bash
set -euo pipefail

# Probe from the same network namespace as the browser and API tests.
node --input-type=module <<'JS'
import { setTimeout } from 'node:timers/promises';

async function waitFor(name, url) {
  console.log(`Waiting for ${name} at ${url}…`);
  const deadline = Date.now() + 90_000;
  let lastFailure;
  do {
    try {
      const response = await fetch(url, { signal: AbortSignal.timeout(3_000) });
      await response.body?.cancel();
      if (response.ok) return;
      lastFailure = `HTTP ${response.status}`;
    } catch (error) {
      lastFailure = error.cause?.code ?? error.message;
    }
    await setTimeout(1_000);
  } while (Date.now() < deadline);
  throw new Error(`${name} not ready at ${url}: ${lastFailure}`);
}

await Promise.all([
  waitFor('PostgREST', process.env.POSTGREST_URL),
  waitFor('admin dashboard', process.env.TEST_BASE_URL)
]);
JS

npm ci --no-audit --no-fund
exec npm test -- "$@"
