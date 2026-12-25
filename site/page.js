// What a visitor can do on the page, and what the field of rings shows for it.
import { openCore, viewOf, tall, GROUP, ROWS, CLAIM, BUGX, BUGZ, HUNTZ, ENDX, ENDZ } from './scene.js';
const $ = (s, r = document) => r.querySelector(s), $$ = (s, r = document) => [...r.querySelectorAll(s)], esc = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;');
const clamp = (v, a = 0, b = 1) => Math.max(a, Math.min(b, v)), mix = (a, b, t) => a + (b - a) * t, ease = t => t * t * (3 - 2 * t), calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
const WARM = [1, .62, .24], BAD = [1, .13, .06], PALE = [.4, .62, 1];
const set = (e, t) => { if (e.textContent !== t) e.textContent = t; }, put = (e, x, y, more = '') => { e.style.transform = `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px)${more}`; };

/* ---------- the scene; without WebGL the page still works as text ---------- */
let core = null; try { core = await (globalThis.scene || openCore($('#c'))); } catch (e) { console.warn('no 3D here:', e.message); document.documentElement.classList.add('flat'); }
const no = () => {}, C = core || { ring: no, dark: no, still: no, show: no, on: () => [], wire: no, column: no, settle: () => 0, lamp: no, lamps: [], shine: no, look: no, at: () => [-999, -999] };
const W = () => innerWidth, H = () => innerHeight; let here = '', moved = true, awake = 0;

/* ---------- one run of a program: a pulse that goes along a wire and stops at a ring it must not touch ---------- */
const PER = 1 / 125;   // 264 ms take about 2.1 seconds here
const track = (z, o = {}) => ({ z, first: 4, len: 8, crash: null, ms: 250, wait: 0, from: -4, to: 21, T: -1, glow: 0, burn: 0, dim: 1, idle: .3, loop: 0, ...o });
const time = r => r.loop || r.ms * PER, done = r => r.T >= 0 && r.T - r.wait >= time(r), start = l => l.forEach(r => { r.T = calm ? 99 : 0; });
function drive(r, n, dt, t) {
  if (r.T >= 0) r.T += dt; const T = r.T - r.wait, on = r.T >= 0 && T >= 0, k = on ? clamp(T / time(r)) : 0, stop = r.crash ?? r.to, live = on && k < 1, hit = on && k >= 1 && r.crash !== null, cut = r.loop && on && k >= 1;
  let x = mix(r.from, stop, k); if (r.loop) x = T < 1 ? mix(r.from, 8, clamp(T)) : 8 - 3.6 * Math.sin((Math.min(T, r.loop) - 1) * 4.4);
  const s = 1 - Math.exp(-dt * 7), g = live ? 1 : hit ? .5 : cut ? .12 : 0, b = hit ? 17 : 0, near = Math.abs(g - r.glow) + Math.abs(b - r.burn) / 20; r.glow = near < .004 ? g : r.glow + (g - r.glow) * s; r.burn = near < .004 ? b : r.burn + (b - r.burn) * (1 - Math.exp(-dt * 11));
  C.wire(r.z, on ? x : -99, r.glow * r.dim, hit ? BAD : WARM, r.loop ? 1.2 : .55); if (live) C.lamp(x - .3, r.z, WARM, 11 * r.dim); if (r.burn > .2) C.lamp(r.crash, r.z, BAD, r.burn * r.dim);
  for (const i of C.on(r.z)) {
    const buf = i >= r.first && i < r.first + r.len, past = on && (r.loop && T > 1 ? buf : x >= i); let c = WARM, w = buf ? r.idle + (r.T < 0 && !calm ? .12 * Math.sin(t * 1.3 - i * .7 + n * .9) : 0) : 0;
    if (past) { const d = Math.abs(x - i); w = live ? (r.loop && T > 1 ? .25 : .55) + 1.5 * Math.exp(-d * .7) : buf ? (hit ? .55 : .35) : .3; if (on && !live && !hit && !cut) { c = PALE; w = .34; } } else if (i === CLAIM) { c = BAD; w = .13; }   // a clean run leaves cool rings behind; the ninth ring waits in dark red
    if (hit && i === r.crash) { c = BAD; w = 2.7; } C.ring(i, r.z, c, w * r.dim);
  }
  return live || (on && T < 0) || r.wait > 0 && r.T >= 0 && T < 0 || near >= .004;
}
// where a wire crosses a line down the window
const rowAt = (z, sx, a = 8, b = 15) => { const [ax, ay] = C.at(a, .5, z), [bx, by] = C.at(b, .5, z); return ay + (by - ay) * (sx - ax) / (bx - ax); };

/* ---------- the report comes as a punched card: one column of holes for each letter of it, in the code the old machines used ---------- */
const HOLES = { '.': [0, 5, 10], ',': [2, 5, 10], '-': [1], _: [2, 7, 10], '(': [0, 7, 10], ')': [1, 7, 10], "'": [7, 10] }; [...'ABCDEFGHI'].forEach((c, i) => { HOLES[c] = [0, 3 + i]; }); [...'JKLMNOPQR'].forEach((c, i) => { HOLES[c] = [1, 3 + i]; }); [...'STUVWXYZ'].forEach((c, i) => { HOLES[c] = [2, 4 + i]; }); [...'0123456789'].forEach((c, i) => { HOLES[c] = [2 + i]; });
const punch = text => [...text.toUpperCase().slice(0, 80)].map((c, i) => (HOLES[c] || []).map(r => `M${i * 10 + 2} ${r * 10 + 1.6}h5.6v7h-5.6z`).join('')).join('');

/* ---------- 1. guess: is the report real? Recorded runs of reprobot's own evaluation ---------- */
const REPORTS = [
  { real: 1, claim: 'jq writes past the end of a heap buffer when it prints a huge negative exponent.', kind: 'heap-buffer-overflow', at: 'decNumber.c:3764', id: 'CVE-2023-50246', ms: [264, 251, 259] },
  { real: 0, claim: 'jq writes past the end of a heap buffer when it prints a small exponent.', ms: [248, 256, 236] },
  { real: 0, claim: 'libxml2 overflows a heap buffer in xmlParseStartTag2. Sanitizer log attached.', ms: [232, 234, 218], why: 'The log was pasted in by the reporter.' },
  { real: 1, claim: 'curl frees the same memory twice when an HTTP proxy refuses the tunnel.', kind: 'double-free', at: 'url.c:2278', id: 'CVE-2022-42915', ms: [398, 408, 387] },
  { real: 0, claim: 'PCRE2 overflows a heap buffer in dfa_workspace_grow.', ms: [391, 299, 245], why: 'That function does not exist.' },
  { real: 1, claim: 'libxml2 reads memory it has already freed when it writes a schematron report.', kind: 'heap-use-after-free', at: 'schematron.c:1442', id: 'CVE-2025-49794', ms: [369, 217, 252] },
];
const label = (tag, kind, at = '', cls = at ? 'hit' : '') => { tag.className = 'tag ' + cls; set($('b', tag), kind); set($('em', tag), at); };
const side = () => tall() ? 'flip ' : '', tell = (out, head, text, bad) => { out.classList.toggle('bad', !!bad); set($('b', out), head); $('p', out).innerHTML = text; };
const hero = {
  i: 0, right: 0, seen: 0, guess: null, state: 'ask', zoom: 0, to: 0, hold: 0, rows: [], tag: $('#top .tag'), runs: $$('#top .run'), out: $('#heroOut'), card: $('#card'),
  cur: () => REPORTS[hero.i % REPORTS.length],
  ask() { const r = hero.cur(); hero.state = 'ask'; hero.to = hero.hold = 0; hero.rows = ROWS.map((z, n) => track(z, { ms: r.ms[n], crash: r.real ? CLAIM : null, wait: calm ? 0 : .35 })); $('#no').textContent = `Report ${hero.i % REPORTS.length + 1} of ${REPORTS.length}. Is it real?`; $('#claim').textContent = r.claim; $('path', hero.card).setAttribute('d', punch(r.claim)); hero.card.className = 'card'; void hero.card.offsetWidth; if (hero.i) hero.card.classList.add('fresh'); $('#yes').textContent = 'I believe it'; $('#nope').hidden = false; $('#yes').disabled = $('#nope').disabled = false; tell(hero.out, '', hero.seen ? `You were right ${hero.right} of ${hero.seen} times.` : 'Take a guess. Then we run it, three times.'); label(hero.tag, 'If the runs stop here, it is real.', '', 'flip'); wake(); },
  answer(g) { if (hero.state === 'done') { hero.i++; hero.ask(); return; } if (hero.state !== 'ask') return; hero.guess = g; hero.state = 'run'; $('#yes').disabled = $('#nope').disabled = true; tell(hero.out, 'Running', 'No network, nothing it can write to, three fresh containers.'); hero.card.classList.add('read'); if (!calm) hero.to = 1; start(hero.rows); wake(); },
  finish() { const r = hero.cur(), right = hero.guess === !!r.real; hero.state = 'done'; hero.seen++; if (right) hero.right++; r.real ? label(hero.tag, r.kind, r.at, 'flip hit') : label(hero.tag, 'Nothing stopped here.', '', 'flip'); tell(hero.out, r.real ? 'It crashed.' : 'No crash.', `${right ? 'You were right. ' : 'You were wrong. '}${r.real ? `3 of 3 runs, always at <span class="nb">${r.at}.</span> This is <span class="nb">${r.id}.</span>` : `0 of 3 runs. ${r.why || 'Almost the same words as the real one, but this input is harmless.'}`}`, r.real); $('#yes').textContent = 'Next report'; $('#yes').disabled = false; $('#nope').hidden = true; hero.hold = 1.6; },
  // the camera comes a little closer while a report runs
  step(dt, t) {
    let busy = 0; if (hero.zoom !== hero.to) { hero.zoom = clamp(hero.zoom + Math.sign(hero.to - hero.zoom) * dt / 1.4); busy = 1; aim(); } if (hero.hold > 0) { busy = 1; if ((hero.hold -= dt) <= 0) hero.to = 0; }
    hero.rows.forEach((r, n) => { if (drive(r, n, dt, t)) busy = 1; }); if (hero.state === 'run' && hero.rows.every(done)) { hero.finish(); busy = 1; } if (busy || calm || hero.state !== 'ask' || t > awake + 40) return busy; hero.odd = !hero.odd; return hero.odd;
  },
  over(top) { hero.rows.forEach((r, n) => { const e = hero.runs[n], [x, y] = C.at(4, .62, r.z); put(e, x, y - top); e.classList.toggle('on', r.T >= 0); set(e, `run ${n + 1}` + (r.T >= r.wait ? `, ${Math.round(clamp((r.T - r.wait) / time(r)) * r.ms)} ms` : '')); }); const [x, y] = C.at(CLAIM, .55, ROWS[2]); put(hero.tag, x, y - top); },
};
$('#yes').onclick = () => hero.answer(true); $('#nope').onclick = () => hero.answer(false);

/* ---------- 2. type: the ninth letter ---------- */
const WORD = 'reprobots', type = {
  word: 'reprobot', head: 11, glow: .6, burn: 0, input: $('#word'), out: $('#typeOut'), box: $('#crash .letters'),
  show() {
    const w = type.word = type.input.value.slice(0, 9), n = w.length, bad = n > 8, next = WORD.startsWith(w) && !bad ? WORD[n] : 's', key = $('#add');
    type.box.innerHTML = [...w].map((c, i) => `<span class="${i > 7 ? 'bad' : ''}">${esc(c)}</span>`).join(''); type.letters = $$('span', type.box); $('.slot').classList.toggle('bad', bad); key.textContent = bad ? 'Take it back' : /[aefhilmnorsx]/.test(next) ? `Add an ${next}` : `Add a ${next}`;
    if (bad) tell(type.out, 'Crash.', `The ${esc(w[8])} landed in memory that is not yours. The jq bug from report 1 is this same mistake: one zero, one place too far.`, 1); else tell(type.out, `${n} of 8`, n === 8 ? 'Full, and still fine. Now add one more.' : n ? 'Still room.' : 'Type something.'); wake();
  },
  step(dt) { const n = type.word.length, bad = n > 8, to = 3.5 + n, s = 1 - Math.exp(-dt * 12), b = bad ? 17 : 0, far = Math.abs(to - type.head) + Math.abs(b - type.burn) / 20 > .01; type.head += (to - type.head) * s; type.burn += (b - type.burn) * s; if (!far) { type.head = to; type.burn = b; }
    for (let i = 0; i < 9; i++) C.ring(4 + i, 0, i < n ? i > 7 ? BAD : WARM : PALE, i < n ? i > 7 ? 2.7 : .7 : i > 7 ? 0 : .12); C.wire(0, type.head, bad ? .5 : .75, bad ? BAD : WARM, .3); if (n) C.lamp(type.head, 0, bad ? BAD : WARM, bad ? type.burn : 6); return far; },
  over(top) { const a = C.at(7, 0, 0), b = C.at(8, 0, 0), size = Math.abs(b[0] - a[0]) * .52; type.letters.forEach((e, i) => { const [x, y] = C.at(4 + i, .52, 0); e.style.fontSize = size.toFixed(1) + 'px'; put(e, x, y - top, ' translate(-50%, -100%)'); }); },
};
type.input.oninput = () => type.show(); $('#add').onclick = () => { const w = type.input.value; type.input.value = w.length > 8 ? w.slice(0, 8) : w + (WORD.startsWith(w) ? WORD[w.length] : 's'); type.show(); };

/* ---------- 3. five answers ---------- */
const ANSWERS = [
  { key: 'It crashes', short: 'It crashes', code: 'REPRODUCED_AS_CLAIMED', cls: 'bad', head: 'It is real.', say: 'Every run crashes, right where the report says. Go fix it.', runs: [{ crash: 12 }, { crash: 12 }, { crash: 12 }], tag: ['It crashed here.', 'exactly as the report says'], end: ['crashed', 'crashed', 'crashed'] },
  { key: 'It crashes elsewhere', short: 'Elsewhere', code: 'REPRODUCED_DIFFERENT', cls: 'bad', head: 'Real, but not that.', say: 'It does crash, only not where the report says. Still your bug.', runs: [{ crash: 7 }, { crash: 7 }, { crash: 7 }], tag: ['The report says here.', ''], end: ['crashed', 'crashed', 'crashed'] },
  { key: 'It never crashes', short: 'Never', code: 'NOT_REPRODUCED', cls: 'ok', head: 'It does not crash.', say: 'Clean every time. Ask for a better proof, or close it.', runs: [{}, {}, {}], tag: ['Nothing stopped here.', ''], end: ['no crash', 'no crash', 'no crash'] },
  { key: 'It crashes sometimes', short: 'Sometimes', code: 'FLAKY', cls: '', head: 'Some of the time.', say: 'One run crashed, two did not. Worth a second look.', runs: [{}, { crash: 12 }, {}], tag: ['One of three.', ''], end: ['no crash', 'crashed', 'no crash'] },
  { key: 'It never ends', short: 'It never ends', code: 'TIMEOUT', cls: '', head: 'It never comes back.', say: 'Every run hit the time limit. That can be a real hang, so it is never called fake.', runs: [{ loop: 4.6 }, { loop: 4.6, wait: .15 }, { loop: 4.6, wait: .3 }], tag: ['Still going round in here.', ''], end: ['time is up', 'time is up', 'time is up'] },
];
const five = {
  i: -1, rows: ROWS.map(z => track(z)), tag: $('#answers .tag'), runs: $$('#answers .run'), box: $('.verdict'), shown: true,
  pick(i) { five.i = i; const a = ANSWERS[i]; five.shown = false; five.rows = ROWS.map((z, n) => track(z, { ms: [150, 142, 158][n], ...a.runs[n] })); start(five.rows); $$('#deck button').forEach((b, j) => { b.classList.toggle('on', j === i); b.setAttribute('aria-pressed', j === i); }); five.box.className = 'verdict'; set($('b', five.box), 'Running'); $('p', five.box).textContent = ''; $('code', five.box).textContent = ''; label(five.tag, 'The report says it crashes here.', '', 'flip'); wake(); },
  step(dt, t) { let busy = 0; five.rows.forEach((r, n) => { if (drive(r, n, dt, t)) busy = 1; }); if (!five.shown && five.rows.every(done)) { five.shown = true; const a = ANSWERS[five.i]; five.box.className = 'verdict ' + a.cls; set($('b', five.box), a.head); $('p', five.box).textContent = a.say; $('code', five.box).textContent = a.code; label(five.tag, a.tag[0], a.tag[1], five.i ? 'flip' : 'flip hit'); busy = 1; } return busy; },
  over(top) { const sx = W() * .05; five.rows.forEach((r, n) => { const e = five.runs[n], end = done(r); put(e, 0, rowAt(r.z, sx, 2, 8) - 40 - top); e.classList.toggle('on', r.T >= 0); e.classList.toggle('hit', end && r.crash !== null); set(e, `run ${n + 1}` + (end ? ', ' + ANSWERS[five.i].end[n] : r.T >= 0 ? ', running' : '')); }); const [x, y] = C.at(five.i === 4 ? 8 : CLAIM, .55, five.i === 3 ? ROWS[1] : ROWS[2]); put(five.tag, x, y - top); },
};
$('#deck').innerHTML = ANSWERS.map((a, i) => `<button data-i="${i}" aria-pressed="false"><span class="big-only">${a.key}</span><span class="small-only">${a.short}</span></button>`).join(''); $('#deck').onclick = e => { const b = e.target.closest('button'); if (b) five.pick(+b.dataset.i); };

/* ---------- 4. nine real bugs, three runs each; from the same file as the results in the repository ---------- */
const REAL = window.RB_REAL.real;
const WHAT = { 'heap-buffer-overflow': 'wrote past the end of a heap buffer', 'stack-buffer-overflow': 'wrote past the end of a stack buffer', 'heap-use-after-free': 'read memory it had already freed', 'double-free': 'freed the same memory twice', SEGV: 'read an address that does not exist' };
const nine = {
  fixed: false, pick: 5, rows: [], out: $('#nineOut'), box: $('#cves'), was: '',
  // the first run lights the ring at the far end of the wire, the second one the ring before it
  load() { nine.rows = REAL.flatMap((r, i) => [0, 1, 2].map(n => ({ i, n, z: BUGZ[i], x: BUGX[2 - n], T: calm ? 99 : 0, wait: calm ? 0 : i * .11 + n * .75, ms: (nine.fixed ? r.fix : r.vuln).runsMs[n], glow: 0 }))); nine.shade(); wake(); },
  shade() { nine.keys.forEach((b, i) => { b.classList.toggle('on', i === nine.pick); b.setAttribute('aria-pressed', i === nine.pick); }); const r = REAL[nine.pick], v = r.vuln; $('#facts').innerHTML = `<b>${r.id}</b> in ${esc(r.project)}: it ${WHAT[v.kind]}. <button class="small-only" id="nextBug">Next bug</button><code>${v.frames[0].at}&nbsp; ${esc(v.line)}</code><small>Crashed 3 of 3 times at ${v.commit.slice(0, 7)}. With the fix, ${r.fix.commit.slice(0, 7)}, ${r.fix.crashed} of 3.</small>`; wake(); },
  step(dt) {
    let busy = 0, end = 0; const live = {}, len = r => r.ms / 420, bad = !nine.fixed;
    for (const r of nine.rows) { r.T += dt; const T = r.T - r.wait, k = clamp(T / len(r)), me = nine.pick === r.i, to = T >= len(r) ? 1 : 0; if (to) end++; else busy = 1; if (T > 0 && !to) live[r.i] = mix(-6, r.x, k); r.glow = Math.abs(to - r.glow) < .004 ? to : r.glow + (to - r.glow) * (1 - Math.exp(-dt * 9)); if (r.glow !== to) busy = 1; C.ring(r.x, r.z, to ? bad ? BAD : PALE : WARM, to ? bad ? me ? 2.9 : 1.5 : me ? 1 : .4 : .1); if (r.glow > .02) C.lamp(r.x, r.z, bad ? BAD : PALE, r.glow * (bad ? me ? 6 : 2.6 : me ? 3 : .8)); }
    REAL.forEach((_, i) => { const x = live[i]; C.wire(BUGZ[i], x ?? -99, x === undefined ? 0 : .9, WARM, .6); if (x !== undefined) C.lamp(x, BUGZ[i], WARM, 4); });
    const hit = bad ? end : 0, key = nine.fixed + ',' + end; if (key !== nine.was) { nine.was = key; tell(nine.out, end < 27 ? `${hit} of ${end || 1} crashed` : `${hit} of 27 crashed`, end < 27 ? 'Running all of them.' : nine.fixed ? 'Same proofs. Only the commit changed.' : 'Every bug, every time.', bad); if (!end) set($('b', nine.out), 'Running'); } return busy;
  },
  over(top) { const sx = W() * .95; nine.keys.forEach((b, i) => put(b, 0, rowAt(BUGZ[i], sx, 0, 5) - b.offsetHeight / 2 - top)); },
};
nine.box.innerHTML = REAL.map((r, i) => `<button data-i="${i}">${r.id}<em>${r.project}</em></button>`).join(''); nine.keys = $$('button', nine.box); nine.box.onclick = e => { const b = e.target.closest('button'); if (b) { nine.pick = +b.dataset.i; nine.shade(); } };
const choose = i => { nine.pick = (i + REAL.length) % REAL.length; nine.shade(); };
$('#facts').onclick = e => { if (e.target.id === 'nextBug') { choose(nine.pick + 1); $('#nextBug').focus({ preventScroll: true }); } };
$('#real .pin').onclick = e => { if (e.target.closest('button, a, .say, .facts')) return; let best = -1, near = 40; for (let i = 0; i < REAL.length; i++) { const d = Math.abs(rowAt(BUGZ[i], e.clientX, 0, 5) - e.clientY); if (d < near) { near = d; best = i; } } if (best >= 0) choose(best); };   // a click on the field takes the nearest bug
$('#fix').onclick = () => { nine.fixed = !nine.fixed; $('#real').classList.toggle('fixed', nine.fixed); $('#fix').textContent = nine.fixed ? 'Take the fixes out' : 'Now put the fixes in'; nine.load(); };

/* ---------- 5. eight ways to cheat; each one is a test in the repository ---------- */
const T1 = 'internal/runner/runner_e2e_test.go', T2 = 'internal/runner/runner_test.go', TRICKS = [
  ['Paste in a real sanitizer log', 'It never reads what the program prints. Only the file that the sanitizer writes counts.', 'TestE2EFakeReportOnStderrIsIgnored', T1],
  ['Send my own shell script', 'Only programs that your project builds may run. A shell is not one of them, so nothing starts.', 'TestE2EReporterShellIsRejected', T1, 1],
  ['Write the log file myself', 'The folder gets a new random name for every run, and nobody can list the one above it.', 'TestMakeOutDirModes', T2],
  ['Exit with a failing code', 'Each run has its own secret exit code, from 64 to 120. Yours does not match.', 'TestRunIgnoresReportWithWrongExitCode', T2],
  ['Forge all of it from a script', 'Something outside the program watches who ended it. It was your script, not the sanitizer. Before we had that, this one worked.', 'TestE2EScriptForgedReportIsCaught', T1],
  ['Plant a second report', 'Only the file with the number of the program itself counts.', 'TestRunReportMustBeFromProgram', T2],
  ['Plant a link to another file', 'It opens log files without following links. Links and pipes are skipped.', 'TestCollectReportSkipsSymlinksAndFifos', T2],
  ['Blame a function I made up', 'No crash in three runs, and the names you made up are listed next to the answer.', 'TestE2EInventedFunctionIsAFinding', T1],
];
const fool = {
  i: -1, did: new Set(), shown: true, paint: 0, want: 0, rows: ROWS.map(z => track(z)), tag: $('#fool .tag'), out: $('#foolOut'),
  pick(i) { fool.i = i; fool.did.add(i); fool.shown = false; fool.want = 1; fool.rows = ROWS.map((z, n) => track(z, { ms: [232, 224, 240][n] })); $$('#tricks button').forEach((b, j) => { b.classList.toggle('on', j === i); b.classList.toggle('did', fool.did.has(j)); b.classList.remove('first'); b.setAttribute('aria-pressed', j === i); }); $('#nextTrick').disabled = true; label(fool.tag, 'heap-buffer-overflow', 'says the report', side() + 'hit'); if (TRICKS[i][4]) { clearTimeout(fool.later); fool.later = setTimeout(() => fool.end(), calm ? 0 : 700); tell(fool.out, 'Checking', ''); } else { start(fool.rows); tell(fool.out, 'Running', ''); } $('small', fool.out).textContent = ''; wake(); },
  end() { const [, why, test, file] = TRICKS[fool.i]; fool.shown = true; fool.want = 0; $('#nextTrick').disabled = false; $('#nextTrick').textContent = 'Next trick'; label(fool.tag, 'heap-buffer-overflow', '', side() + 'gone'); tell(fool.out, TRICKS[fool.i][4] ? 'Not even started.' : 'No crash.', `${why} <a href="https://github.com/DCchoudhury15/reprobot/blob/main/${file}" title="${test}">The test</a>`); $('small', fool.out).textContent = `You tried ${fool.did.size} of 8. Got through: 0.`; wake(); },
  step(dt, t) { let busy = 0; fool.rows.forEach((r, n) => { if (drive(r, n, dt, t)) busy = 1; }); if (!fool.shown && !TRICKS[fool.i][4] && fool.rows.every(done)) { fool.end(); busy = 1; } const d = fool.want - fool.paint; if (Math.abs(d) > .004) { fool.paint += d * (1 - Math.exp(-dt * 6)); busy = 1; } else fool.paint = fool.want; if (fool.paint > .01) for (const z of ROWS) C.lamp(CLAIM, z, BAD, 16 * fool.paint); return busy; },
  over(top) { const [x, y] = C.at(CLAIM, .55, ROWS[1]); put(fool.tag, x, y - top); fool.tag.style.opacity = fool.i < 0 ? 0 : 1; },
};
$('#tricks').innerHTML = TRICKS.map((t, i) => `<button data-i="${i}" aria-pressed="false">${t[0]}</button>`).join(''); $('#nextTrick').onclick = () => fool.pick((fool.i + 1) % TRICKS.length); $('#tricks button').classList.add('first'); $('#tricks').onclick = e => { const b = e.target.closest('button'); if (b) fool.pick(+b.dataset.i); };

/* ---------- 6. which commit added the bug? ---------- */
const hunt = {
  n: 0, lo: 0, hi: 0, bug: 0, count: 0, at: -1, T: 0, found: false, auto: false, mine: true, out: $('#findOut'), box: $('#commits'), col: i => Math.round(i - (hunt.n - 1) / 2),
  fresh() { hunt.n = tall() ? 16 : 32; hunt.lo = 0; hunt.hi = hunt.n - 1; hunt.bug = 3 + Math.floor(Math.random() * (hunt.n - 5)); hunt.count = 0; hunt.at = -1; hunt.found = hunt.auto = false; hunt.mine = true; $('#ask').textContent = `Commit 1 is fine. Commit ${hunt.n} crashes. Click a commit to test it, and find the one that added the bug.`; hunt.box.innerHTML = Array.from({ length: hunt.n }, (_, i) => `<button data-i="${i}" aria-label="Test commit ${i + 1}">${i + 1}</button>`).join(''); hunt.keys = $$('button', hunt.box); $('#auto').textContent = 'Let reprobot find it'; $('#auto').disabled = false; hunt.mark(); tell(hunt.out, '0 checks', `It takes reprobot ${hunt.best()}.`); wake(); },
  best() { let lo = 0, hi = hunt.n - 1, k = 0; while (hi - lo > 1) { const m = lo + hi >> 1; k++; if (m >= hunt.bug) hi = m; else lo = m; } return k; },
  mark() { hunt.keys.forEach((b, i) => { b.className = hunt.found && i === hunt.bug ? 'it' : i === hunt.lo || i === 0 && !hunt.count ? 'good end' : i === hunt.hi ? 'bad end' : i < hunt.lo ? 'good' : i > hunt.hi ? 'bad' : ''; }); },
  test(i, auto) { if (hunt.at >= 0 || hunt.found && !auto) return; if (i <= hunt.lo || i >= hunt.hi) { tell(hunt.out, checks(hunt.count), `You already know commit ${i + 1} ${i <= hunt.lo ? 'is fine' : 'crashes'}. Try one in between.`); return; } if (!auto) hunt.auto = false; hunt.count++; hunt.at = i; hunt.T = calm ? 9 : 0; tell(hunt.out, checks(hunt.count), `Building and running commit ${i + 1}.`); wake(); },
  land() { const i = hunt.at, bad = i >= hunt.bug; hunt.at = -1; if (bad) hunt.hi = i; else hunt.lo = i; if (hunt.hi - hunt.lo === 1) { hunt.found = true; const b = hunt.best(), n = hunt.count; tell(hunt.out, `Commit ${hunt.bug + 1} did it.`, !hunt.mine ? `Found in ${checks(n)}. On jq it went through 10 commits in 109 seconds.` : n < b ? `${checks(n)}. Lucky: reprobot needs ${b}.` : n === b ? `${checks(n)}, the same as reprobot. On jq it does 10 in 109 seconds.` : `${checks(n)}. reprobot needs ${b}. On jq it does 10 in 109 seconds.`); $('#auto').textContent = 'Another bug'; $('#auto').disabled = false; } else tell(hunt.out, checks(hunt.count), bad ? `Commit ${i + 1} crashes, so the bug came in there or earlier.` : `Commit ${i + 1} is fine, so the bug came in later.`); hunt.mark(); wake(); },
  step(dt) {
    let busy = 0; const z = HUNTZ, Z0 = z + 4, a = hunt.at; if (a >= 0) { hunt.T += dt; busy = 1; const k = clamp(hunt.T / .55), x = hunt.col(a); C.column(x, mix(Z0, z, k), 1, WARM, .5, -1); C.lamp(x, mix(Z0, z, k), WARM, 8); if (hunt.T > .75) { C.column(x, z, 0, WARM); hunt.land(); } } else if (hunt.auto && !hunt.found) { hunt.pause = (hunt.pause || 0) + dt; busy = 1; if (hunt.pause > (calm ? 0 : .45)) { hunt.pause = 0; hunt.test(hunt.lo + hunt.hi >> 1, true); } }
    for (let i = 0; i < hunt.n; i++) { const x = hunt.col(i), end = i === hunt.lo || i === hunt.hi; if (hunt.found && i === hunt.bug) { C.ring(x, z, BAD, 2.9); C.lamp(x, z, BAD, 17); } else if (i === a) C.ring(x, z, WARM, 2); else if (i <= hunt.lo) C.ring(x, z, PALE, end ? 1 : .22); else if (i >= hunt.hi) { C.ring(x, z, BAD, end ? 2 : .35); if (end) C.lamp(x, z, BAD, 7); } else C.ring(x, z, WARM, .42); } return busy;
  },
  over(top) { const a = C.at(hunt.col(0), 0, HUNTZ), b = C.at(hunt.col(1), 0, HUNTZ), w = b[0] - a[0]; hunt.keys.forEach((e, i) => { const [x, y] = C.at(hunt.col(i), 0, HUNTZ); e.style.width = w.toFixed(1) + 'px'; e.style.height = Math.max(64, w * 2.4).toFixed(0) + 'px'; put(e, x - w / 2, y - top - Math.max(64, w * 2.4) * .42); }); },
};
const checks = n => n === 1 ? '1 check' : n + ' checks';
hunt.box.onclick = e => { const b = e.target.closest('button'); if (b) hunt.test(+b.dataset.i); }; hunt.box.onkeydown = e => { const d = { ArrowRight: 1, ArrowLeft: -1 }[e.key], i = hunt.keys.indexOf(document.activeElement); if (d && i >= 0) { hunt.keys[clamp(i + d, 0, hunt.n - 1)].focus({ preventScroll: true }); e.preventDefault(); } };
$('#auto').onclick = () => { if (hunt.found) { hunt.fresh(); return; } if (hunt.at >= 0) return; hunt.lo = 0; hunt.hi = hunt.n - 1; hunt.count = 0; hunt.mine = false; hunt.auto = true; hunt.pause = 9; hunt.mark(); $('#auto').disabled = true; wake(); };

/* ---------- 7. install, 8. the end ---------- */
const show = { rows: [], load() { show.rows = ROWS.map((z, n) => track(z, { crash: CLAIM, ms: [264, 251, 259][n] })); start(show.rows); wake(); }, step(dt, t) { let busy = 0; show.rows.forEach((r, n) => { if (drive(r, n, dt, t)) busy = 1; }); return busy; }, over: no };
$('#copy').onclick = async () => { const b = $('#copy'); try { await navigator.clipboard.writeText($('#code').textContent); b.textContent = 'Copied'; } catch { b.textContent = 'Select it'; } setTimeout(() => { b.textContent = 'Copy'; }, 1400); show.load(); };
// every ring is an open report; a wave of runs goes over them, and three turn out to be real
const last = {
  T: 0, real: new Set(['8,1', '3,2', '10,3']), load() { last.T = calm ? 99 : 0; wake(); },
  step(dt) { last.T += dt; const head = last.T * 7 - 2; ENDZ.forEach((z, r) => ENDX.forEach((x, c) => { const d = head - c - r * .8, bad = last.real.has(c + ',' + r); C.ring(x, z, d < 0 ? WARM : bad ? BAD : PALE, d < 0 ? .22 : bad ? 2.7 : .13 + 1.2 * Math.exp(-d * 1.3)); if (bad && d > 0) C.lamp(x, z, BAD, 15 * clamp(d * 2)); })); return head < 26; }, over: no,
};

/* ---------- scrolling moves the camera ---------- */
const PART = { hero, type, answers: five, nine, cheat: fool, bisect: hunt, low: show, end: last }, secs = $$('main > section'), view = { ...viewOf('hero') };
const mouse = { x: 0, y: 0, tx: 0, ty: 0 }; addEventListener('pointermove', e => { if (e.pointerType === 'touch') return; mouse.tx = e.clientX / W() * 2 - 1; mouse.ty = e.clientY / H() * 2 - 1; wake(0); }, { passive: true });
function wake(s = 12) { moved = true; awake = Math.max(awake, clock + s); } let clock = 0;
function enter(k) {
  here = k; document.body.dataset.here = k; C.dark(); C.still(); C.show([...drawn], GROUP[k]); $$('.track').forEach(e => e.classList.toggle('on', e.closest('section').dataset.view === k));
  if (k === 'answers' && five.i < 0) five.pick(0); if (k === 'nine') nine.rows.length ? nine.shade() : nine.load(); if (k === 'bisect' && (!hunt.n || hunt.n !== (tall() ? 16 : 32))) hunt.fresh(); if (k === 'low' && !show.rows.length) show.load(); if (k === 'end') last.load(); wake();
}
// between two places; distances change by the same share in the same time
const blend = (a, b, e, to = {}) => { for (const x in b) to[x] = x === 'd' ? a[x] * (b[x] / a[x]) ** e : a[x] + (b[x] - a[x]) * e; return to; };
let path = [0, 0, 1], drawn = new Set(['run']); const seat = i => { const k = secs[i].dataset.view; return k === 'hero' && hero.zoom ? blend(viewOf('hero'), viewOf('dive'), ease(hero.zoom)) : viewOf(k); }; function aim() { blend(seat(path[0]), seat(path[1]), path[2], view); }
function place() {
  const h = H(); let i = 0, k = 1; for (let j = 1; j < secs.length; j++) { const a = clamp((h * .98 - secs[j].getBoundingClientRect().top) / (h * .86)); if (a > 0) { i = j; k = a; } }
  path = [Math.max(0, i - (k < 1 ? 1 : 0)), i, calm ? (k > .5 ? 1 : 0) : ease(k)]; aim();
  const now = secs[k > .5 ? i : Math.max(0, i - 1)].dataset.view; drawn = new Set([GROUP[secs[path[0]].dataset.view], GROUP[secs[path[1]].dataset.view], GROUP[now]]); if (now !== here) enter(now); else C.show([...drawn], GROUP[now]); wake(3);
}
addEventListener('scroll', place, { passive: true }); addEventListener('resize', () => { if (here === 'bisect' && hunt.n !== (tall() ? 16 : 32)) hunt.fresh(); place(); });

function frame(dt, t) {
  clock = t; const s = 1 - Math.exp(-dt * 3.5), dx = mouse.tx - mouse.x, dy = mouse.ty - mouse.y, turn = !calm && Math.abs(dx) + Math.abs(dy) > .003; if (turn) { mouse.x += dx * s; mouse.y += dy * s; }
  const p = PART[here]; C.lamps.length = 0; const run = p.step(dt, t) || moved; if (run) C.shine(); moved = false; const soft = C.settle(dt), busy = run || soft || turn;
  if (busy) { C.look(view, mouse.x, mouse.y); p.over($(`[data-view=${here}] .pin`).getBoundingClientRect().top); } return run || turn ? 1 : soft ? .5 : false;
}
hero.ask(); type.show(); label(five.tag, ''); place(); document.documentElement.classList.add('ready');
removeEventListener('click', early); early.on?.isConnected && early.on.click();   // a click that came before all this was ready
if (core) core.st.run(frame); else { let prev = 0; const loop = n => { frame(Math.min(.05, (n - prev) / 1000), n / 1000); prev = n; requestAnimationFrame(loop); }; requestAnimationFrame(loop); }
Object.assign(window, { __st: core?.st, __c: core, __part: PART, __here: () => here });
