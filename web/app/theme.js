// Runs before the first paint, so a chosen appearance never flashes the other one.
try {
  const t = localStorage.getItem('burrow.theme');
  if (t === 'light' || t === 'dark') document.documentElement.dataset.theme = t;
} catch { /* storage can be off; the system's setting applies */ }
