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
  // A key comes after the # of its link, which browsers don't send. Take it into the field and off the address.
  const key = document.getElementById("key");
  const take = () => {
    if (!key || location.hash.length < 2) return;
    key.value = location.hash.slice(1);
    history.replaceState(null, "", location.pathname + location.search);
    if ("go" in key.dataset) key.form.requestSubmit();
    else document.getElementById("username").focus();
  };
  take();
  addEventListener("hashchange", take);
  for (const c of document.querySelectorAll("[data-show]")) {
    c.closest("label").classList.remove("wait");
    c.checked = false;
    c.addEventListener("change", () => { document.getElementById(c.dataset.show).type = c.checked ? "text" : "password"; });
    c.form.addEventListener("submit", () => { document.getElementById(c.dataset.show).type = "password"; }); // or browsers keep it as text
  }
  // The server writes dates in UTC; show them in the visitor's time zone.
  for (const t of document.querySelectorAll("time[datetime]"))
    t.textContent = new Date(t.dateTime).toLocaleDateString("en-US", { month: "long", day: "numeric", year: "numeric" });
})();
