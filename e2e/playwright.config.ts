import { defineConfig } from '@playwright/test';

// 1 つの webirc を全部のテストで使う。会話を分けてあるものは同時に動かし、
// webirc を止めたり、全体の設定を変えたりするもの(alone)は、その後で 1 つずつ動かす
export default defineConfig({
  testDir: 'tests',
  outputDir: 'results/artifacts',
  // GitHub の機械は、手元の 5 倍ほど遅い。速さを確かめるテストは、それぞれの中で時間を決めている
  timeout: process.env.CI ? 90_000 : 30_000,
  expect: { timeout: process.env.CI ? 20_000 : 5_000 },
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
