import { defineConfig } from 'vitest/config';

export default defineConfig({
  // どの公開パスに置いても動くように、部品は相対パスで読み込む
  base: './',
  build: {
    // iOS 18.4 の Safari に合わせる
    target: ['es2023', 'safari18.4'],
    // CSP で data: を許さずに済むように、画像を埋め込まない
    assetsInlineLimit: 0,
  },
  test: { environment: 'node', passWithNoTests: true },
});
