(() => {
  const modes = ['system', 'light', 'dark'];
  const key = 'md-to-html-appearance';
  let mode = 'system';

  try {
    const stored = localStorage.getItem(key);
    if (modes.includes(stored)) mode = stored;
  } catch {
    // Local files may have storage disabled.
  }

  function apply() {
    if (mode === 'system') delete document.documentElement.dataset.theme;
    else document.documentElement.dataset.theme = mode;
  }

  apply();
  document.addEventListener('DOMContentLoaded', () => {
    const control = document.querySelector('.theme-picker');
    const buttons = control.querySelectorAll('button');

    function updateButtons() {
      for (const button of buttons) {
        button.setAttribute('aria-pressed', button.dataset.themeMode === mode);
      }
    }

    updateButtons();
    control.hidden = false;
    for (const button of buttons) {
      button.addEventListener('click', () => {
        mode = button.dataset.themeMode;
        apply();
        updateButtons();
        try { localStorage.setItem(key, mode); } catch { /* Keep this page's selection. */ }
      });
    }
  });
})();
