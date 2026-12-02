(() => {
  const copyIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="9" y="9" width="11" height="11" rx="2"></rect><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"></path></svg>';
  const copiedIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m5 12 4 4L19 6"></path></svg>';
  const errorIcon = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9"></circle><path d="m9 9 6 6m0-6-6 6"></path></svg>';

  async function writeClipboard(text, button) {
    if (navigator.clipboard && globalThis.isSecureContext) {
      try {
        await navigator.clipboard.writeText(text);
        return;
      } catch {}
    }

    const input = document.createElement('textarea');
    input.className = 'code-copy-input';
    input.value = text;
    input.readOnly = true;
    document.body.append(input);
    try {
      input.focus({preventScroll: true});
      input.select();
      input.setSelectionRange(0, text.length);
      if (!document.execCommand('copy')) throw new Error('Copy command was rejected.');
    } finally {
      input.remove();
      button.focus({preventScroll: true});
    }
  }

  for (const code of document.querySelectorAll('pre > code')) {
    const pre = code.parentElement;
    const frame = document.createElement('div');
    const button = document.createElement('button');
    const icon = document.createElement('span');
    const announcement = document.createElement('span');
    let resetTimer;

    frame.className = 'code-frame';
    button.className = 'code-copy';
    button.type = 'button';
    button.setAttribute('aria-label', 'Copy code');
    button.title = 'Copy code';
    icon.className = 'code-copy-icon';
    icon.setAttribute('aria-hidden', 'true');
    icon.innerHTML = copyIcon;
    announcement.className = 'code-copy-label';
    announcement.setAttribute('role', 'status');
    button.append(icon, announcement);
    pre.before(frame);
    frame.append(pre, button);

    button.addEventListener('click', async () => {
      clearTimeout(resetTimer);
      button.disabled = true;
      try {
        await writeClipboard(code.textContent, button);
        icon.innerHTML = copiedIcon;
        button.classList.add('is-copied');
        button.classList.remove('is-copy-error');
        button.setAttribute('aria-label', 'Code copied');
        button.title = 'Copied';
        announcement.textContent = 'Code copied to clipboard.';
      } catch {
        icon.innerHTML = errorIcon;
        button.classList.add('is-copy-error');
        button.classList.remove('is-copied');
        button.setAttribute('aria-label', 'Copy failed');
        button.title = 'Copy failed. Select the code and copy it manually.';
        announcement.textContent = 'Could not copy the code. Select it and copy it manually.';
      } finally {
        button.disabled = false;
        resetTimer = setTimeout(() => {
          icon.innerHTML = copyIcon;
          button.classList.remove('is-copied', 'is-copy-error');
          button.setAttribute('aria-label', 'Copy code');
          button.title = 'Copy code';
          announcement.textContent = '';
        }, 2000);
      }
    });
  }
})();
