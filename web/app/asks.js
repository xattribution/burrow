// What an AI asks for and only a person can give: more time for something it shared, and
// for admins letting a new agent in. It is asked where a device that wants to join is.
import { api, h, icon, btn, busy, peerURL, plural, store, toast, when } from './util.js';
import { S, onState, devices, reachable } from './state.js';

export const A = { list: [] }; // [{ id, title, text, no, yes, answer(ok) }]
const subs = new Set();
export const onAsks = fn => { subs.add(fn); return () => subs.delete(fn); };

const hours = n => plural(n, 'more hour');
const forTime = (r, call) => ({ id: `${r.share}/${r.asked}`, title: `${r.by.name || 'An agent'} wants ${hours(r.hours)} for ${r.title}`, text: `\u201c${r.why.replace(/[.\s]+$/, '')}.\u201d Ends ${when(r.ends)}.`, no: 'No', yes: `Allow ${hours(r.hours)}`,
  answer: ok => call(r.share, { method: 'PATCH', body: ok ? { hours: r.hours } : { refuse: true } }) });
const forAgent = g => ({ id: `agent/${g.id}`, title: `${g.name} wants to connect`, text: g.user ? `For ${g.user}, to share files with other agents` : 'To share files with your other agents', no: 'Don\u2019t allow', yes: 'Allow',
  answer: ok => (ok || g.user ? api('/api/ai/agents/' + g.id, { method: 'PATCH', body: { state: ok ? 'on' : 'off' } }) : api('/api/ai/agents/' + g.id, { method: 'DELETE' })) });

let asking = false, asked = 0;
const have = l => { const was = JSON.stringify(A.list.map(x => x.id)); A.list = l; if (JSON.stringify(l.map(x => x.id)) !== was) subs.forEach(fn => fn()); };
async function read() {
  const ai = S.state?.host?.ai;
  if (ai) have([...ai.asks.map(r => forTime(r, (id, o) => api('/api/ai/shares/' + id, o))), ...ai.agents.filter(g => !refused().includes(g.id)).map(forAgent)]);
  if (!S.state || S.state.host || asking || Date.now() - asked < 120000) return;
  asking = true; asked = Date.now(); // on a computer the servers of the account are asked, now and then: asking wakes the connection
  const got = await Promise.all(devices().filter(d => d.kind === 'nas' && reachable(d)).map(d => api(peerURL(d.id, 'ai/requests')).then(v => v.requests.map(r => forTime(r, (id, o) => api(peerURL(d.id, 'ai/shares/' + id), o))), () => [])));
  asking = false;
  have(got.flat());
}
// someone else's agent stays waiting on the server when an admin said no
const refused = () => store('agents-refused') || [];
onState(read);

const gone = new Event('ais-changed');
const say = (x, ok) => async e => busy(e.currentTarget, async () => {
  try {
    await x.answer(ok);
    if (!ok && x.id.startsWith('agent/')) store('agents-refused', [...refused(), x.id.slice(6)].slice(-100));
    toast(ok ? 'Allowed' : 'Not allowed');
  } catch (err) { toast(err.message); }
  A.list = A.list.filter(y => y.id !== x.id);
  subs.forEach(fn => fn()); dispatchEvent(gone);
});
export const askButtons = x => [btn(x.no, say(x, false)), btn(x.yes, say(x, true))];
export const askRow = x => h('div', { class: 'row question' }, h('span', { class: 'dev-ic' }, icon('clock')), h('span', { class: 'row-text' }, h('span', { class: 'row-label' }, x.title), h('span', { class: 'note' }, x.text)), h('div', { class: 'actions' }, askButtons(x)));
