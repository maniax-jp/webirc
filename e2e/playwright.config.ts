import { defineConfig } from '@playwright/test';

// 1 つの webirc を全部のテストで使う。会話を分けてあるものは同時に動かし、
// webirc を止めたり、全体の設定を変えたりするもの(alone)は、その後で 1 つずつ動かす
export default defineConfig({
  testDir: 'tests',
  outputDir: 'results/artifacts',
  timeout: 30_000,
  expect: { timeout: 5_000 },
  forbidOnly: !!process.env.CI,
  reporter: [['list']],
  projects: [
    { name: 'together', testDir: 'tests/together', fullyParallel: true, workers: 4 },
    {
      name: 'alone',
      testDir: 'tests/alone',
      workers: 1,
      dependencies: process.env.ALONE ? [] : ['together'],
    },
  ],
  workers: 4,
});
