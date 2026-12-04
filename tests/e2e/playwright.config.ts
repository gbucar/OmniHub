import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
  testDir: './specs',

  timeout: 15_000,

  // Bound the entire CI run (including failures that time out).
  globalTimeout: process.env.CI ? 10 * 60_000 : 0,

  expect: {
    timeout: 5_000,
  },

  retries: 0,

  // Single worker locally (deterministic), 3 in CI (3× speedup).
  // Spec files are independent — no shared mutable state between them.
  workers: process.env.CI ? 3 : 1,

  reporter: process.env.CI
    ? [['list'], ['html', { open: 'never' }]]
    : 'list',

  use: {
    baseURL: process.env.TEST_BASE_URL || 'http://localhost:3001',
    browserName: 'chromium',
    screenshot: 'only-on-failure',
    video: 'off',
    trace: 'retain-on-failure',
  },

  projects: [
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'] },
    },
  ],
});
