(() => {
  const token = document.querySelector('meta[name="desktop-token"]')?.content || "";
  const state = {
    tabs: [],
    activeId: "",
    editingId: "",
    versions: new Map(),
    nav: new Map(),
    linkMeta: new Map(),
    scrollPositions: new Map(),
    theme: document.documentElement.dataset.theme || "system",
    version: "dev",
    nativeApp: Boolean(window.webkit?.messageHandlers?.md2html),
    settingsOpen: false,
    updateCheck: null,
    updateBusy: false,
  };

  let navigatingHistory = false;

  const tabListEl = document.getElementById("tab-list");
  const viewerWrapEl = document.querySelector(".viewer-wrap");
  let viewerEl = document.getElementById("viewer");
  let stagingViewerEl = null;
  let loadSeq = 0;
  const emptyEl = document.getElementById("empty-state");
  const toolbarNavEl = document.getElementById("toolbar-nav");
  const btnBackEl = document.getElementById("btn-back");
  const btnForwardEl = document.getElementById("btn-forward");
  const activeTitleEl = document.getElementById("active-title");
  const activePathEl = document.getElementById("active-path");
  const toolbarActionsEl = document.getElementById("toolbar-actions");
  const dropOverlayEl = document.getElementById("drop-overlay");
  const toastEl = document.getElementById("toast");
  const fileInputEl = document.getElementById("file-input");
  const sidebarEl = document.getElementById("sidebar");
  const resizerEl = document.getElementById("resizer");
  const settingsModalEl = document.getElementById("settings-modal");
  const settingsVersionEl = document.getElementById("settings-version");
  const updateStatusEl = document.getElementById("update-status");
  const btnSettingsEl = document.getElementById("btn-settings");
  const btnSettingsCloseEl = document.getElementById("btn-settings-close");
  const btnCheckUpdateEl = document.getElementById("btn-check-update");
  const btnApplyUpdateEl = document.getElementById("btn-apply-update");
  const btnRestartAppEl = document.getElementById("btn-restart-app");
  const themeChoiceEls = Array.from(document.querySelectorAll("[data-theme-choice]"));

  let toastTimer = null;
  function showToast(message) {
    toastEl.textContent = message;
    toastEl.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      toastEl.hidden = true;
    }, 2600);
  }

  function nativeBridge() {
    return window.webkit?.messageHandlers?.md2html || null;
  }

  async function api(path, options = {}) {
    const headers = new Headers(options.headers || {});
    if (options.method && options.method !== "GET") {
      headers.set("X-Desktop-Token", token);
    }
    if (options.body && !headers.has("Content-Type")) {
      headers.set("Content-Type", "application/json");
    }
    const resp = await fetch(path, { ...options, headers });
    if (!resp.ok) {
      const msg = (await resp.text()).trim() || resp.statusText;
      throw new Error(msg);
    }
    return resp.json();
  }

  function getActiveTab() {
    return state.tabs.find((t) => t.id === state.activeId) || null;
  }

  function getTabNav(tabId) {
    let nav = state.nav.get(tabId);
    if (!nav) {
      nav = { entries: [{ docId: "", hash: "" }], index: 0 };
      state.nav.set(tabId, nav);
    }
    return nav;
  }

  function getCurrentEntry(tab) {
    const nav = getTabNav(tab.id);
    return nav.entries[nav.index] || { docId: "", hash: "" };
  }

  function getLinkMeta(tabId, docId) {
    return state.linkMeta.get(`${tabId}:${docId}`) || null;
  }

  function versionKey(tabId, docId) {
    return docId ? `${tabId}:${docId}` : tabId;
  }

  function scrollKey(tabId, docId) {
    return docId ? `${tabId}:${docId}` : tabId;
  }

  function saveIframeScroll(iframe) {
    if (!iframe || iframe.__md2htmlRestoring) return;
    let win;
    let loc;
    try {
      win = iframe?.contentWindow;
      loc = win?.location;
    } catch (_) {
      return;
    }
    if (!win || !loc) return;
    const parsed = parseViewerLocation(loc.pathname || "");
    if (!parsed) return;
    state.scrollPositions.set(scrollKey(parsed.tabId, parsed.docId), {
      x: win.scrollX || 0,
      y: win.scrollY || 0,
    });
  }

  function restoreIframeScroll(iframe, pos) {
    if (!pos || (pos.x === 0 && pos.y === 0)) return;
    try {
      const docEl = iframe.contentDocument?.documentElement;
      const prevBehavior = docEl ? docEl.style.scrollBehavior : "";
      if (docEl) docEl.style.scrollBehavior = "auto";
      iframe.contentWindow?.scrollTo(pos.x, pos.y);
      if (docEl) docEl.style.scrollBehavior = prevBehavior;
    } catch (_) {}
  }

  function buildEntryURL(tab, entry, version) {
    const encodedTab = encodeURIComponent(tab.id);
    const encodedVer = encodeURIComponent(version || "");
    const hash = entry.hash || "";
    if (entry.docId) {
      return `/api/tabs/${encodedTab}/linked/${encodeURIComponent(entry.docId)}?v=${encodedVer}${hash}`;
    }
    return `/api/tabs/${encodedTab}/html?v=${encodedVer}${hash}`;
  }

  function parseViewerLocation(pathname) {
    const linkedMatch = pathname.match(/^\/api\/tabs\/([^/]+)\/linked\/([^/]+)$/);
    if (linkedMatch) {
      return {
        tabId: decodeURIComponent(linkedMatch[1]),
        docId: decodeURIComponent(linkedMatch[2]),
      };
    }
    const rootMatch = pathname.match(/^\/api\/tabs\/([^/]+)\/html$/);
    if (rootMatch) {
      return {
        tabId: decodeURIComponent(rootMatch[1]),
        docId: "",
      };
    }
    return null;
  }

  async function ensureLinkMeta(tabId, docId) {
    if (!docId || getLinkMeta(tabId, docId)) return;
    try {
      const meta = await api(`/api/tabs/${encodeURIComponent(tabId)}/linked/${encodeURIComponent(docId)}?meta=1`);
      state.linkMeta.set(`${tabId}:${docId}`, {
        name: meta.name || "",
        path: meta.path || "",
      });
      const active = getActiveTab();
      if (active && active.id === tabId && getCurrentEntry(active).docId === docId) {
        updateToolbar(active);
      }
    } catch (_) {}
  }

  function updateToolbar(active) {
    if (!active) {
      toolbarNavEl.hidden = true;
      btnBackEl.disabled = true;
      btnForwardEl.disabled = true;
      activeTitleEl.textContent = "No document open";
      activePathEl.textContent = "";
      toolbarActionsEl.hidden = true;
      emptyEl.hidden = false;
      document.title = "md2html";
      return;
    }

    const nav = getTabNav(active.id);
    const entry = nav.entries[nav.index] || { docId: "", hash: "" };
    toolbarNavEl.hidden = nav.entries.length <= 1;
    btnBackEl.disabled = nav.index <= 0;
    btnForwardEl.disabled = nav.index >= nav.entries.length - 1;

    if (entry.docId) {
      const meta = getLinkMeta(active.id, entry.docId);
      let title = meta?.name || "";
      if (!title) {
        try {
          title = viewerEl.contentDocument?.title || "";
        } catch (_) {}
      }
      if (!title) title = "Linked document";
      activeTitleEl.textContent = title;
      activePathEl.textContent = meta?.path || "";
      activePathEl.title = meta?.path || title;
      document.title = `${title} — md2html`;
    } else {
      activeTitleEl.textContent = active.name;
      activePathEl.textContent = active.path || active.defaultName;
      activePathEl.title = active.path || active.defaultName;
      document.title = `${active.name} — md2html`;
    }

    toolbarActionsEl.hidden = false;
    emptyEl.hidden = true;
  }

  function applyTabHash(tabId, hash) {
    const nextHash = hash || "";
    if (nextHash) {
      state.scrollPositions.delete(scrollKey(tabId, ""));
    }
    const nav = getTabNav(tabId);
    const cur = nav.entries[nav.index] || { docId: "", hash: "" };
    if (nav.entries.length === 1 && cur.docId === "" && cur.hash === "") {
      nav.entries[0] = { docId: "", hash: nextHash };
    } else if (cur.docId !== "" || cur.hash !== nextHash) {
      nav.entries = nav.entries.slice(0, nav.index + 1);
      nav.entries.push({ docId: "", hash: nextHash });
      nav.index = nav.entries.length - 1;
    }
  }

  async function openLinkInNewTab(tabId, docId, hash) {
    try {
      saveIframeScroll(viewerEl);
      const res = await api("/api/tabs/open-link", {
        method: "POST",
        body: JSON.stringify({ tabId, docId: docId || "" }),
      });
      state.tabs = res.tabs || [];
      state.activeId = res.activeId || state.activeId;
      if (res.tab?.id) {
        state.versions.set(res.tab.id, res.tab.updatedAt || Date.now());
      }
      if (state.activeId) {
        applyTabHash(state.activeId, hash || "");
      }
      render();
    } catch (err) {
      showToast(`Could not open link: ${err.message}`);
    }
  }

  function syncIframeTheme(iframe, theme) {
    if (!iframe) return;
    try {
      const doc = iframe.contentDocument;
      if (!doc?.documentElement) return;
      if (theme === "system") {
        delete doc.documentElement.dataset.theme;
      } else {
        doc.documentElement.dataset.theme = theme;
      }
      const buttons = doc.querySelectorAll(".theme-picker button[data-theme-mode]");
      for (const btn of buttons) {
        btn.setAttribute("aria-pressed", String(btn.dataset.themeMode === theme));
      }
    } catch (_) {}
  }

  function applyTheme(theme) {
    const normalized = theme === "light" || theme === "dark" ? theme : "system";
    state.theme = normalized;
    if (normalized === "system") {
      delete document.documentElement.dataset.theme;
    } else {
      document.documentElement.dataset.theme = normalized;
    }
    try {
      localStorage.setItem("md-to-html-appearance", normalized);
    } catch (_) {}
    for (const btn of themeChoiceEls) {
      const active = btn.dataset.themeChoice === normalized;
      btn.classList.toggle("active", active);
      btn.setAttribute("aria-checked", String(active));
    }
    syncIframeTheme(viewerEl, normalized);
    syncIframeTheme(stagingViewerEl, normalized);
    nativeBridge()?.postMessage({ action: "setTheme", theme: normalized });
  }

  function setUpdateStatus(message, tone = "") {
    updateStatusEl.textContent = message;
    updateStatusEl.className = "update-status" + (tone ? ` ${tone}` : "");
  }

  function setUpdateBusy(busy) {
    state.updateBusy = busy;
    btnCheckUpdateEl.disabled = busy;
    btnApplyUpdateEl.disabled = busy;
  }

  function openSettings() {
    state.settingsOpen = true;
    settingsModalEl.hidden = false;
    btnSettingsCloseEl.focus();
  }

  function closeSettings() {
    state.settingsOpen = false;
    settingsModalEl.hidden = true;
  }

  async function loadSettings() {
    try {
      const data = await api("/api/settings");
      if (data.version) {
        state.version = data.version;
        settingsVersionEl.textContent = `Version ${data.version}`;
      }
      if (typeof data.nativeApp === "boolean") {
        state.nativeApp = data.nativeApp;
      }
      applyTheme(data.theme || "system");
    } catch (_) {
      applyTheme(state.theme);
    }
  }

  async function selectTheme(theme) {
    const prev = state.theme;
    applyTheme(theme);
    try {
      const updated = await api("/api/settings", {
        method: "PATCH",
        body: JSON.stringify({ theme }),
      });
      if (updated?.theme && updated.theme !== state.theme) {
        applyTheme(updated.theme);
      }
    } catch (err) {
      applyTheme(prev);
      showToast(`Could not save theme: ${err.message}`);
    }
  }

  async function checkForUpdates() {
    if (state.updateBusy) return;
    setUpdateBusy(true);
    btnApplyUpdateEl.hidden = true;
    btnRestartAppEl.hidden = true;
    setUpdateStatus("Checking for updates…");
    try {
      const res = await api("/api/update/check", { method: "POST" });
      state.updateCheck = res;
      if (res.currentVersion) {
        state.version = res.currentVersion;
        settingsVersionEl.textContent = `Version ${res.currentVersion}`;
      }
      if (res.updateAvailable) {
        if (res.isDev) {
          setUpdateStatus(`Latest release is ${res.latestVersion}. You are running a development build.`);
        } else {
          setUpdateStatus(`New version available: ${res.latestVersion} (current: ${res.currentVersion}).`, "success");
        }
        btnApplyUpdateEl.textContent = `Update to ${res.latestVersion}`;
        btnApplyUpdateEl.hidden = false;
      } else {
        setUpdateStatus(`You're up to date (${res.currentVersion}).`, "success");
      }
    } catch (err) {
      setUpdateStatus(`Failed to check for updates: ${err.message}`, "error");
    } finally {
      setUpdateBusy(false);
    }
  }

  async function applyUpdate() {
    if (state.updateBusy) return;
    setUpdateBusy(true);
    btnRestartAppEl.hidden = true;
    const targetLabel = state.updateCheck?.latestVersion || "latest version";
    setUpdateStatus(`Downloading and installing ${targetLabel}…`);
    try {
      const res = await api("/api/update/apply", { method: "POST" });
      if (res.alreadyUpToDate) {
        btnApplyUpdateEl.hidden = true;
        setUpdateStatus(res.message || `You're up to date (${res.version}).`, "success");
        return;
      }
      btnApplyUpdateEl.hidden = true;
      setUpdateStatus(
        res.restartAvailable
          ? `${res.message} Restart to finish applying the update.`
          : res.message,
        "success"
      );
      if (res.restartAvailable && nativeBridge()) {
        btnRestartAppEl.hidden = false;
      }
      showToast(res.message);
    } catch (err) {
      setUpdateStatus(`Update failed: ${err.message}`, "error");
    } finally {
      setUpdateBusy(false);
    }
  }

  function restartApp() {
    const bridge = nativeBridge();
    if (bridge) {
      bridge.postMessage({ action: "restartApp" });
    }
  }

  function handleGlobalKeydown(e) {
    if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key === ",") {
      e.preventDefault();
      openSettings();
      return;
    }
    if (e.key === "Escape" && state.settingsOpen) {
      e.preventDefault();
      closeSettings();
    }
  }

  function attachViewerLinkHandlers(iframe) {
    let doc;
    try {
      doc = iframe.contentDocument;
    } catch (_) {
      return;
    }
    if (!doc || doc.__md2htmlLinksBound) return;
    doc.__md2htmlLinksBound = true;

    const handleNewTabClick = (e) => {
      const isCmdClick = e.type === "click" && e.button === 0 && (e.metaKey || e.ctrlKey);
      const isMiddleClick = e.type === "auxclick" && e.button === 1;
      if (!isCmdClick && !isMiddleClick) return;
      const link = e.target?.closest?.("a[href]");
      if (!link) return;
      let url;
      try {
        url = new URL(link.href, doc.baseURI);
      } catch (_) {
        return;
      }
      if (url.origin !== window.location.origin) return;
      const parsed = parseViewerLocation(url.pathname || "");
      if (!parsed) return;
      e.preventDefault();
      e.stopPropagation();
      openLinkInNewTab(parsed.tabId, parsed.docId, url.hash || "");
    };

    doc.addEventListener("click", handleNewTabClick);
    doc.addEventListener("auxclick", handleNewTabClick);
    doc.addEventListener("keydown", handleGlobalKeydown);
    try {
      iframe.contentWindow?.addEventListener("scroll", () => saveIframeScroll(iframe), { passive: true });
    } catch (_) {}
  }

  function handleViewerNavigation(iframe) {
    if (iframe !== viewerEl) return;
    let loc;
    try {
      loc = iframe.contentWindow?.location;
    } catch (_) {
      return;
    }
    if (!loc) return;
    const parsed = parseViewerLocation(loc.pathname || "");
    if (!parsed) return;

    iframe.dataset.src = (loc.pathname || "") + (loc.search || "") + (loc.hash || "");
    attachViewerLinkHandlers(iframe);

    const nav = getTabNav(parsed.tabId);
    const cur = nav.entries[nav.index] || { docId: "", hash: "" };
    const nextHash = loc.hash || "";

    if (navigatingHistory) {
      navigatingHistory = false;
    } else if (parsed.docId !== cur.docId || nextHash !== cur.hash) {
      nav.entries = nav.entries.slice(0, nav.index + 1);
      nav.entries.push({ docId: parsed.docId, hash: nextHash });
      nav.index = nav.entries.length - 1;
    }

    if (parsed.docId) {
      ensureLinkMeta(parsed.tabId, parsed.docId);
    }

    const active = getActiveTab();
    if (active && active.id === parsed.tabId) {
      updateToolbar(active);
    }
  }

  function downloadFilename(tabName) {
    let base = tabName.trim().replace(/\.(md|markdown|mdown|mkd|html|htm)$/i, "");
    base = base.replace(/[/\\:\x00-\x1f]+/g, "-").replace(/^[\s.-]+|[\s.-]+$/g, "");
    return (base || "document") + ".html";
  }

  function renderTabs() {
    tabListEl.innerHTML = "";
    if (state.tabs.length === 0) {
      const hint = document.createElement("div");
      hint.className = "tab-empty-hint";
      hint.textContent = "No files open yet. Drag a .md file into the window or click Open.";
      tabListEl.appendChild(hint);
      return;
    }

    for (const tab of state.tabs) {
      const item = document.createElement("div");
      item.className = "tab-item" + (tab.id === state.activeId ? " active" : "");
      item.setAttribute("role", "tab");
      item.setAttribute("aria-selected", String(tab.id === state.activeId));
      item.title = tab.path || tab.defaultName;

      const row = document.createElement("div");
      row.className = "tab-row";

      if (state.editingId === tab.id) {
        const input = document.createElement("input");
        input.type = "text";
        input.className = "tab-rename-input";
        input.value = tab.name;
        let finished = false;
        const commit = async () => {
          if (finished) return;
          finished = true;
          const nextName = input.value.trim();
          state.editingId = "";
          if (nextName && nextName !== tab.name) {
            try {
              const updated = await api(`/api/tabs/${encodeURIComponent(tab.id)}`, {
                method: "PATCH",
                body: JSON.stringify({ name: nextName }),
              });
              const idx = state.tabs.findIndex((t) => t.id === tab.id);
              if (idx >= 0) state.tabs[idx] = updated;
              showToast(`Renamed to "${updated.name}"`);
            } catch (err) {
              showToast(`Rename failed: ${err.message}`);
            }
          }
          render();
        };
        const cancel = () => {
          if (finished) return;
          finished = true;
          state.editingId = "";
          render();
        };
        input.addEventListener("keydown", (e) => {
          if (e.key === "Enter") {
            e.preventDefault();
            commit();
          } else if (e.key === "Escape") {
            e.preventDefault();
            cancel();
          }
        });
        input.addEventListener("blur", commit);
        row.appendChild(input);
        item.appendChild(row);
        requestAnimationFrame(() => {
          input.focus();
          input.select();
        });
      } else {
        const nameEl = document.createElement("span");
        nameEl.className = "tab-name";
        nameEl.textContent = tab.name;
        nameEl.addEventListener("dblclick", (e) => {
          e.stopPropagation();
          startRename(tab.id);
        });
        row.appendChild(nameEl);

        const actions = document.createElement("div");
        actions.className = "tab-actions";

        const renameBtn = document.createElement("button");
        renameBtn.type = "button";
        renameBtn.className = "tab-action-btn";
        renameBtn.title = "Rename tab";
        renameBtn.setAttribute("aria-label", "Rename tab");
        renameBtn.innerHTML = `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M11.5 2.5 13.5 4.5 5.2 12.8 2.5 13.5 3.2 10.8Z"/></svg>`;
        renameBtn.addEventListener("click", (e) => {
          e.stopPropagation();
          startRename(tab.id);
        });

        const closeBtn = document.createElement("button");
        closeBtn.type = "button";
        closeBtn.className = "tab-action-btn close";
        closeBtn.title = "Close tab";
        closeBtn.setAttribute("aria-label", "Close tab");
        closeBtn.innerHTML = `<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M4 4l8 8M12 4l-8 8"/></svg>`;
        closeBtn.addEventListener("click", (e) => {
          e.stopPropagation();
          closeTab(tab.id);
        });

        actions.appendChild(renameBtn);
        actions.appendChild(closeBtn);
        row.appendChild(actions);
        item.appendChild(row);
      }

      if (tab.name !== tab.defaultName) {
        const origin = document.createElement("div");
        origin.className = "tab-origin";
        origin.textContent = tab.defaultName;
        item.appendChild(origin);
      }

      const preview = document.createElement("div");
      preview.className = "tab-preview";
      preview.textContent = tab.preview || "Empty Markdown document";
      item.appendChild(preview);

      item.addEventListener("click", () => {
        if (state.editingId) return;
        selectTab(tab.id);
      });

      tabListEl.appendChild(item);
    }
  }

  function discardStagingViewer() {
    if (!stagingViewerEl) return;
    stagingViewerEl.src = "about:blank";
    stagingViewerEl.remove();
    stagingViewerEl = null;
  }

  function setViewerSrc(targetSrc, scrollKeyToRestore) {
    if (!targetSrc) {
      loadSeq++;
      discardStagingViewer();
      if (viewerEl.dataset.src) {
        const fresh = document.createElement("iframe");
        fresh.id = "viewer";
        fresh.className = "viewer-frame active";
        fresh.title = "Rendered HTML document";
        fresh.hidden = true;
        viewerEl.src = "about:blank";
        viewerEl.replaceWith(fresh);
        viewerEl = fresh;
      } else {
        viewerEl.hidden = true;
      }
      return;
    }
    if (viewerEl.dataset.src === targetSrc && !stagingViewerEl) {
      viewerEl.hidden = false;
      return;
    }

    const seq = ++loadSeq;
    discardStagingViewer();

    const next = document.createElement("iframe");
    next.className = "viewer-frame staging";
    next.title = "Rendered HTML document";
    next.dataset.src = targetSrc;
    next.addEventListener("load", () => {
      if (seq !== loadSeq) return;
      syncIframeTheme(next, state.theme);
      const savedPos = scrollKeyToRestore ? state.scrollPositions.get(scrollKeyToRestore) : null;
      const needsRestore = Boolean(savedPos && (savedPos.x > 0 || savedPos.y > 0));
      if (needsRestore) {
        next.__md2htmlRestoring = true;
      }
      try {
        void next.contentDocument?.documentElement?.offsetHeight;
      } catch (_) {}
      restoreIframeScroll(next, savedPos);
      requestAnimationFrame(() => {
        if (seq !== loadSeq) return;
        requestAnimationFrame(() => {
          if (seq !== loadSeq) return;
          const prev = viewerEl;
          next.id = "viewer";
          next.classList.remove("staging");
          next.classList.add("active");
          next.hidden = false;
          viewerEl = next;
          stagingViewerEl = null;
          if (prev && prev !== next) {
            prev.classList.remove("active");
            prev.src = "about:blank";
            prev.remove();
          }
          void next.offsetHeight;
          restoreIframeScroll(next, savedPos);
          if (!state.editingId) {
            try {
              next.focus({ preventScroll: true });
            } catch (_) {}
          }
          if (needsRestore) {
            try {
              const doc = next.contentDocument;
              const win = next.contentWindow;
              let done = false;
              let observer = null;
              let timer = null;
              const finishRestore = () => {
                if (done) return;
                done = true;
                next.__md2htmlRestoring = false;
                if (observer) observer.disconnect();
                if (timer) clearTimeout(timer);
                if (win) {
                  win.removeEventListener("wheel", finishRestore);
                  win.removeEventListener("pointerdown", finishRestore);
                  win.removeEventListener("keydown", finishRestore);
                }
              };
              const reapply = () => {
                if (done || next !== viewerEl || !win) return;
                if (win.scrollY < savedPos.y - 2 || win.scrollX < savedPos.x - 2) {
                  restoreIframeScroll(next, savedPos);
                }
              };
              doc?.fonts?.ready?.then(reapply).catch(() => {});
              if (doc?.body && win) {
                observer = new ResizeObserver(reapply);
                observer.observe(doc.body);
                timer = setTimeout(finishRestore, 1000);
                win.addEventListener("wheel", finishRestore, { passive: true, once: true });
                win.addEventListener("pointerdown", finishRestore, { passive: true, once: true });
                win.addEventListener("keydown", finishRestore, { passive: true, once: true });
              } else {
                finishRestore();
              }
            } catch (_) {
              next.__md2htmlRestoring = false;
            }
          }
          navigatingHistory = false;
          attachViewerLinkHandlers(next);
          next.addEventListener("load", () => handleViewerNavigation(next));
        });
      });
    }, { once: true });

    stagingViewerEl = next;
    viewerWrapEl.appendChild(next);
    next.src = targetSrc;
  }

  function renderMain() {
    const active = getActiveTab();
    updateToolbar(active);
    if (!active) {
      setViewerSrc("");
      return;
    }

    const entry = getCurrentEntry(active);
    const version = state.versions.get(versionKey(active.id, entry.docId)) || active.updatedAt || "";
    const targetSrc = buildEntryURL(active, entry, version);
    setViewerSrc(targetSrc, scrollKey(active.id, entry.docId));
  }

  function render() {
    renderTabs();
    renderMain();
  }

  function selectTab(id) {
    if (state.activeId === id) {
      const active = getActiveTab();
      if (active) {
        const nav = getTabNav(active.id);
        const cur = nav.entries[nav.index] || { docId: "", hash: "" };
        if (cur.docId !== "") {
          saveIframeScroll(viewerEl);
          nav.entries = nav.entries.slice(0, nav.index + 1);
          nav.entries.push({ docId: "", hash: "" });
          nav.index = nav.entries.length - 1;
          render();
        }
      }
      return;
    }
    saveIframeScroll(viewerEl);
    state.activeId = id;
    render();
  }

  function navigateHistory(delta) {
    const active = getActiveTab();
    if (!active) return;
    const nav = getTabNav(active.id);
    const nextIndex = nav.index + delta;
    if (nextIndex < 0 || nextIndex >= nav.entries.length) return;
    saveIframeScroll(viewerEl);
    nav.index = nextIndex;
    navigatingHistory = true;
    renderMain();
  }

  function startRename(id) {
    const targetId = id || state.activeId;
    if (!targetId) return;
    state.editingId = targetId;
    renderTabs();
  }

  async function closeTab(id) {
    const targetId = id || state.activeId;
    if (!targetId) return;
    try {
      const res = await api(`/api/tabs/${encodeURIComponent(targetId)}`, { method: "DELETE" });
      state.tabs = res.tabs || [];
      state.activeId = res.activeId || "";
      state.versions.delete(targetId);
      state.nav.delete(targetId);
      state.scrollPositions.delete(targetId);
      for (const key of state.scrollPositions.keys()) {
        if (key.startsWith(`${targetId}:`)) {
          state.scrollPositions.delete(key);
        }
      }
      render();
    } catch (err) {
      showToast(`Close failed: ${err.message}`);
    }
  }

  async function reloadActive() {
    const active = getActiveTab();
    if (!active) return;
    saveIframeScroll(viewerEl);
    const entry = getCurrentEntry(active);
    if (entry.docId) {
      state.versions.set(versionKey(active.id, entry.docId), String(Date.now()));
      navigatingHistory = true;
      renderMain();
      showToast("Reloaded from disk");
      return;
    }
    if (!active.path) {
      showToast("This tab was opened from memory and cannot be reloaded from disk.");
      return;
    }
    try {
      const updated = await api(`/api/tabs/${encodeURIComponent(active.id)}/reload`, { method: "POST" });
      const idx = state.tabs.findIndex((t) => t.id === updated.id);
      if (idx >= 0) state.tabs[idx] = updated;
      state.versions.set(updated.id, updated.updatedAt + "-" + Date.now());
      render();
      showToast("Reloaded from disk");
    } catch (err) {
      showToast(`Reload failed: ${err.message}`);
    }
  }

  function openFilesDialog() {
    const bridge = nativeBridge();
    if (bridge) {
      bridge.postMessage({ action: "openFiles" });
      return;
    }
    fileInputEl.value = "";
    fileInputEl.click();
  }

  async function downloadActiveHTML() {
    const active = getActiveTab();
    if (!active) return;
    const entry = getCurrentEntry(active);
    const docId = entry.docId || "";
    const meta = docId ? getLinkMeta(active.id, docId) : null;
    const filename = downloadFilename(meta?.name || active.name);
    const bridge = nativeBridge();
    if (bridge) {
      bridge.postMessage({
        action: "saveHTML",
        tabId: active.id,
        docId,
        filename,
      });
      return;
    }
    const baseURL = docId
      ? `/api/tabs/${encodeURIComponent(active.id)}/linked/${encodeURIComponent(docId)}`
      : `/api/tabs/${encodeURIComponent(active.id)}/html`;
    let includeLinked = false;
    try {
      const info = await api(`${baseURL}?download-info=1`);
      const count = info?.linkedCount || 0;
      if (count > 0) {
        const noun = count === 1 ? "Markdown file" : "Markdown files";
        includeLinked = window.confirm(
          `This document links to ${count} ${noun}.\n\nClick OK to download all ${count + 1} HTML pages as a ZIP archive, or Cancel to download this page only.`
        );
      }
    } catch (_) {}
    const a = document.createElement("a");
    if (includeLinked) {
      a.href = `${baseURL}?download=1&linked=1`;
      a.download = filename.replace(/\.html$/i, "") + ".zip";
    } else {
      a.href = `${baseURL}?download=1`;
      a.download = filename;
    }
    document.body.appendChild(a);
    a.click();
    a.remove();
  }

  async function refresh(preferredActiveId, preferredHash) {
    try {
      saveIframeScroll(viewerEl);
      const prevMap = new Map(state.tabs.map((t) => [t.id, t.updatedAt]));
      const data = await api("/api/tabs");
      state.tabs = data.tabs || [];
      for (const tab of state.tabs) {
        if (prevMap.get(tab.id) !== tab.updatedAt) {
          state.versions.set(tab.id, tab.updatedAt);
        }
      }
      if (preferredActiveId && state.tabs.some((t) => t.id === preferredActiveId)) {
        state.activeId = preferredActiveId;
      } else if (data.activeId && state.tabs.some((t) => t.id === data.activeId)) {
        state.activeId = data.activeId;
      } else if (!state.tabs.some((t) => t.id === state.activeId)) {
        state.activeId = state.tabs[0]?.id || "";
      }
      if (typeof preferredHash === "string" && state.activeId) {
        applyTabHash(state.activeId, preferredHash);
      }
      render();
    } catch (err) {
      showToast(`Sync failed: ${err.message}`);
    }
  }

  async function uploadBrowserFiles(fileList) {
    let opened = 0;
    for (const file of fileList) {
      try {
        const content = await file.text();
        const res = await api("/api/tabs/upload", {
          method: "POST",
          body: JSON.stringify({ name: file.name, content }),
        });
        state.tabs = res.tabs || [];
        state.activeId = res.activeId || state.activeId;
        state.versions.set(res.activeId, Date.now());
        opened++;
      } catch (err) {
        showToast(`Could not open ${file.name}: ${err.message}`);
      }
    }
    if (opened > 0) render();
  }

  // Native macOS bridge hooks
  window.__md2htmlRefresh = (activeId) => {
    refresh(activeId);
  };
  window.__md2htmlOpenTab = (activeId, hash) => {
    refresh(activeId, typeof hash === "string" ? hash : "");
  };
  window.__md2htmlDragState = (active) => {
    dropOverlayEl.classList.toggle("visible", Boolean(active));
  };
  window.__md2htmlMenuAction = (action) => {
    if (action === "open") openFilesDialog();
    else if (action === "save") downloadActiveHTML();
    else if (action === "close") closeTab(state.activeId);
    else if (action === "reload") reloadActive();
    else if (action === "rename") startRename(state.activeId);
    else if (action === "settings") openSettings();
  };
  window.__md2htmlToast = (msg) => showToast(msg);

  // Web drag-and-drop fallback (non-native browser view)
  let dragDepth = 0;
  window.addEventListener("dragenter", (e) => {
    if (!e.dataTransfer?.types?.includes("Files")) return;
    e.preventDefault();
    dragDepth++;
    dropOverlayEl.classList.add("visible");
  });
  window.addEventListener("dragover", (e) => {
    if (!e.dataTransfer?.types?.includes("Files")) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
  });
  window.addEventListener("dragleave", (e) => {
    if (dragDepth > 0) dragDepth--;
    if (dragDepth === 0) dropOverlayEl.classList.remove("visible");
  });
  window.addEventListener("drop", (e) => {
    dragDepth = 0;
    dropOverlayEl.classList.remove("visible");
    if (!e.dataTransfer?.files?.length) return;
    e.preventDefault();
    if (!nativeBridge()) {
      uploadBrowserFiles(Array.from(e.dataTransfer.files));
    }
  });

  // UI controls
  btnBackEl.addEventListener("click", () => navigateHistory(-1));
  btnForwardEl.addEventListener("click", () => navigateHistory(1));
  document.getElementById("btn-open").addEventListener("click", openFilesDialog);
  document.getElementById("btn-empty-open").addEventListener("click", openFilesDialog);
  document.getElementById("btn-rename").addEventListener("click", () => startRename(state.activeId));
  document.getElementById("btn-reload").addEventListener("click", reloadActive);
  document.getElementById("btn-download").addEventListener("click", downloadActiveHTML);
  activeTitleEl.addEventListener("dblclick", () => startRename(state.activeId));
  btnSettingsEl.addEventListener("click", openSettings);
  btnSettingsCloseEl.addEventListener("click", closeSettings);
  settingsModalEl.addEventListener("click", (e) => {
    if (e.target === settingsModalEl) closeSettings();
  });
  for (const btn of themeChoiceEls) {
    btn.addEventListener("click", () => selectTheme(btn.dataset.themeChoice));
  }
  btnCheckUpdateEl.addEventListener("click", checkForUpdates);
  btnApplyUpdateEl.addEventListener("click", applyUpdate);
  btnRestartAppEl.addEventListener("click", restartApp);
  window.addEventListener("keydown", handleGlobalKeydown);
  fileInputEl.addEventListener("change", () => {
    if (fileInputEl.files?.length) {
      uploadBrowserFiles(Array.from(fileInputEl.files));
    }
  });

  // Sidebar resizer
  let resizing = false;
  resizerEl.addEventListener("mousedown", (e) => {
    e.preventDefault();
    resizing = true;
    resizerEl.classList.add("dragging");
    document.body.style.cursor = "col-resize";
    viewerEl.style.pointerEvents = "none";
    if (stagingViewerEl) stagingViewerEl.style.pointerEvents = "none";
  });
  window.addEventListener("mousemove", (e) => {
    if (!resizing) return;
    const width = Math.min(440, Math.max(200, e.clientX));
    sidebarEl.style.width = `${width}px`;
  });
  window.addEventListener("mouseup", () => {
    if (!resizing) return;
    resizing = false;
    resizerEl.classList.remove("dragging");
    document.body.style.cursor = "";
    viewerEl.style.pointerEvents = "";
    if (stagingViewerEl) stagingViewerEl.style.pointerEvents = "";
  });

  loadSettings();
  refresh();
})();
