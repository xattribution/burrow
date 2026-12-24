// The page behind every link people send: https://<server>/l#<host>/<id>.
// The part after # stays in this browser. The server only learns which device to check.
(() => {
  const $ = (id) => document.getElementById(id);
  const domain = $("main").dataset.linksDomain.toLowerCase();
  const KINDS = { windows: "The Windows PC", mac: "The Mac", linux: "The Linux computer", nas: "The NAS", android: "The phone", ios: "The iPhone" };
  let timer, tries;

  // One name under the links domain and a plain id, or nothing. Anything looser would
  // let a link on this address send people to any site.
  function parse(hash) {
    const m = /^#([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)\.([a-z0-9.-]+)\/([A-Za-z0-9_-]{1,128})$/i.exec(hash);
    return m && domain && m[2].toLowerCase() === domain ? { host: (m[1] + "." + m[2]).toLowerCase(), id: m[3] } : null;
  }

  function show(title, body, again) {
    // Only touch what changed, so a screen reader isn't told the same thing twice.
    if ($("title").textContent !== title) $("title").textContent = title;
    if ($("body").textContent !== body) $("body").textContent = body;
    $("again").hidden = !again;
  }

  function when(sec) {
    if (!sec) return "";
    const d = new Date(sec * 1000), days = (Date.now() - d) / 864e5;
    const time = d.toLocaleTimeString("en-US", { hour: "numeric", minute: "2-digit" });
    const same = d.toDateString() === new Date().toDateString();
    return " It was last on " + (same ? "today at " + time
      : d.toLocaleDateString("en-US", { month: "long", day: "numeric", year: days > 300 ? "numeric" : undefined }) + " at " + time) + ".";
  }

  async function check() {
    clearTimeout(timer);
    const link = parse(location.hash);
    if (!link) return show("This link isn't complete", "Part of the address is missing or changed. Open the link again from the message it came in, or ask for a new one.");
    try {
      const r = await fetch("/l/status?host=" + encodeURIComponent(link.host), { cache: "no-store", signal: AbortSignal.timeout(10000) });
      if (r.status === 404) return show("This link no longer works", "The device it points to isn't connected to an account anymore. Ask the person who sent it for a new link.");
      if (!r.ok) throw new Error(r.status);
      const s = await r.json();
      if (s.online === true) return location.replace("https://" + link.host + "/s/" + link.id);
      const who = Object.hasOwn(KINDS, s.kind) ? KINDS[s.kind] : "The device";
      show(who + " with this file is off or asleep", "The file isn't stored anywhere else, so it can only open while that device is on." + when(s.last_seen) +
        (tries < 40 ? " This page keeps checking and opens the file when it's back." : ""), true);
    } catch {
      show("Couldn't check the link", navigator.onLine === false ? "You seem to be offline. Connect to the internet and try again." : "Our server didn't answer. Try again in a minute.", true);
    }
    // Every 15 seconds for ten minutes, and only while someone can see the page.
    if (tries++ < 40) timer = setTimeout(function wait() { document.hidden ? timer = setTimeout(wait, 5000) : check(); }, 15000);
  }

  function start() { tries = 0; check(); }
  $("again").querySelector("button").addEventListener("click", start);
  addEventListener("hashchange", start);
  start();
})();
