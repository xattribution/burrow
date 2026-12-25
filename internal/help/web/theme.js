// Before the first paint: the appearance chosen in the app, when it is served from there,
// and the search field, which needs scripts.
document.documentElement.classList.add('js');
try {
  const t = localStorage.getItem('burrow.theme');
  if (t === 'light' || t === 'dark') document.documentElement.dataset.theme = t;
} catch { /* storage can be off; the system's setting applies */ }
