(() => {
  "use strict";

  const TAGS = [
    { id: "fix", label: "Fix" },
    { id: "drift", label: "Drift" },
    { id: "critical-path", label: "Critical Path" },
    { id: "question", label: "Domanda" },
    { id: "remove", label: "Rimuovi" },
  ];

  const state = {
    token: "",
    payload: null,
    activeTab: "diff",
    diffMode: "unified", // unified | split
    sidebarOpen: true,
    fileFilter: "",
    fileFacet: "all", // all | critical | commented | findings
    activeFileIdx: 0,
    activeDocIdx: 0,
    collapsedFiles: new Set(),
    verdict: "approve",
    verdictTouched: false,
    direction: "on-track",
    note: "",
    diffComments: [], // {id, path, side, startLine, endLine, tag, comment}
    docComments: [], // {id, file, startLine, endLine, quote, tag, comment}
    choices: {},
    visualPins: [],
    pick: "",
    findingDecisions: {}, // id -> {decision, note}
    acStatus: {}, // id -> pass|fail|na
    composer: null, // {path, side, startLine, endLine, tag, text}
    docComposer: null, // {file, startLine, endLine, quote, tag, text}
    selPopover: null,
    submitting: false,
    done: false,
    nextID: 1,
  };

  const $ = (id) => document.getElementById(id);

  function initTheme() {
    let saved = null;
    try { saved = localStorage.getItem("lavagna-theme"); } catch {}
    const prefersDark = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches;
    const theme = saved || (prefersDark ? "dark" : "light");
    applyTheme(theme);
  }

  function applyTheme(theme) {
    document.documentElement.dataset.theme = theme;
    try { localStorage.setItem("lavagna-theme", theme); } catch {}
    const btn = $("theme-toggle");
    if (btn) btn.textContent = theme === "dark" ? "☀" : "☾";
  }

  function toggleTheme() {
    applyTheme(document.documentElement.dataset.theme === "dark" ? "light" : "dark");
  }

  let toastTimer = null;
  function showToast(msg) {
    const el = $("toast");
    el.textContent = msg;
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { el.hidden = true; }, 2200);
  }

  function el(tag, attrs = {}, children = []) {
    const node = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs)) {
      if (v === null || v === undefined || v === false) continue;
      if (k === "class") node.className = v;
      else if (k === "text") node.textContent = v;
      else if (k === "html") node.innerHTML = v;
      else if (k.startsWith("on") && typeof v === "function") node.addEventListener(k.slice(2), v);
      else if (k === "dataset") Object.assign(node.dataset, v);
      else node.setAttribute(k, v === true ? "" : String(v));
    }
    for (const c of Array.isArray(children) ? children : [children]) {
      if (c === null || c === undefined || c === false) continue;
      node.appendChild(typeof c === "string" ? document.createTextNode(c) : c);
    }
    return node;
  }

  async function boot() {
    initTheme();
    bindGlobalUI();
    try {
      const resp = await fetch("data", { credentials: "same-origin" });
      if (!resp.ok) throw new Error("HTTP " + resp.status);
      const data = await resp.json();
      state.token = data.token;
      state.payload = data.payload;
      if (state.payload.title) document.title = state.payload.title + " — lavagna";

      // Seed any pre-populated AC status from findings JSON
      for (const ac of state.payload.acs || []) {
        if (ac.status) state.acStatus[ac.id] = ac.status;
      }

      // Select initial tab
      const tabs = availableTabs();
      state.activeTab = tabs[0]?.id || "diff";
      if (window.innerWidth <= 820) state.sidebarOpen = false;

      renderChrome();
      renderCompass();
      renderWorkspace();
      updateFooter();
      $("app").dataset.state = "ready";
      $("footer").hidden = false;
    } catch (err) {
      $("loading-card").textContent = "Impossibile caricare la review: " + err.message;
    }
  }

  function availableTabs() {
    const p = state.payload;
    const out = [];
    if (p.diff) out.push({ id: "diff", label: "Diff", count: (p.diff.files || []).length });
    if (p.docs && p.docs.length) out.push({ id: "docs", label: "Spec", count: p.docs.length });
    if (p.visuals && p.visuals.length) out.push({ id: "visuals", label: "Visual", count: p.visuals.length });
    return out;
  }

  function renderChrome() {
    const p = state.payload;
    const meta = [];
    if (p.repo) meta.push(p.repo);
    if (p.branch) meta.push(p.branch);
    if (p.range) meta.push(p.range);
    $("brand-meta").textContent = meta.join(" · ");

    const tabs = availableTabs();
    const nav = $("tabs");
    nav.innerHTML = "";
    if (tabs.length > 1) {
      nav.hidden = false;
      tabs.forEach((t, idx) => {
        const btn = el("button", {
          type: "button",
          class: "tab-btn" + (state.activeTab === t.id ? " on" : ""),
          onclick: () => switchTab(t.id),
          title: `${t.label} (${idx + 1})`,
        }, [
          t.label,
          el("span", { class: "tab-count", text: String(t.count) }),
        ]);
        nav.appendChild(btn);
      });
    } else {
      nav.hidden = true;
    }
  }

  function switchTab(id) {
    state.activeTab = id;
    renderChrome();
    renderWorkspace();
  }

  function renderCompass() {
    const p = state.payload;
    const c = p.compass || {};
    const bar = $("compass");
    const hasDetails =
      (c.invariants && c.invariants.length) ||
      (c.avoid && c.avoid.length) ||
      (c.compassDocs && c.compassDocs.length) ||
      (p.acs && p.acs.length) ||
      (p.findings && p.findings.length);

    bar.hidden = false;
    const pill = $("scope-pill");
    const scopeMap = {
      focused: "Focused",
      wide: "Wide Scope",
      critical: `Critical Path (${c.criticalFiles || 0})`,
    };
    pill.textContent = scopeMap[c.scope] || "Focused";
    pill.dataset.scope = c.scope || "focused";

    const goalText = c.goal || c.direction || p.title || "Controlla direzione e critical path";
    $("compass-goal").textContent = goalText;

    const subParts = [];
    if (c.goal && c.direction) subParts.push("Direzione: " + c.direction);
    else if (c.source) subParts.push("Bussola: " + c.source);
    if (c.totalFiles > 0) subParts.push(`${c.totalFiles} file · +${c.totalAdds} / -${c.totalDels}`);
    if (p.findings && p.findings.length) subParts.push(`${p.findings.length} finding`);
    if (p.acs && p.acs.length) subParts.push(`${p.acs.length} AC`);
    $("compass-sub").textContent = subParts.join(" · ");

    // Blast radius bar
    const blastWrap = $("blast-wrap");
    const blastBar = $("blast-bar");
    const blastLegend = $("blast-legend");
    blastBar.innerHTML = "";
    blastLegend.innerHTML = "";
    const blast = c.blastRadius || [];
    if (blast.length > 0) {
      blastWrap.hidden = false;
      const totalChurn = blast.reduce((acc, m) => acc + Math.max(1, m.adds + m.dels), 0);
      blast.forEach((m, i) => {
        const w = Math.max(4, Math.round((Math.max(1, m.adds + m.dels) / totalChurn) * 100));
        const cls = "blast-seg " + (m.criticalCount > 0 ? "critical" : `seg-${(i % 5) + 1}`);
        const seg = el("div", {
          class: cls,
          title: `${m.area}: ${m.files} file (+${m.adds}/-${m.dels})${m.criticalCount ? " · critical" : ""}`,
        });
        seg.style.width = w + "%";
        blastBar.appendChild(seg);
        if (i < 4) {
          blastLegend.appendChild(el("span", { class: "blast-item" }, [
            el("span", { class: "blast-swatch" + (m.criticalCount > 0 ? " critical" : "") }),
            `${m.area} (${m.files})`,
          ]));
        }
      });
    } else {
      blastWrap.hidden = true;
    }

    // Signals row
    const sigBox = $("compass-signals");
    sigBox.innerHTML = "";
    if (c.signals && c.signals.length) {
      sigBox.hidden = false;
      c.signals.forEach((s) => sigBox.appendChild(el("span", { class: "signal-chip", text: s })));
    } else {
      sigBox.hidden = true;
    }

    // Drawer toggle label
    const toggleBtn = $("compass-toggle");
    toggleBtn.hidden = !hasDetails;
    if (hasDetails) {
      const parts = [];
      if (p.acs?.length) parts.push(`AC (${p.acs.length})`);
      if (p.findings?.length) parts.push(`Finding (${p.findings.length})`);
      if (!parts.length) parts.push("Bussola");
      $("compass-toggle-label").textContent = parts.join(" · ");
      renderCompassDrawer();
    }
  }

  function renderCompassDrawer() {
    const p = state.payload;
    const c = p.compass || {};
    const drawer = $("compass-drawer");
    drawer.innerHTML = "";

    if ((c.invariants && c.invariants.length) || (c.avoid && c.avoid.length) || (c.compassDocs && c.compassDocs.length)) {
      const card = el("div", { class: "drawer-card" }, [
        el("h3", { text: c.configPresent ? "Bussola (.lavagna.json)" : "Bussola progetto" }),
      ]);
      const list = el("ul", { class: "drawer-list" });
      (c.invariants || []).forEach((inv) => list.appendChild(el("li", { text: "Invariante: " + inv })));
      (c.avoid || []).forEach((av) => list.appendChild(el("li", { class: "drawer-avoid", text: "Evita: " + av })));
      if (!c.configPresent && c.compassDocs) {
        c.compassDocs.slice(0, 4).forEach((d) => {
          list.appendChild(el("li", { text: d.path + (d.summary ? " — " + d.summary : "") }));
        });
      }
      card.appendChild(list);
      drawer.appendChild(card);
    }

    if (p.acs && p.acs.length) {
      const card = el("div", { class: "drawer-card" }, [
        el("h3", { text: `Acceptance Criteria (${p.acs.length})` }),
      ]);
      const acList = el("div", { class: "ac-list" });
      p.acs.forEach((ac) => {
        const cur = state.acStatus[ac.id] || "";
        const row = el("div", { class: "ac-row" }, [
          el("div", {}, [el("span", { class: "ac-id", text: ac.id }), ac.text]),
          el("div", { class: "ac-btns" }, [
            ...[["pass", "Pass"], ["fail", "Fail"], ["na", "N/A"]].map(([val, lbl]) =>
              el("button", {
                type: "button",
                class: "mini-pill" + (cur === val ? " on-" + val : ""),
                text: lbl,
                onclick: () => {
                  if (state.acStatus[ac.id] === val) delete state.acStatus[ac.id];
                  else state.acStatus[ac.id] = val;
                  if (val === "fail") autoSuggestChanges();
                  renderCompassDrawer();
                  updateFooter();
                },
              })
            ),
          ]),
        ]);
        acList.appendChild(row);
      });
      card.appendChild(acList);
      drawer.appendChild(card);
    }

    if (p.findings && p.findings.length) {
      const card = el("div", { class: "drawer-card" }, [
        el("h3", { text: `Findings (${p.findings.length})` }),
      ]);
      const deck = el("div", { class: "finding-deck" });
      p.findings.forEach((f) => {
        deck.appendChild(renderFindingCard(f, true));
      });
      card.appendChild(deck);
      drawer.appendChild(card);
    }
  }

  function renderFindingCard(f, compact) {
    const dec = state.findingDecisions[f.id] || { decision: "", note: "" };
    const card = el("div", { class: `finding-card sev-${f.severity || "act_on"}` });
    const head = el("div", { class: "finding-head" }, [
      el("span", { class: "sev-pill", text: f.severity || "finding" }),
      el("strong", { text: f.id }),
      el("span", { text: f.title }),
    ]);
    if (compact && f.path) {
      head.appendChild(el("button", {
        type: "button",
        class: "mini-pill",
        text: f.path + (f.line ? ":" + f.line : ""),
        onclick: () => jumpToFile(f.path),
      }));
    }
    card.appendChild(head);
    if (f.detail) card.appendChild(el("p", { class: "finding-detail", text: f.detail }));

    const actions = el("div", { class: "finding-actions" });
    [["fix", "Fix"], ["waive", "Waive"], ["defer", "Defer"], ["dismiss", "Dismiss"]].forEach(([val, lbl]) => {
      actions.appendChild(el("button", {
        type: "button",
        class: "mini-pill" + (dec.decision === val ? " on-" + val : ""),
        text: lbl,
        onclick: () => {
          if (dec.decision === val) {
            delete state.findingDecisions[f.id];
          } else {
            state.findingDecisions[f.id] = { decision: val, note: dec.note || "" };
            if (val === "fix") autoSuggestChanges();
          }
          renderCompassDrawer();
          if (state.activeTab === "diff") renderDiffContent();
          updateFooter();
        },
      }));
    });
    const noteInput = el("input", {
      type: "text",
      class: "finding-note",
      placeholder: "Nota opzionale…",
      value: dec.note || "",
      oninput: (e) => {
        const cur = state.findingDecisions[f.id] || { decision: "fix", note: "" };
        cur.note = e.target.value;
        state.findingDecisions[f.id] = cur;
        updateFooter();
      },
    });
    actions.appendChild(noteInput);
    card.appendChild(actions);
    return card;
  }

  function renderWorkspace() {
    hideSelectionPopover();
    const ws = $("workspace");
    ws.innerHTML = "";
    if (state.activeTab === "diff" && state.payload.diff) {
      renderDiffView(ws);
      return;
    }
    if (state.activeTab === "docs" && state.payload.docs && state.payload.docs.length) {
      renderDocsView(ws);
      return;
    }
    ws.appendChild(el("div", { class: "empty-state", text: "Nessun contenuto da visualizzare." }));
  }

  function renderDocsView(ws) {
    const docs = state.payload.docs || [];
    const doc = docs[state.activeDocIdx] || docs[0];
    if (!doc) return;

    const layout = el("div", { class: "doc-layout" });

    // Sidebar: multi-doc switcher, TOC, and staged annotations on this doc
    const sidebar = el("aside", { class: "doc-sidebar" + (state.sidebarOpen ? "" : " collapsed") });

    if (docs.length > 1) {
      const sw = el("div", { class: "doc-switcher" });
      docs.forEach((d, idx) => {
        const cnt = state.docComments.filter((c) => c.file === d.path).length;
        sw.appendChild(el("button", {
          type: "button",
          class: "file-item" + (idx === state.activeDocIdx ? " active" : ""),
          onclick: () => {
            state.activeDocIdx = idx;
            state.docComposer = null;
            renderWorkspace();
          },
        }, [
          el("span", { class: "st-badge st-M", text: "MD" }),
          el("div", { class: "file-path-col" }, [
            el("div", { class: "file-base", text: d.title }),
            el("div", { class: "file-dir", text: d.path }),
          ]),
          cnt > 0 ? el("span", { class: "cnt-tag", text: String(cnt) }) : null,
        ]));
      });
      sidebar.appendChild(el("div", {}, [
        el("div", { class: "doc-section-title", text: `Documenti (${docs.length})` }),
        sw,
      ]));
    }

    if (doc.toc && doc.toc.length) {
      const tocList = el("div", { class: "toc-list" });
      doc.toc.forEach((entry) => {
        tocList.appendChild(el("button", {
          type: "button",
          class: `toc-item lvl-${entry.level}`,
          text: entry.text,
          title: `${entry.text} (L${entry.line})`,
          onclick: () => {
            const target = document.getElementById(entry.id);
            if (target) target.scrollIntoView({ behavior: "smooth", block: "start" });
          },
        }));
      });
      sidebar.appendChild(el("div", {}, [
        el("div", { class: "doc-section-title", text: "Indice" }),
        tocList,
      ]));
    }

    const docAnns = state.docComments.filter((c) => c.file === doc.path);
    const annList = el("div", { class: "doc-ann-list" });
    if (docAnns.length === 0) {
      annList.appendChild(el("div", { style: "font-size:12px; color:var(--muted); padding:2px 6px;", text: "Seleziona un testo o clicca + su un blocco." }));
    } else {
      docAnns.forEach((a) => {
        const tagObj = TAGS.find((t) => t.id === a.tag) || TAGS[0];
        annList.appendChild(el("button", {
          type: "button",
          class: "doc-ann-item",
          onclick: () => {
            const blk = document.querySelector(`.md-block[data-line-start="${a.startLine}"]`);
            if (blk) blk.scrollIntoView({ behavior: "smooth", block: "center" });
          },
        }, [
          el("div", { style: "display:flex; justify-content:space-between; gap:6px; font-weight:700;" }, [
            el("span", { text: tagObj.label }),
            el("span", { style: "color:var(--muted);", text: formatLines(a.startLine, a.endLine) }),
          ]),
          a.quote && el("div", { class: "doc-ann-quote", text: "“" + a.quote + "”" }),
          el("div", { text: a.comment }),
        ]));
      });
    }
    sidebar.appendChild(el("div", {}, [
      el("div", { class: "doc-section-title", text: `Annotazioni (${docAnns.length})` }),
      annList,
    ]));

    layout.appendChild(sidebar);

    // Main document pane
    const main = el("div", { class: "doc-main" });
    const toolbar = el("div", { class: "diff-toolbar" }, [
      el("div", { class: "toolbar-left" }, [
        el("button", {
          type: "button",
          class: "ghost-btn compact",
          text: state.sidebarOpen ? "Nascondi indice (f)" : "Mostra indice (f)",
          onclick: () => {
            state.sidebarOpen = !state.sidebarOpen;
            renderWorkspace();
          },
        }),
        el("span", { style: "font-size:12px; color:var(--muted);", text: "Seleziona qualsiasi testo o clicca + a lato di un blocco per annotare" }),
      ]),
      el("div", { class: "toolbar-right" }, [
        el("span", { style: "font-size:12px; color:var(--muted);", text: `${doc.lines} righe` }),
      ]),
    ]);
    main.appendChild(toolbar);

    const scroll = el("div", { class: "doc-scroll", id: "doc-scroll" });
    const sheet = el("article", { class: "doc-sheet" });
    sheet.appendChild(el("div", { class: "doc-sheet-meta" }, [
      el("span", { class: "doc-sheet-path", text: doc.path }),
      el("span", { text: `${doc.lines} righe · ${(doc.decisions || []).length ? doc.decisions.length + " decisioni · " : ""}${docAnns.length} annotazioni` }),
    ]));

    const body = el("div", { class: "md-body", id: "md-body", html: doc.html });
    enhanceDocBody(body, doc);
    sheet.appendChild(body);
    scroll.appendChild(sheet);
    main.appendChild(scroll);
    layout.appendChild(main);

    ws.appendChild(layout);

    const ta = body.querySelector(".composer-box textarea");
    if (ta) ta.focus();
  }

  function formatLines(s, e) {
    if (!s) return "";
    return s === e || !e ? `L${s}` : `L${s}-${e}`;
  }

  function enhanceDocBody(body, doc) {
    // Wire interactive grilling decision option buttons
    body.querySelectorAll(".md-opt-btn").forEach((btn) => {
      const decID = btn.dataset.decision;
      const optID = btn.dataset.option;
      if (state.choices[decID] === optID) btn.classList.add("on");
      btn.addEventListener("click", () => {
        if (state.choices[decID] === optID) delete state.choices[decID];
        else state.choices[decID] = optID;
        body.querySelectorAll(`.md-opt-btn[data-decision="${CSS.escape(decID)}"]`).forEach((b) => {
          b.classList.toggle("on", state.choices[decID] === b.dataset.option);
        });
        updateFooter();
      });
    });

    // Add margin `+` button and render anchored comments / composer on every block
    const blocks = [...body.querySelectorAll(".md-block")];
    blocks.forEach((blk) => {
      const sLine = Number(blk.dataset.lineStart || 0);
      const eLine = Number(blk.dataset.lineEnd || sLine);
      if (!sLine) return;

      const addBtn = el("button", {
        type: "button",
        class: "block-add-btn",
        title: `Annota blocco (${formatLines(sLine, eLine)})`,
        text: "+",
        onclick: (ev) => {
          ev.stopPropagation();
          const preview = (blk.textContent || "").replace(/^\+/, "").trim().slice(0, 110);
          openDocComposer(doc.path, sLine, eLine, preview, "fix");
        },
      });
      blk.prepend(addBtn);

      const anns = state.docComments.filter((c) => c.file === doc.path && c.startLine === sLine);
      const hasComp = state.docComposer && state.docComposer.file === doc.path && state.docComposer.startLine === sLine;
      if (anns.length > 0) blk.classList.add("has-comment");

      if (anns.length > 0 || hasComp) {
        const slot = el("div", { class: "doc-inline-slot" });
        anns.forEach((a) => {
          const tagObj = TAGS.find((t) => t.id === a.tag) || TAGS[0];
          slot.appendChild(el("div", { class: "comment-card", dataset: { tag: a.tag } }, [
            el("div", { class: "comment-meta" }, [
              el("span", { class: "comment-tag", text: tagObj.label }),
              el("span", { text: formatLines(a.startLine, a.endLine) }),
              el("button", {
                type: "button",
                class: "comment-del",
                text: "Rimuovi",
                onclick: () => {
                  state.docComments = state.docComments.filter((x) => x.id !== a.id);
                  renderWorkspace();
                  updateFooter();
                },
              }),
            ]),
            a.quote && el("div", { class: "quote-pill", text: "“" + a.quote + "”" }),
            el("div", { class: "comment-body", text: a.comment }),
          ]));
        });

        if (hasComp) {
          slot.appendChild(buildDocComposer(state.docComposer));
        }
        blk.insertAdjacentElement("afterend", slot);
      }
    });

    // Mouse text selection → floating 1-click comment popover
    body.addEventListener("mouseup", () => {
      setTimeout(() => inspectDocSelection(body, doc), 10);
    });
  }

  function inspectDocSelection(body, doc) {
    const sel = window.getSelection();
    if (!sel || sel.isCollapsed || sel.rangeCount === 0) {
      hideSelectionPopover();
      return;
    }
    const text = sel.toString().trim();
    if (text.length < 2) {
      hideSelectionPopover();
      return;
    }
    const range = sel.getRangeAt(0);
    const startNode = range.startContainer.nodeType === 1 ? range.startContainer : range.startContainer.parentElement;
    const endNode = range.endContainer.nodeType === 1 ? range.endContainer : range.endContainer.parentElement;
    if (!startNode || !body.contains(startNode)) {
      hideSelectionPopover();
      return;
    }
    const startBlock = startNode.closest(".md-block");
    const endBlock = endNode?.closest?.(".md-block") || startBlock;
    if (!startBlock) {
      hideSelectionPopover();
      return;
    }
    const sLine = Number(startBlock.dataset.lineStart || 1);
    const eLine = Number(endBlock?.dataset.lineEnd || startBlock.dataset.lineEnd || sLine);
    const quote = text.replace(/\s+/g, " ").slice(0, 180);
    const rect = range.getBoundingClientRect();
    showSelectionPopover(rect, doc.path, sLine, eLine, quote);
  }

  function showSelectionPopover(rect, file, startLine, endLine, quote) {
    hideSelectionPopover();
    const pop = el("div", { class: "sel-popover", id: "sel-popover" }, [
      el("button", {
        type: "button",
        text: "Commenta",
        onclick: () => openDocComposer(file, startLine, endLine, quote, "fix"),
      }),
      el("button", {
        type: "button",
        text: "Drift",
        onclick: () => openDocComposer(file, startLine, endLine, quote, "drift"),
      }),
      el("button", {
        type: "button",
        text: "Critical Path",
        onclick: () => openDocComposer(file, startLine, endLine, quote, "critical-path"),
      }),
      el("button", {
        type: "button",
        text: "Domanda",
        onclick: () => openDocComposer(file, startLine, endLine, quote, "question"),
      }),
    ]);
    document.body.appendChild(pop);
    const top = Math.max(58, rect.top - 42);
    const left = Math.min(window.innerWidth - pop.offsetWidth - 12, Math.max(12, rect.left + rect.width / 2 - pop.offsetWidth / 2));
    pop.style.top = top + "px";
    pop.style.left = left + "px";
    state.selPopover = pop;
  }

  function hideSelectionPopover() {
    if (state.selPopover) {
      state.selPopover.remove();
      state.selPopover = null;
    }
  }

  function openDocComposer(file, startLine, endLine, quote, tag) {
    hideSelectionPopover();
    try { window.getSelection()?.removeAllRanges(); } catch {}
    state.docComposer = { file, startLine, endLine, quote, tag: tag || "fix", text: "" };
    const scroll = $("doc-scroll");
    const top = scroll ? scroll.scrollTop : 0;
    renderWorkspace();
    const newScroll = $("doc-scroll");
    if (newScroll) newScroll.scrollTop = top;
  }

  function buildDocComposer(comp) {
    const box = el("div", { class: "composer-box" });
    box.appendChild(el("div", { class: "composer-head" }, [
      el("strong", { text: `Annotazione ${formatLines(comp.startLine, comp.endLine)}` }),
    ]));
    if (comp.quote) {
      box.appendChild(el("div", { class: "quote-pill", text: "“" + comp.quote + "”" }));
    }
    const tagRow = el("div", { class: "tag-row" });
    TAGS.forEach((t) => {
      tagRow.appendChild(el("button", {
        type: "button",
        class: "tag-chip" + (comp.tag === t.id ? " on" : ""),
        dataset: { tag: t.id },
        text: t.label,
        onclick: () => {
          comp.tag = t.id;
          const scroll = $("doc-scroll");
          const top = scroll ? scroll.scrollTop : 0;
          renderWorkspace();
          if ($("doc-scroll")) $("doc-scroll").scrollTop = top;
        },
      }));
    });
    box.appendChild(tagRow);

    const ta = el("textarea", {
      placeholder: "Scrivi il feedback su questo passaggio…",
      oninput: (ev) => { comp.text = ev.target.value; },
      onkeydown: (ev) => {
        if (ev.key === "Escape") {
          ev.stopPropagation();
          state.docComposer = null;
          renderWorkspace();
        } else if (ev.key === "Enter" && (ev.metaKey || ev.ctrlKey)) {
          ev.preventDefault();
          ev.stopPropagation();
          saveDocComposer();
        }
      },
    });
    ta.value = comp.text || "";
    box.appendChild(ta);

    box.appendChild(el("div", { class: "composer-actions" }, [
      el("span", { class: "composer-tip", text: "⌘/⌃+Enter per salvare · Esc per annullare" }),
      el("div", { style: "display:flex; gap:6px;" }, [
        el("button", {
          type: "button",
          class: "ghost-btn compact",
          text: "Annulla",
          onclick: () => { state.docComposer = null; renderWorkspace(); },
        }),
        el("button", {
          type: "button",
          class: "primary-btn",
          style: "padding:5px 12px; font-size:12.5px;",
          text: "Aggiungi annotazione",
          onclick: saveDocComposer,
        }),
      ]),
    ]));
    return box;
  }

  function saveDocComposer() {
    const c = state.docComposer;
    if (!c) return;
    const text = (c.text || "").trim();
    if (!text) {
      showToast("Scrivi un commento prima di salvare");
      return;
    }
    state.docComments.push({
      id: state.nextID++,
      file: c.file,
      startLine: c.startLine,
      endLine: c.endLine,
      quote: c.quote || "",
      tag: c.tag || "fix",
      comment: text,
    });
    if (c.tag === "drift" && state.direction === "on-track") setDirection("drift");
    if (c.tag === "critical-path" && state.direction === "on-track") setDirection("critical-path");
    autoSuggestChanges();
    state.docComposer = null;
    const scroll = $("doc-scroll");
    const top = scroll ? scroll.scrollTop : 0;
    renderWorkspace();
    if ($("doc-scroll")) $("doc-scroll").scrollTop = top;
    updateFooter();
  }

  function filteredFiles() {
    const files = state.payload.diff?.files || [];
    const q = state.fileFilter.trim().toLowerCase();
    return files.filter((f) => {
      if (q && !f.path.toLowerCase().includes(q)) return false;
      if (state.fileFacet === "critical" && !f.critical) return false;
      if (state.fileFacet === "commented" && !state.diffComments.some((c) => c.path === f.path)) return false;
      if (state.fileFacet === "findings" && !(f.findingCount > 0)) return false;
      return true;
    });
  }

  function renderDiffView(ws) {
    const layout = el("div", { class: "diff-layout" });

    // Sidebar
    const sidebar = el("aside", { class: "sidebar" + (state.sidebarOpen ? "" : " collapsed"), id: "diff-sidebar" });
    const search = el("input", {
      type: "search",
      class: "filter-input",
      id: "file-filter-input",
      placeholder: "Filtra file… (/)",
      value: state.fileFilter,
      oninput: (e) => {
        state.fileFilter = e.target.value;
        renderFileTree();
        renderDiffContent();
      },
    });

    const files = state.payload.diff.files || [];
    const critCount = files.filter((f) => f.critical).length;
    const findCount = files.filter((f) => f.findingCount > 0).length;
    const pills = el("div", { class: "filter-pills" }, [
      facetBtn("all", `Tutti (${files.length})`),
      critCount > 0 && facetBtn("critical", `Critici (${critCount})`),
      findCount > 0 && facetBtn("findings", `Finding (${findCount})`),
      facetBtn("commented", "Commentati"),
    ]);
    sidebar.appendChild(el("div", { class: "sidebar-head" }, [search, pills]));
    sidebar.appendChild(el("div", { class: "file-list", id: "file-list" }));
    layout.appendChild(sidebar);

    // Main pane
    const main = el("div", { class: "diff-main" });
    const toolbar = el("div", { class: "diff-toolbar" }, [
      el("div", { class: "toolbar-left" }, [
        el("button", {
          type: "button",
          class: "ghost-btn compact",
          text: state.sidebarOpen ? "Nascondi file (f)" : "Mostra file (f)",
          onclick: () => {
            state.sidebarOpen = !state.sidebarOpen;
            renderDiffView(ws);
          },
        }),
        el("div", { class: "seg-toggle" }, [
          el("button", {
            type: "button",
            class: state.diffMode === "unified" ? "on" : "",
            text: "Unified",
            onclick: () => { state.diffMode = "unified"; renderDiffView(ws); },
          }),
          el("button", {
            type: "button",
            class: state.diffMode === "split" ? "on" : "",
            text: "Side-by-side",
            onclick: () => { state.diffMode = "split"; renderDiffView(ws); },
          }),
        ]),
      ]),
      el("div", { class: "toolbar-right" }, [
        critCount > 0 && el("button", {
          type: "button",
          class: "ghost-btn compact",
          text: "Salta al critico",
          onclick: () => jumpNext((f) => f.critical),
        }),
        el("button", {
          type: "button",
          class: "ghost-btn compact",
          text: state.collapsedFiles.size === files.length && files.length > 0 ? "Espandi tutti" : "Comprimi tutti",
          onclick: () => {
            if (state.collapsedFiles.size === files.length) state.collapsedFiles.clear();
            else files.forEach((f) => state.collapsedFiles.add(f.path));
            renderDiffContent();
          },
        }),
      ]),
    ]);
    main.appendChild(toolbar);
    main.appendChild(el("div", { class: "diff-scroll", id: "diff-scroll" }));
    layout.appendChild(main);

    ws.appendChild(layout);
    renderFileTree();
    renderDiffContent();
  }

  function facetBtn(id, label) {
    return el("button", {
      type: "button",
      class: "filter-pill" + (state.fileFacet === id ? " on" : ""),
      text: label,
      onclick: () => {
        state.fileFacet = id;
        renderWorkspace();
      },
    });
  }

  function renderFileTree() {
    const list = $("file-list");
    if (!list) return;
    list.innerHTML = "";
    const files = filteredFiles();
    if (!files.length) {
      list.appendChild(el("div", { class: "empty-state", text: "Nessun file corrisponde al filtro." }));
      return;
    }
    files.forEach((f, idx) => {
      const slash = f.path.lastIndexOf("/");
      const base = slash >= 0 ? f.path.slice(slash + 1) : f.path;
      const dir = slash >= 0 ? f.path.slice(0, slash) : "";
      const cCount = state.diffComments.filter((c) => c.path === f.path).length;

      const item = el("button", {
        type: "button",
        class: "file-item" + (idx === state.activeFileIdx ? " active" : ""),
        onclick: () => {
          state.activeFileIdx = idx;
          state.collapsedFiles.delete(f.path);
          renderFileTree();
          renderDiffContent();
          scrollToFile(f.path);
        },
      }, [
        el("span", { class: "st-badge st-" + f.status, text: f.status }),
        el("div", { class: "file-path-col" }, [
          el("div", { class: "file-base", text: base }),
          dir && el("div", { class: "file-dir", text: dir }),
        ]),
        el("div", { class: "file-badges" }, [
          f.critical && el("span", { class: "cp-tag", text: "CP" }),
          f.findingCount > 0 && el("span", { class: "find-tag", text: String(f.findingCount) }),
          cCount > 0 && el("span", { class: "cnt-tag", text: String(cCount) }),
        ]),
      ]);
      list.appendChild(item);
    });
  }

  function renderDiffContent() {
    const scroll = $("diff-scroll");
    if (!scroll) return;
    const prevTop = scroll.scrollTop;
    scroll.innerHTML = "";

    const files = filteredFiles();
    if (!files.length) {
      scroll.appendChild(el("div", {
        class: "empty-state",
        text: (state.payload.diff.files || []).length === 0
          ? "Nessuna modifica nel diff Git selezionato."
          : "Nessun file corrisponde al filtro attivo.",
      }));
      return;
    }

    const findingsByPath = {};
    for (const f of state.payload.findings || []) {
      if (!f.path) continue;
      const clean = f.path.replace(/^\.\//, "");
      (findingsByPath[clean] ||= []).push(f);
    }

    files.forEach((file) => {
      const collapsed = state.collapsedFiles.has(file.path);
      const card = el("article", {
        class: "diff-card" + (file.critical ? " is-critical" : ""),
        dataset: { file: file.path },
      });

      const titleChildren = [
        el("span", { class: "st-badge st-" + file.status, text: file.status }),
        el("span", {
          class: "diff-card-path",
          text: file.oldPath ? `${file.oldPath} → ${file.path}` : file.path,
          title: file.path,
        }),
      ];
      (file.riskTags || []).forEach((t) => {
        titleChildren.push(el("span", { class: "risk-pill", text: t }));
      });

      const head = el("div", { class: "diff-card-head" }, [
        el("div", { class: "diff-card-title" }, titleChildren),
        el("div", { class: "diff-stats" }, [
          file.adds > 0 && el("span", { class: "stat-add", text: "+" + file.adds }),
          file.dels > 0 && el("span", { class: "stat-del", text: "-" + file.dels }),
          el("button", {
            type: "button",
            class: "ghost-btn compact",
            text: collapsed ? "Espandi" : "Comprimi",
            onclick: () => {
              if (state.collapsedFiles.has(file.path)) state.collapsedFiles.delete(file.path);
              else state.collapsedFiles.add(file.path);
              renderDiffContent();
            },
          }),
        ]),
      ]);
      card.appendChild(head);

      if (!collapsed) {
        if (file.binary) {
          card.appendChild(el("div", { class: "empty-state", text: "File binario modificato." }));
        } else if (file.truncated) {
          card.appendChild(el("div", { class: "empty-state", text: "File troppo grande per il diff inline." }));
        } else if (!file.hunks || file.hunks.length === 0) {
          card.appendChild(el("div", { class: "empty-state", text: "Nessuna riga modificata (solo metadati/rinomina)." }));
        } else {
          const fileFindings = findingsByPath[file.path] || [];
          const fileTopFindings = fileFindings.filter((f) => !f.line);
          if (fileTopFindings.length) {
            const topWrap = el("div", { style: "padding:8px 12px; display:grid; gap:6px; border-bottom:1px solid var(--line-soft);" });
            fileTopFindings.forEach((f) => topWrap.appendChild(renderFindingCard(f, false)));
            card.appendChild(topWrap);
          }

          const wrap = el("div", { class: "diff-table-wrap" });
          const table = state.diffMode === "split"
            ? buildSplitTable(file, fileFindings)
            : buildUnifiedTable(file, fileFindings);
          wrap.appendChild(table);
          card.appendChild(wrap);
        }
      }
      scroll.appendChild(card);
    });

    scroll.scrollTop = prevTop;
    const activeTextarea = scroll.querySelector(".composer-box textarea");
    if (activeTextarea) activeTextarea.focus();
  }

  function isLineSelected(path, side, lineNum) {
    const c = state.composer;
    if (!c || c.path !== path || c.side !== side || !lineNum) return false;
    return lineNum >= Math.min(c.startLine, c.endLine) && lineNum <= Math.max(c.startLine, c.endLine);
  }

  function onLineClick(e, path, side, lineNum) {
    if (!lineNum) return;
    if (e.shiftKey && state.composer && state.composer.path === path && state.composer.side === side) {
      state.composer.endLine = lineNum;
    } else {
      state.composer = {
        path,
        side,
        startLine: lineNum,
        endLine: lineNum,
        tag: "fix",
        text: "",
      };
    }
    renderDiffContent();
  }

  function buildUnifiedTable(file, fileFindings) {
    const table = el("table", { class: "diff-table unified" });
    const tbody = el("tbody");
    const anchoredFindings = new Map();
    fileFindings.filter((f) => f.line > 0).forEach((f) => {
      const arr = anchoredFindings.get(f.line) || [];
      arr.push(f);
      anchoredFindings.set(f.line, arr);
    });

    file.hunks.forEach((hunk) => {
      tbody.appendChild(el("tr", { class: "hunk-row" }, [
        el("td", { colspan: 3, text: hunk.header }),
      ]));

      hunk.lines.forEach((line) => {
        const side = line.kind === "del" ? "old" : "new";
        const anchorLine = side === "old" ? line.oldLine : line.newLine;
        const selected = isLineSelected(file.path, side, anchorLine);

        const tr = el("tr", { class: `dline ${line.kind}` + (selected ? " selected" : "") });
        const oldTd = el("td", {
          class: "ln" + (line.oldLine ? " clickable" : ""),
          onclick: (e) => line.oldLine && onLineClick(e, file.path, "old", line.oldLine),
        }, [
          line.oldLine ? el("span", { class: "add-plus", text: "+" }) : null,
          line.oldLine ? String(line.oldLine) : "",
        ]);
        const newTd = el("td", {
          class: "ln" + (line.newLine ? " clickable" : ""),
          onclick: (e) => line.newLine && onLineClick(e, file.path, "new", line.newLine),
        }, [
          line.newLine ? el("span", { class: "add-plus", text: "+" }) : null,
          line.newLine ? String(line.newLine) : "",
        ]);

        const sigil = line.kind === "add" ? "+" : line.kind === "del" ? "-" : " ";
        const codeTd = el("td", { class: "code-cell" }, [
          el("span", { class: "sigil", text: sigil }),
          el("span", { html: line.html || "" }),
        ]);

        tr.append(oldTd, newTd, codeTd);
        tbody.appendChild(tr);

        appendLineAttachments(tbody, file.path, side, anchorLine, 3, anchoredFindings);
      });
    });

    table.appendChild(tbody);
    return table;
  }

  function buildSplitTable(file, fileFindings) {
    const table = el("table", { class: "diff-table split" });
    const tbody = el("tbody");
    const anchoredFindings = new Map();
    fileFindings.filter((f) => f.line > 0).forEach((f) => {
      const arr = anchoredFindings.get(f.line) || [];
      arr.push(f);
      anchoredFindings.set(f.line, arr);
    });

    file.hunks.forEach((hunk) => {
      tbody.appendChild(el("tr", { class: "hunk-row" }, [
        el("td", { colspan: 4, text: hunk.header }),
      ]));

      const pairs = pairHunkLines(hunk.lines);
      pairs.forEach(([left, right]) => {
        const leftSel = left && isLineSelected(file.path, "old", left.oldLine);
        const rightSel = right && isLineSelected(file.path, "new", right.newLine);
        const tr = el("tr", { class: "dline" });

        // Left side (old)
        if (left) {
          const lcls = left.kind === "del" ? "del" : "ctx";
          tr.append(
            el("td", {
              class: `ln clickable ${lcls}` + (leftSel ? " selected" : ""),
              style: left.kind === "del" ? "background:var(--del-gutter);color:var(--del-ink);" : "",
              onclick: (e) => onLineClick(e, file.path, "old", left.oldLine),
            }, [el("span", { class: "add-plus", text: "+" }), String(left.oldLine)]),
            el("td", {
              class: "code-cell",
              style: leftSel ? "background:var(--select-bg);" : (left.kind === "del" ? "background:var(--del-bg);" : ""),
            }, [el("span", { html: left.html || "" })])
          );
        } else {
          tr.append(el("td", { class: "ln empty-cell" }), el("td", { class: "code-cell empty-cell" }));
        }

        // Right side (new)
        if (right) {
          tr.append(
            el("td", {
              class: "ln clickable split-sep" + (rightSel ? " selected" : ""),
              style: right.kind === "add" ? "background:var(--add-gutter);color:var(--add-ink);" : "",
              onclick: (e) => onLineClick(e, file.path, "new", right.newLine),
            }, [el("span", { class: "add-plus", text: "+" }), String(right.newLine)]),
            el("td", {
              class: "code-cell",
              style: rightSel ? "background:var(--select-bg);" : (right.kind === "add" ? "background:var(--add-bg);" : ""),
            }, [el("span", { html: right.html || "" })])
          );
        } else {
          tr.append(el("td", { class: "ln empty-cell split-sep" }), el("td", { class: "code-cell empty-cell" }));
        }

        tbody.appendChild(tr);

        if (left && left.kind === "del") {
          appendLineAttachments(tbody, file.path, "old", left.oldLine, 4, null);
        }
        if (right) {
          appendLineAttachments(tbody, file.path, "new", right.newLine, 4, anchoredFindings);
        }
      });
    });

    table.appendChild(tbody);
    return table;
  }

  function pairHunkLines(lines) {
    const out = [];
    let i = 0;
    while (i < lines.length) {
      if (lines[i].kind === "ctx") {
        out.push([lines[i], lines[i]]);
        i++;
        continue;
      }
      const dels = [];
      const adds = [];
      while (i < lines.length && lines[i].kind === "del") { dels.push(lines[i]); i++; }
      while (i < lines.length && lines[i].kind === "add") { adds.push(lines[i]); i++; }
      const n = Math.max(dels.length, adds.length);
      for (let k = 0; k < n; k++) {
        out.push([dels[k] || null, adds[k] || null]);
      }
    }
    return out;
  }

  function appendLineAttachments(tbody, path, side, lineNum, colspan, anchoredFindings) {
    if (!lineNum) return;

    // Anchored findings on new-side line
    if (side === "new" && anchoredFindings && anchoredFindings.has(lineNum)) {
      anchoredFindings.get(lineNum).forEach((f) => {
        tbody.appendChild(el("tr", { class: "inline-row" }, [
          el("td", { colspan }, [renderFindingCard(f, false)]),
        ]));
      });
    }

    // Existing comments ending at this line
    const matching = state.diffComments.filter((c) => c.path === path && c.side === side && c.endLine === lineNum);
    matching.forEach((c) => {
      const rangeStr = c.startLine === c.endLine ? `L${c.startLine}` : `L${c.startLine}-${c.endLine}`;
      const tagObj = TAGS.find((t) => t.id === c.tag) || TAGS[0];
      const card = el("div", { class: "comment-card", dataset: { tag: c.tag } }, [
        el("div", { class: "comment-meta" }, [
          el("span", { class: "comment-tag", text: tagObj.label }),
          el("span", { text: `${rangeStr} (${c.side})` }),
          el("button", {
            type: "button",
            class: "comment-del",
            text: "Rimuovi",
            onclick: () => {
              state.diffComments = state.diffComments.filter((x) => x.id !== c.id);
              renderFileTree();
              renderDiffContent();
              updateFooter();
            },
          }),
        ]),
        el("div", { class: "comment-body", text: c.comment }),
      ]);
      tbody.appendChild(el("tr", { class: "inline-row" }, [el("td", { colspan }, [card])]));
    });

    // Active composer anchored at max(startLine, endLine)
    const comp = state.composer;
    if (comp && comp.path === path && comp.side === side && Math.max(comp.startLine, comp.endLine) === lineNum) {
      const s = Math.min(comp.startLine, comp.endLine);
      const e = Math.max(comp.startLine, comp.endLine);
      const rangeLabel = s === e ? `Riga ${s} (${side})` : `Righe ${s}–${e} (${side})`;

      const box = el("div", { class: "composer-box" });
      box.appendChild(el("div", { class: "composer-head" }, [
        el("strong", { text: rangeLabel }),
        el("span", { text: "Shift+click su un'altra riga per un range" }),
      ]));

      const tagRow = el("div", { class: "tag-row" });
      TAGS.forEach((t) => {
        tagRow.appendChild(el("button", {
          type: "button",
          class: "tag-chip" + (comp.tag === t.id ? " on" : ""),
          dataset: { tag: t.id },
          text: t.label,
          onclick: () => {
            comp.tag = t.id;
            renderDiffContent();
          },
        }));
      });
      box.appendChild(tagRow);

      const ta = el("textarea", {
        placeholder: "Scrivi il commento per l’agente…",
        oninput: (ev) => { comp.text = ev.target.value; },
        onkeydown: (ev) => {
          if (ev.key === "Escape") {
            ev.stopPropagation();
            state.composer = null;
            renderDiffContent();
          } else if (ev.key === "Enter" && (ev.metaKey || ev.ctrlKey)) {
            ev.preventDefault();
            ev.stopPropagation();
            saveComposer();
          }
        },
      });
      ta.value = comp.text || "";
      box.appendChild(ta);

      box.appendChild(el("div", { class: "composer-actions" }, [
        el("span", { class: "composer-tip", text: "⌘/⌃+Enter per salvare · Esc per annullare" }),
        el("div", { style: "display:flex; gap:6px;" }, [
          el("button", {
            type: "button",
            class: "ghost-btn compact",
            text: "Annulla",
            onclick: () => { state.composer = null; renderDiffContent(); },
          }),
          el("button", {
            type: "button",
            class: "primary-btn",
            style: "padding:5px 12px; font-size:12.5px;",
            text: "Aggiungi commento",
            onclick: saveComposer,
          }),
        ]),
      ]));

      tbody.appendChild(el("tr", { class: "inline-row" }, [el("td", { colspan }, [box])]));
    }
  }

  function saveComposer() {
    const c = state.composer;
    if (!c) return;
    const text = (c.text || "").trim();
    if (!text) {
      showToast("Scrivi un commento prima di salvare");
      return;
    }
    const s = Math.min(c.startLine, c.endLine);
    const e = Math.max(c.startLine, c.endLine);
    state.diffComments.push({
      id: state.nextID++,
      path: c.path,
      side: c.side,
      startLine: s,
      endLine: e,
      tag: c.tag || "fix",
      comment: text,
    });
    if (c.tag === "drift" && state.direction === "on-track") setDirection("drift");
    if (c.tag === "critical-path" && state.direction === "on-track") setDirection("critical-path");
    autoSuggestChanges();
    state.composer = null;
    renderFileTree();
    renderDiffContent();
    updateFooter();
  }

  function autoSuggestChanges() {
    if (!state.verdictTouched) {
      state.verdict = "changes";
      syncVerdictButtons();
    }
  }

  function setDirection(dir) {
    state.direction = dir;
    document.querySelectorAll(".route-btn").forEach((b) => {
      b.classList.toggle("on", b.dataset.direction === dir);
    });
    if (dir !== "on-track") autoSuggestChanges();
    updateFooter();
  }

  function syncVerdictButtons() {
    document.querySelectorAll(".verdict-btn").forEach((b) => {
      b.classList.toggle("on", b.dataset.verdict === state.verdict);
    });
  }

  function updateFooter() {
    syncVerdictButtons();
    const parts = [];
    const totalComments = state.diffComments.length + state.docComments.length + state.visualPins.length;
    if (totalComments > 0) parts.push(`${totalComments} annotaz.`);
    const choiceCount = Object.keys(state.choices).length;
    if (choiceCount > 0) parts.push(`${choiceCount} scelte`);
    const fCount = Object.keys(state.findingDecisions).length;
    if (fCount > 0) parts.push(`${fCount} finding`);
    const acCount = Object.keys(state.acStatus).length;
    if (acCount > 0) parts.push(`${acCount} AC`);
    if (state.direction === "drift") parts.push("Drift");
    if (state.direction === "critical-path") parts.push("Critical Path");

    $("staged-summary").textContent = parts.length ? parts.join(" · ") : "Pronto all'invio";
    const total = totalComments + choiceCount + fCount + acCount + (state.direction !== "on-track" ? 1 : 0);
    const badge = $("send-badge");
    badge.hidden = total === 0;
    badge.textContent = String(total);
  }

  function scrollToFile(path) {
    const card = document.querySelector(`.diff-card[data-file="${CSS.escape(path)}"]`);
    if (card) card.scrollIntoView({ behavior: "smooth", block: "start" });
  }

  function jumpToFile(path) {
    const clean = path.replace(/^\.\//, "");
    state.activeTab = "diff";
    state.fileFacet = "all";
    state.fileFilter = "";
    state.collapsedFiles.delete(clean);
    renderChrome();
    renderWorkspace();
    requestAnimationFrame(() => scrollToFile(clean));
  }

  function jumpNext(pred) {
    const files = filteredFiles();
    if (!files.length) return;
    for (let step = 1; step <= files.length; step++) {
      const idx = (state.activeFileIdx + step) % files.length;
      if (pred(files[idx])) {
        state.activeFileIdx = idx;
        state.collapsedFiles.delete(files[idx].path);
        renderFileTree();
        renderDiffContent();
        scrollToFile(files[idx].path);
        return;
      }
    }
  }

  async function submitReview() {
    if (state.submitting || state.done) return;
    state.submitting = true;
    const btn = $("send-btn");
    btn.disabled = true;

    const payload = {
      verdict: state.verdict,
      direction: state.direction,
      note: $("overall-note").value.trim(),
      diff: state.diffComments.map((c) => ({
        path: c.path,
        side: c.side,
        lines: c.startLine === c.endLine ? String(c.startLine) : `${c.startLine}-${c.endLine}`,
        tag: c.tag,
        comment: c.comment,
      })),
      doc: state.docComments.map((c) => ({
        file: c.file,
        lines: c.startLine === c.endLine ? String(c.startLine) : `${c.startLine}-${c.endLine}`,
        quote: c.quote,
        tag: c.tag,
        comment: c.comment,
      })),
      choices: state.choices,
      visual: state.visualPins,
      pick: state.pick,
      findings: state.findingDecisions,
      acs: state.acStatus,
    };

    try {
      const resp = await fetch("submit", {
        method: "POST",
        credentials: "same-origin",
        headers: {
          "Content-Type": "application/json",
          "Lavagna-Token": state.token,
        },
        body: JSON.stringify(payload),
      });
      if (!resp.ok) {
        const err = await resp.json().catch(() => ({}));
        throw new Error(err.error || "HTTP " + resp.status);
      }
      state.done = true;
      showDoneScreen("Review inviata all’agente", "Puoi tornare al terminale: la sessione è stata chiusa automaticamente.");
    } catch (err) {
      state.submitting = false;
      btn.disabled = false;
      showToast("Invio fallito: " + err.message);
    }
  }

  async function cancelReview() {
    if (state.submitting || state.done) return;
    state.submitting = true;
    try {
      await fetch("cancel", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Lavagna-Token": state.token },
      });
    } catch {}
    state.done = true;
    showDoneScreen("Review annullata", "Nessun feedback inviato. Puoi tornare al terminale.");
  }

  function showDoneScreen(title, subtitle) {
    $("compass").hidden = true;
    $("footer").hidden = true;
    $("tabs").hidden = true;
    const ws = $("workspace");
    ws.innerHTML = "";
    ws.appendChild(el("div", { class: "done-card" }, [
      el("div", { class: "done-icon", text: "✓" }),
      el("h2", { text: title }),
      el("p", { text: subtitle }),
    ]));
  }

  function bindGlobalUI() {
    $("theme-toggle").addEventListener("click", toggleTheme);
    $("help-toggle").addEventListener("click", () => { $("help-modal").hidden = false; });
    $("help-close").addEventListener("click", () => { $("help-modal").hidden = true; });
    $("help-modal").addEventListener("click", (e) => {
      if (e.target === $("help-modal")) $("help-modal").hidden = true;
    });
    $("cancel-btn").addEventListener("click", cancelReview);
    $("send-btn").addEventListener("click", submitReview);

    $("compass-toggle").addEventListener("click", () => {
      const drawer = $("compass-drawer");
      const open = drawer.hidden;
      drawer.hidden = !open;
      $("compass-toggle").setAttribute("aria-expanded", String(open));
    });

    document.querySelectorAll(".route-btn").forEach((b) => {
      b.addEventListener("click", () => setDirection(b.dataset.direction));
    });

    document.querySelectorAll(".verdict-btn").forEach((b) => {
      b.addEventListener("click", () => {
        state.verdict = b.dataset.verdict;
        state.verdictTouched = true;
        updateFooter();
      });
    });

    document.addEventListener("keydown", (e) => {
      if (state.done) return;
      if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
        // Let inline composer handle its own Ctrl/Cmd+Enter when focused inside it.
        if (e.target && e.target.closest && e.target.closest(".composer-box")) return;
        e.preventDefault();
        submitReview();
        return;
      }
      if (e.key === "Escape") {
        if (!$("help-modal").hidden) {
          $("help-modal").hidden = true;
          return;
        }
        if (state.composer) {
          state.composer = null;
          renderDiffContent();
          return;
        }
        if (state.docComposer) {
          state.docComposer = null;
          renderWorkspace();
          return;
        }
        hideSelectionPopover();
      }
      const typing = e.target && (e.target.tagName === "INPUT" || e.target.tagName === "TEXTAREA" || e.target.isContentEditable);
      if (typing || e.ctrlKey || e.metaKey || e.altKey) return;

      if (e.key === "?") {
        e.preventDefault();
        $("help-modal").hidden = !$("help-modal").hidden;
      } else if (e.key === "t") {
        toggleTheme();
      } else if (e.key === "c") {
        if (!$("compass-toggle").hidden) $("compass-toggle").click();
      } else if (e.key === "f" && (state.activeTab === "diff" || state.activeTab === "docs")) {
        state.sidebarOpen = !state.sidebarOpen;
        renderWorkspace();
      } else if (e.key === "s" && state.activeTab === "diff") {
        state.diffMode = state.diffMode === "unified" ? "split" : "unified";
        renderWorkspace();
      } else if (e.key === "/" && state.activeTab === "diff") {
        e.preventDefault();
        if (!state.sidebarOpen) { state.sidebarOpen = true; renderWorkspace(); }
        const inp = $("file-filter-input");
        if (inp) inp.focus();
      } else if ((e.key === "j" || e.key === "k") && state.activeTab === "diff") {
        const files = filteredFiles();
        if (!files.length) return;
        const delta = e.key === "j" ? 1 : -1;
        state.activeFileIdx = (state.activeFileIdx + delta + files.length) % files.length;
        state.collapsedFiles.delete(files[state.activeFileIdx].path);
        renderFileTree();
        renderDiffContent();
        scrollToFile(files[state.activeFileIdx].path);
      } else if (e.key === "1" || e.key === "2" || e.key === "3") {
        const tabs = availableTabs();
        const t = tabs[Number(e.key) - 1];
        if (t) switchTab(t.id);
      }
    });
  }

  boot();
})();
