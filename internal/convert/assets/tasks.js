(() => {
  const status = document.querySelector('.task-editor');
  const checkboxes = [...document.querySelectorAll('input[data-task-offset]')];
  const committed = new Map(checkboxes.map((checkbox) => [checkbox, checkbox.checked]));
  let revision = status.dataset.revision;
  let queue = Promise.resolve();
  let pending = 0;
  let stopped = false;

  status.textContent = checkboxes.length ? 'Checkbox changes save to Markdown.' : 'No editable task checkboxes.';
  status.hidden = false;

  function stopSaving(message) {
    stopped = true;
    for (const [checkbox, checked] of committed) {
      checkbox.checked = checked;
      checkbox.disabled = true;
    }
    status.textContent = message;
  }

  for (const checkbox of checkboxes) {
    checkbox.disabled = false;
    checkbox.addEventListener('change', () => {
      const checked = checkbox.checked;
      pending++;
      status.textContent = 'Saving checkbox changes…';
      queue = queue.then(async () => {
        if (stopped) return;
        try {
          const response = await fetch('/tasks', {
            method: 'POST',
            headers: {'Content-Type': 'application/json', 'X-Task-Token': status.dataset.token},
            body: JSON.stringify({offset: Number(checkbox.dataset.taskOffset), checked, revision}),
          });
          if (response.status === 409) {
            stopSaving('Markdown changed elsewhere. Reload this page to continue editing.');
            return;
          }
          if (!response.ok) throw new Error('Save failed');
          const saved = await response.json();
          revision = saved.revision;
          committed.set(checkbox, checked);

          if (checkbox.dataset.xmlOffset !== undefined) {
            const source = checkbox.closest('.xml-callout').querySelector('code[data-agent-xml]');
            const offset = Number(checkbox.dataset.xmlOffset);
            source.textContent = source.textContent.slice(0, offset) + saved.marker + source.textContent.slice(offset + 1);
          }

          pending--;
          if (!pending) status.textContent = 'Saved to Markdown.';
        } catch {
          stopSaving('Could not confirm the save. Reload this page to check the Markdown and continue.');
        }
      });
    });
  }
})();
