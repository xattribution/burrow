// Small conveniences. Every page works without this file.
(() => {
  // Point the first button at the visitor's own platform, if there's a build for it.
  const get = document.getElementById("get");
  if (get) {
    const ua = navigator.userAgent;
    const mine = /Android/.test(ua) ? "android" : /iPhone|iPad/.test(ua) ? "iphone" : /Windows/.test(ua) ? "windows"
      : /Mac OS X/.test(ua) && navigator.maxTouchPoints < 2 ? "mac" : /Linux/.test(ua) && !/CrOS/.test(ua) ? "linux" : "";
    const a = mine && document.querySelector('[data-platform="' + mine + '"] a.btn');
    if (a) { get.href = a.href; get.textContent = a.getAttribute("aria-label"); }
  }
  // The server writes dates in UTC; show them in the visitor's time zone.
  for (const t of document.querySelectorAll("time[datetime]"))
    t.textContent = new Date(t.dateTime).toLocaleDateString("en-US", { month: "long", day: "numeric", year: "numeric" });
})();
