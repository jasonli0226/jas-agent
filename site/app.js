(function () {
  var root = document.documentElement;
  var saved = null;
  try {
    saved = localStorage.getItem("jas-site-theme");
  } catch (_) {}
  if (saved === "dark" || saved === "light") {
    root.setAttribute("data-theme", saved);
  }

  function currentTheme() {
    var attr = root.getAttribute("data-theme");
    if (attr === "dark" || attr === "light") return attr;
    return window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches
      ? "dark"
      : "light";
  }

  function updateToggleLabel(btn) {
    if (!btn) return;
    btn.textContent = currentTheme() === "dark" ? "Light" : "Dark";
  }

  var themeBtn = document.getElementById("theme-toggle");
  updateToggleLabel(themeBtn);
  if (themeBtn) {
    themeBtn.addEventListener("click", function () {
      var next = currentTheme() === "dark" ? "light" : "dark";
      root.setAttribute("data-theme", next);
      try {
        localStorage.setItem("jas-site-theme", next);
      } catch (_) {}
      updateToggleLabel(themeBtn);
    });
  }

  var tocToggle = document.getElementById("mobile-toc-toggle");
  var sidebar = document.getElementById("docs-sidebar");
  if (tocToggle && sidebar) {
    tocToggle.addEventListener("click", function () {
      var isOpen = sidebar.classList.toggle("open");
      tocToggle.setAttribute("aria-expanded", isOpen ? "true" : "false");
    });
  }

  document.addEventListener("click", function (ev) {
    var btn = ev.target.closest("[data-copy]");
    if (!btn) return;
    var text = btn.getAttribute("data-copy");
    if (!text) return;
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function () {
        var prev = btn.textContent;
        btn.textContent = "Copied";
        setTimeout(function () {
          btn.textContent = prev;
        }, 1400);
      });
    }
  });
})();
