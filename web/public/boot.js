// @ts-check
// 明るさと密度の設定を反映する。最初に描く前に動かして、違う見た目が一瞬出るのを防ぐ。
// 設定を変えたときは、web/src/look.ts から呼ぶ
var applyLook = () => {
  /** @type {{ theme?: string, dense?: boolean }} */
  let look = {};
  try {
    look = JSON.parse(localStorage.getItem(`webirc:${location.pathname}:look`) ?? '{}');
  } catch {
    // 保存を禁じられている。初期値のままにする
  }
  const theme = look.theme === 'light' || look.theme === 'dark' ? look.theme : null;
  const root = document.documentElement;
  root.classList.toggle('dense', look.dense === true);
  if (theme) root.dataset.theme = theme;
  else delete root.dataset.theme;
  // アプリの枠の色
  for (const meta of document.querySelectorAll('meta[name="theme-color"]')) {
    const own = /dark/.test(meta.getAttribute('media') ?? '') ? 'dark' : 'light';
    meta.setAttribute('content', (theme ?? own) === 'dark' ? '#15171a' : '#ffffff');
  }
};
applyLook();
