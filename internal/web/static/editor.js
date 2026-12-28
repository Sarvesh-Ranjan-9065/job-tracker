(function () {
  "use strict";

  var root = document.getElementById("draft-editor-root");
  if (!root) {
    return;
  }

  var docId = root.getAttribute("data-doc-id");
  var canEdit = root.getAttribute("data-can-edit") === "true";
  var hasPdftoppm = root.getAttribute("data-has-pdftoppm") === "true";
  var activeTab = root.getAttribute("data-initial-tab") || "structured";
  var storageKey = "jt_auto_compile_ms";
  var zoomKey = "jt_pdf_zoom_pct";

  var tabButtons = root.querySelectorAll(".tab-btn");
  var panelStructured = document.getElementById("panel-structured");
  var panelRaw = document.getElementById("panel-raw");
  var structuredForm = document.getElementById("structured-form");
  var rawForm = document.getElementById("raw-form");
  var rawInput = document.getElementById("raw-tex-input");

  var compileBtn = document.getElementById("compile-btn");
  var autoSelect = document.getElementById("auto-compile-select");
  var statusEl = document.getElementById("compile-status");
  var viewerPane = document.getElementById("pdf-viewer-pane");
  var pagesContainer = document.getElementById("pdf-pages-container");
  var pdfFallback = document.getElementById("pdf-preview-fallback");
  var pdfEmpty = document.getElementById("pdf-empty-msg");
  var downloadLink = document.getElementById("download-pdf-link");
  var lockBtn = document.getElementById("submit-lock-btn");

  var zoomOutBtn = document.getElementById("zoom-out-btn");
  var zoomInBtn = document.getElementById("zoom-in-btn");
  var zoomFitBtn = document.getElementById("zoom-fit-btn");
  var zoomLabel = document.getElementById("zoom-label");
  var fullscreenBtn = document.getElementById("fullscreen-btn");

  var hashEl = document.getElementById("doc-hash");
  var pagesEl = document.getElementById("doc-pages");
  var rawBadge = document.getElementById("raw-mode-badge");
  var errBox = document.getElementById("compile-error-box");
  var pageWarnBox = document.getElementById("page-warning-box");
  var droppedBox = document.getElementById("dropped-ids-box");

  var debounceTimer = null;
  var activeController = null;
  var zoomPct = 100;

  function applyZoom(pct) {
    zoomPct = Math.max(50, Math.min(220, Math.round(pct)));
    if (zoomLabel) {
      zoomLabel.textContent = zoomPct + "%";
    }
    if (pagesContainer) {
      pagesContainer.querySelectorAll(".pdf-paper-sheet").forEach(function (sheet) {
        sheet.style.width = zoomPct + "%";
      });
    }
    try {
      localStorage.setItem(zoomKey, String(zoomPct));
    } catch (e) {}
  }

  var savedZoom = null;
  try {
    savedZoom = parseInt(localStorage.getItem(zoomKey) || "", 10);
  } catch (e) {}
  if (savedZoom >= 50 && savedZoom <= 220) {
    applyZoom(savedZoom);
  } else {
    applyZoom(100);
  }

  if (zoomOutBtn) {
    zoomOutBtn.addEventListener("click", function () {
      applyZoom(zoomPct - 15);
    });
  }
  if (zoomInBtn) {
    zoomInBtn.addEventListener("click", function () {
      applyZoom(zoomPct + 15);
    });
  }
  if (zoomFitBtn) {
    zoomFitBtn.addEventListener("click", function () {
      applyZoom(100);
    });
  }
  if (fullscreenBtn && viewerPane) {
    fullscreenBtn.addEventListener("click", function () {
      if (document.fullscreenElement) {
        document.exitFullscreen();
      } else if (viewerPane.requestFullscreen) {
        viewerPane.requestFullscreen();
      }
    });
    document.addEventListener("fullscreenchange", function () {
      fullscreenBtn.textContent = document.fullscreenElement ? "Exit" : "Full";
    });
  }

  function renderPages(pageCount) {
    var count = pageCount > 0 ? pageCount : 1;
    var stamp = Date.now();
    if (hasPdftoppm && pagesContainer) {
      pagesContainer.innerHTML = "";
      for (var p = 1; p <= count; p++) {
        var sheet = document.createElement("div");
        sheet.className = "pdf-paper-sheet";
        sheet.style.width = zoomPct + "%";
        var img = document.createElement("img");
        img.className = "pdf-page-img";
        img.alt = "Resume page " + p;
        img.src = "/drafts/" + docId + "/page/" + p + ".png?v=" + stamp;
        sheet.appendChild(img);
        pagesContainer.appendChild(sheet);
      }
      pagesContainer.hidden = false;
    } else if (pdfFallback) {
      pdfFallback.src = "/drafts/" + docId + "/pdf?v=" + stamp;
      pdfFallback.hidden = false;
    }
    if (pdfEmpty) {
      pdfEmpty.hidden = true;
    }
    if (downloadLink) {
      downloadLink.hidden = false;
    }
    if (lockBtn) {
      lockBtn.disabled = false;
    }
  }

  function setStatus(text, isError) {
    if (!statusEl) {
      return;
    }
    statusEl.textContent = text;
    statusEl.className = isError ? "small status-err" : "small muted";
  }

  function switchTab(name) {
    activeTab = name;
    tabButtons.forEach(function (btn) {
      btn.classList.toggle("active", btn.getAttribute("data-tab-target") === name);
    });
    if (panelStructured) {
      panelStructured.hidden = name !== "structured";
    }
    if (panelRaw) {
      panelRaw.hidden = name !== "raw";
    }
  }

  tabButtons.forEach(function (btn) {
    btn.addEventListener("click", function () {
      switchTab(btn.getAttribute("data-tab-target"));
    });
  });

  // Inline bold / italic wrapping toolbar buttons.
  root.querySelectorAll(".fmt-btn").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var targetId = btn.getAttribute("data-target");
      var marker = btn.getAttribute("data-wrap") || "**";
      var ta = document.getElementById(targetId);
      if (!ta || ta.disabled) {
        return;
      }
      var start = ta.selectionStart || 0;
      var end = ta.selectionEnd || 0;
      var selected = ta.value.slice(start, end);
      var replacement = marker + (selected || "text") + marker;
      ta.value = ta.value.slice(0, start) + replacement + ta.value.slice(end);
      ta.focus();
      var caretStart = start + marker.length;
      var caretEnd = caretStart + (selected ? selected.length : 4);
      ta.setSelectionRange(caretStart, caretEnd);
      scheduleAutoCompile();
    });
  });

  function updateAlert(el, msg) {
    if (!el) {
      return;
    }
    if (msg) {
      el.textContent = msg;
      el.hidden = false;
    } else {
      el.textContent = "";
      el.hidden = true;
    }
  }

  function renderBulletWarnings(bulletWarnings) {
    if (!bulletWarnings) {
      return;
    }
    root.querySelectorAll("[data-warnings-for]").forEach(function (container) {
      var bid = container.getAttribute("data-warnings-for");
      var list = bulletWarnings[bid] || [];
      container.innerHTML = "";
      list.forEach(function (w) {
        var pill = document.createElement("span");
        pill.className = "warn-pill";
        pill.title = w.message || "";
        pill.textContent = w.code + (w.token ? ": " + w.token : "");
        container.appendChild(pill);
      });
    });
  }

  function compileNow() {
    if (!canEdit) {
      return;
    }
    var form = activeTab === "raw" ? rawForm : structuredForm;
    if (!form) {
      return;
    }
    if (debounceTimer) {
      clearTimeout(debounceTimer);
      debounceTimer = null;
    }
    if (activeController) {
      activeController.abort();
    }
    activeController = new AbortController();

    var body = new URLSearchParams(new FormData(form));
    setStatus("Compiling...", false);
    if (compileBtn) {
      compileBtn.disabled = true;
    }

    fetch(form.action, {
      method: "POST",
      headers: {
        "Accept": "application/json",
        "Content-Type": "application/x-www-form-urlencoded"
      },
      body: body.toString(),
      signal: activeController.signal
    })
      .then(function (resp) {
        return resp.json().then(function (data) {
          return { status: resp.status, data: data };
        });
      })
      .then(function (res) {
        if (compileBtn) {
          compileBtn.disabled = false;
        }
        var data = res.data || {};
        if (res.status >= 400 || data.error) {
          setStatus("Error", true);
          updateAlert(errBox, data.error || "Failed to save draft.");
          return;
        }

        if (hashEl && data.short_hash) {
          hashEl.textContent = data.short_hash;
        }
        if (pagesEl) {
          pagesEl.textContent = data.pages > 0 ? data.pages + "/" + data.max_pages : "-";
        }
        if (rawBadge) {
          rawBadge.hidden = !data.raw_mode;
        }
        if (rawInput && !data.raw_mode && typeof data.raw_tex === "string") {
          rawInput.value = data.raw_tex;
        }

        updateAlert(errBox, data.compile_error ? "PDF compilation warning: " + data.compile_error : "");
        updateAlert(pageWarnBox, data.page_warning || "");
        if (data.dropped_ids && data.dropped_ids.length > 0) {
          updateAlert(droppedBox, "Dropped for page limit: " + data.dropped_ids.join(", "));
        } else {
          updateAlert(droppedBox, "");
        }

        renderBulletWarnings(data.bullet_warnings);

        if (data.has_pdf) {
          renderPages(data.pages || 1);
        }

        setStatus(data.ok ? "Compiled" : "TeX saved (compile error)", !data.ok);
      })
      .catch(function (err) {
        if (err && err.name === "AbortError") {
          return;
        }
        if (compileBtn) {
          compileBtn.disabled = false;
        }
        setStatus("Network error", true);
      });
  }

  function scheduleAutoCompile() {
    if (!canEdit || !autoSelect) {
      return;
    }
    var ms = parseInt(autoSelect.value, 10) || 0;
    if (ms <= 0) {
      return;
    }
    if (debounceTimer) {
      clearTimeout(debounceTimer);
    }
    setStatus("Pending...", false);
    debounceTimer = setTimeout(compileNow, ms);
  }

  if (canEdit) {
    if (autoSelect) {
      var saved = localStorage.getItem(storageKey);
      if (saved && (saved === "0" || saved === "3000" || saved === "5000")) {
        autoSelect.value = saved;
      }
      autoSelect.addEventListener("change", function () {
        localStorage.setItem(storageKey, autoSelect.value);
      });
    }

    if (compileBtn) {
      compileBtn.addEventListener("click", compileNow);
    }

    if (structuredForm) {
      structuredForm.addEventListener("submit", function (e) {
        e.preventDefault();
        compileNow();
      });
      structuredForm.addEventListener("input", scheduleAutoCompile);
      structuredForm.addEventListener("change", scheduleAutoCompile);
    }

    if (rawForm) {
      rawForm.addEventListener("submit", function (e) {
        e.preventDefault();
        compileNow();
      });
      rawForm.addEventListener("input", scheduleAutoCompile);
    }

    document.addEventListener("keydown", function (e) {
      if ((e.ctrlKey || e.metaKey) && (e.key === "s" || e.key === "S" || e.key === "Enter")) {
        e.preventDefault();
        compileNow();
      }
    });

    // Stateless one-shot AI refinement (no chat history stored anywhere).
    var refineScope = document.getElementById("refine-scope");
    var refineInput = document.getElementById("refine-instruction");
    var refineBtn = document.getElementById("refine-btn");
    var refineStatus = document.getElementById("refine-status");
    var refineResult = document.getElementById("refine-result");
    var refineMeta = document.getElementById("refine-meta");
    var refineItems = document.getElementById("refine-items");
    var refineNotes = document.getElementById("refine-notes");
    var applyRefineBtn = document.getElementById("apply-refine-btn");
    var discardRefineBtn = document.getElementById("discard-refine-btn");
    var undoRefineBtn = document.getElementById("undo-refine-btn");

    var pendingRewrites = null;
    var lastUndoMap = null;

    function clearRefineSuggestion() {
      pendingRewrites = null;
      if (refineResult) {
        refineResult.hidden = true;
      }
      if (refineItems) {
        refineItems.innerHTML = "";
      }
      if (refineNotes) {
        refineNotes.textContent = "";
      }
    }

    function setRefineStatus(text, isError) {
      if (!refineStatus) {
        return;
      }
      refineStatus.textContent = text;
      refineStatus.className = isError ? "small refine-status status-err" : "small refine-status muted";
    }

    if (refineBtn) {
      refineBtn.addEventListener("click", function () {
        var instruction = refineInput ? refineInput.value.trim() : "";
        if (!instruction) {
          setRefineStatus("Enter a short instruction first.", true);
          return;
        }
        clearRefineSuggestion();
        refineBtn.disabled = true;
        setRefineStatus("Requesting one-shot suggestion...", false);

        var fd = new FormData(structuredForm);
        fd.set("scope", refineScope ? refineScope.value : "all");
        fd.set("instruction", instruction);

        fetch("/drafts/" + docId + "/refine", {
          method: "POST",
          headers: {
            "Accept": "application/json",
            "Content-Type": "application/x-www-form-urlencoded"
          },
          body: new URLSearchParams(fd).toString()
        })
          .then(function (resp) {
            return resp.json().then(function (data) {
              return { status: resp.status, data: data };
            });
          })
          .then(function (res) {
            refineBtn.disabled = false;
            var data = res.data || {};
            if (res.status >= 400 || !data.ok) {
              setRefineStatus(data.error || "Refine request failed.", true);
              return;
            }
            var rewrites = data.rewrites || [];
            if (rewrites.length === 0) {
              setRefineStatus("No rewrites returned.", true);
              return;
            }
            pendingRewrites = rewrites;
            if (refineMeta) {
              refineMeta.textContent = "Model: " + (data.model || "unknown") + " (suggestion clears when you leave or run another request)";
            }
            if (refineItems) {
              refineItems.innerHTML = "";
              rewrites.forEach(function (rw) {
                var card = document.createElement("div");
                card.className = "refine-item";
                var head = document.createElement("div");
                head.className = "mono small muted";
                head.textContent = rw.id;
                card.appendChild(head);

                var cur = document.createElement("div");
                cur.className = "small muted";
                cur.textContent = "Current: " + (rw.current || "");
                card.appendChild(cur);

                var prop = document.createElement("div");
                prop.className = "refine-proposed";
                prop.textContent = rw.text || "";
                card.appendChild(prop);

                if (rw.warnings && rw.warnings.length > 0) {
                  var wl = document.createElement("div");
                  wl.className = "warning-list";
                  rw.warnings.forEach(function (w) {
                    var pill = document.createElement("span");
                    pill.className = "warn-pill";
                    pill.title = w.message || "";
                    pill.textContent = w.code + (w.token ? ": " + w.token : "");
                    wl.appendChild(pill);
                  });
                  card.appendChild(wl);
                }
                refineItems.appendChild(card);
              });
            }
            if (refineNotes && data.notes && data.notes.length > 0) {
              refineNotes.textContent = "Notes: " + data.notes.join(" | ");
            }
            if (refineResult) {
              refineResult.hidden = false;
            }
            setRefineStatus("Review suggestion below before applying.", false);
          })
          .catch(function () {
            refineBtn.disabled = false;
            setRefineStatus("Network error during refinement.", true);
          });
      });
    }

    if (applyRefineBtn) {
      applyRefineBtn.addEventListener("click", function () {
        if (!pendingRewrites || pendingRewrites.length === 0) {
          return;
        }
        lastUndoMap = {};
        pendingRewrites.forEach(function (rw) {
          var ta = document.getElementById("bullet_text_" + rw.id);
          if (ta) {
            lastUndoMap[rw.id] = ta.value;
            ta.value = rw.text || ta.value;
          }
        });
        if (undoRefineBtn) {
          undoRefineBtn.hidden = false;
        }
        clearRefineSuggestion();
        setRefineStatus("Applied. Click Compile (or Ctrl+S) to rebuild the PDF.", false);
        scheduleAutoCompile();
      });
    }

    if (discardRefineBtn) {
      discardRefineBtn.addEventListener("click", function () {
        clearRefineSuggestion();
        setRefineStatus("Suggestion discarded.", false);
      });
    }

    if (undoRefineBtn) {
      undoRefineBtn.addEventListener("click", function () {
        if (!lastUndoMap) {
          return;
        }
        Object.keys(lastUndoMap).forEach(function (bid) {
          var ta = document.getElementById("bullet_text_" + bid);
          if (ta) {
            ta.value = lastUndoMap[bid];
          }
        });
        lastUndoMap = null;
        undoRefineBtn.hidden = true;
        setRefineStatus("Reverted last AI apply.", false);
        scheduleAutoCompile();
      });
    }
  }
})();
