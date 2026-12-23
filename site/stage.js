// The camera, the light and what a lens does to a picture.
import * as T from './three.module.min.js';
export { T };
export const TAU = Math.PI * 2, DEG = Math.PI / 180;
export const clamp = (v, a = 0, b = 1) => Math.max(a, Math.min(b, v)), mix = (a, b, t) => a + (b - a) * t;
export const ease = t => t * t * (3 - 2 * t), ramp = (a, b, v) => ease(clamp((v - a) / (b - a)));
export const follow = (a, b, speed, dt) => a + (b - a) * (1 - Math.exp(-dt * speed));
export const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
export const V = (x = 0, y = 0, z = 0) => new T.Vector3(x, y, z);

// Light boxes around the scene: [width, height, x, y, z, colour, strength]
export function studio(R, bg, boxes, blur = .02) {
  const e = new T.Scene(); e.background = new T.Color(bg);
  for (const [w, h, x, y, z, c, i] of boxes) { const m = new T.Mesh(new T.PlaneGeometry(w, h), new T.MeshBasicMaterial({ color: new T.Color(c).multiplyScalar(i), side: T.DoubleSide })); m.position.set(x, y, z); m.lookAt(0, 0, 0); e.add(m); }
  const p = new T.PMREMGenerator(R), t = p.fromScene(e, blur).texture; p.dispose(); return t;
}

const VERT = 'varying vec2 vUv; void main(){ vUv = position.xy * .5 + .5; gl_Position = vec4(position.xy, 0., 1.); }';
const DEPTH = `uniform sampler2D tD; uniform float uNear, uFar, uFocus, uBlur;
float zOf(vec2 p){ float d = texture2D(tD, p).x; return uNear * uFar / (uFar - d * (uFar - uNear)); }
float coc(float z){ return clamp((z - uFocus) / z * uBlur, -1., 1.); }`;

export function stage(canvas, o = {}) {
  const S = { fov: 26, near: 1, far: 120, focus: 22, blur: 0, radius: 8, bloom: .4, cut: 1.1, exposure: 1, dpr: 1.5, vignette: .3, grain: .012, samples: 4, taps: 32, ...o };
  const R = new T.WebGLRenderer({ canvas, antialias: false, depth: false, stencil: false, powerPreference: 'high-performance' });
  R.toneMapping = T.NoToneMapping; R.setClearColor(0, 1); 
  const scene = new T.Scene(), cam = new T.PerspectiveCamera(S.fov, 1, S.near, S.far), half = { type: T.HalfFloatType, depthBuffer: false }, target = () => new T.WebGLRenderTarget(2, 2, half);
  const main = new T.WebGLRenderTarget(4, 4, { type: T.HalfFloatType, samples: S.samples, depthTexture: new T.DepthTexture(4, 4) }), soft = target(), soft2 = target(), g1 = [target(), target()], g2 = [target(), target()];
  const tri = new T.BufferGeometry(); tri.setAttribute('position', new T.Float32BufferAttribute([-1, -1, 0, 3, -1, 0, -1, 3, 0], 3));
  const quad = new T.Mesh(tri), ortho = new T.OrthographicCamera(-1, 1, 1, -1, 0, 1), flat = new T.Scene(); quad.frustumCulled = false; flat.add(quad);
  const val = v => ({ value: v }), u = { tC: val(main.texture), tD: val(main.depthTexture), tB: val(soft.texture), tG: val(null), tH: val(null), uPx: val(new T.Vector2()), uDir: val(new T.Vector2()), uNear: val(S.near), uFar: val(S.far), uFocus: val(S.focus), uBlur: val(S.blur), uR: val(S.radius), uBloom: val(S.bloom), uCut: val(S.cut), uExp: val(S.exposure), uVig: val(S.vignette), uGrain: val(S.grain), uT: val(0) };
  const pass = (frag, defines) => new T.ShaderMaterial({ uniforms: u, vertexShader: VERT, fragmentShader: 'varying vec2 vUv;\n' + frag, depthTest: false, depthWrite: false, toneMapped: false, defines: defines || {} });
  const small = pass(DEPTH + `uniform sampler2D tC; void main(){ gl_FragColor = vec4(min(texture2D(tC, vUv).rgb, vec3(24.)), zOf(vUv)); }`);
  const dof = pass(DEPTH + `uniform sampler2D tG; uniform vec2 uPx; uniform float uR;
void main(){ vec4 me = texture2D(tG, vUv); float z0 = me.a, a = 0., tot = 1., s0 = abs(coc(z0)) * uR, turn = mod(gl_FragCoord.x + gl_FragCoord.y * 2., 5.) * .4797; vec3 col = me.rgb;
  for (int i = 0; i < ${S.taps}; i++) { float r = sqrt((float(i) + .5) / ${S.taps}.) * uR, t = float(i) * 2.39996323 + turn; vec4 q = texture2D(tG, vUv + vec2(cos(t), sin(t)) * r * uPx); float c = coc(q.a), s = abs(c) * uR; if (q.a > z0) s = min(s, s0 * 2.); float w = smoothstep(r - 1., r + 1., s); col += mix(col / tot, q.rgb, w); tot += 1.; if (c < 0.) a = max(a, w * smoothstep(1., 3., s)); }
  gl_FragColor = vec4(col / tot, a); }`);
  const fill = pass(DEPTH + `uniform sampler2D tG; uniform vec2 uPx; uniform float uR; void main(){ vec4 c = texture2D(tG, vUv); float z = zOf(vUv), r = max(abs(coc(z)), c.a * .5) * uR * .3, n = 1.; if (r > .35) for (int i = 0; i < 9; i++) { float t = float(i) * 2.39996323, q = sqrt((float(i) + .7) / 9.) * r; vec2 p = vUv + vec2(cos(t), sin(t)) * q * uPx; float zs = zOf(p), w = zs < z * .97 && abs(coc(zs)) * uR < 1.5 ? 0. : 1.; c += texture2D(tG, p) * w; n += w; } gl_FragColor = c / n; }`);
  const bright = pass(`uniform sampler2D tB; uniform float uCut; void main(){ vec3 c = min(texture2D(tB, vUv).rgb, vec3(12.)); float l = max(c.r, max(c.g, c.b)); gl_FragColor = vec4(c * smoothstep(uCut, uCut * 2., l), 1.); }`);
  const gauss = pass(`uniform sampler2D tG; uniform vec2 uDir; void main(){ vec3 c = texture2D(tG, vUv).rgb * .1964; for (int i = 1; i < 6; i++) { float k = float(i), w = i == 1 ? .1760 : i == 2 ? .1210 : i == 3 ? .0648 : i == 4 ? .0270 : .0088; c += (texture2D(tG, vUv + uDir * k * 1.4).rgb + texture2D(tG, vUv - uDir * k * 1.4).rgb) * w; } gl_FragColor = vec4(c, 1.); }`);
  const last = pass(DEPTH + `uniform sampler2D tC, tB, tG, tH; uniform float uR, uBloom, uExp, uVig, uGrain, uT;
vec3 fit(vec3 v){ vec3 a = v * (v + .0245786) - .000090537, b = v * (.983729 * v + .4329510) + .238081; return a / b; }
const mat3 AI = mat3(.59719, .07600, .02840, .35458, .90834, .13383, .04823, .01566, .83777), AO = mat3(1.60475, -.10208, -.00327, -.53108, 1.10813, -.07276, -.07367, -.00605, 1.07602);
float hash(vec2 p){ return fract(sin(dot(p, vec2(12.9898, 78.233)) + uT) * 43758.5453); } float soft(vec2 p){ return smoothstep(.5, 1.8, abs(coc(zOf(p))) * uR); }
void main(){ vec3 c = texture2D(tC, vUv).rgb; float z = zOf(vUv);
  #ifdef DOF
  vec2 size = vec2(textureSize(tB, 0)), at = vUv * size - .5, cell = floor(at), part = at - cell; vec4 b = vec4(0.); float all = 0.;
  for (int i = 0; i < 4; i++) { vec2 o = vec2(float(i & 1), float(i >> 1)), p = (cell + o + .5) / size, k = mix(1. - part, part, o); float w = (k.x * k.y + .01) / (.004 + abs(zOf(p) - z) / z); b += texture2D(tB, p) * w; all += w; } b /= all;
  vec2 px = .8 / vec2(textureSize(tC, 0)); float m = soft(vUv) * 2. + soft(vUv + vec2(px.x, 0.)) + soft(vUv - vec2(px.x, 0.)) + soft(vUv + vec2(0., px.y)) + soft(vUv - vec2(0., px.y)); c = mix(c, b.rgb, max(m / 6., b.a));
  #endif
  c += uBloom * (texture2D(tG, vUv).rgb * .6 + texture2D(tH, vUv).rgb * .55); vec2 q = vUv - .5; c *= 1. - uVig * dot(q, q) * 1.6;
  c = clamp(AO * fit(AI * (c * uExp / .6)), 0., 1.); c = mix(c * 12.92, 1.055 * pow(c, vec3(.41666)) - .055, step(.0031308, c)); c += (hash(gl_FragCoord.xy) - .5) * uGrain; gl_FragColor = vec4(c, 1.); }`, S.blur ? { DOF: 1 } : {});
  const draw = (m, to) => { quad.material = m; R.setRenderTarget(to); R.render(flat, ortho); };
  let ratio = 1, sharp = true, W = 1, H = 1; const on = [], first = [];
  function size() {
    W = innerWidth; H = innerHeight; const r = Math.min(S.dpr, devicePixelRatio || 1) * (sharp ? 1 : ratio), w = Math.max(2, Math.round(W * r)), h = Math.max(2, Math.round(H * r)), q = d => [Math.max(1, Math.round(w / d)), Math.max(1, Math.round(h / d))];
    R.setPixelRatio(1); R.setSize(w, h, false); main.setSize(w, h); soft.setSize(...q(2)); soft2.setSize(...q(2)); g1.forEach(t => t.setSize(...q(4))); g2.forEach(t => t.setSize(...q(12))); cam.aspect = W / H; on.forEach(f => f(W, H)); cam.updateProjectionMatrix();
  }
  function render() {
    u.uFocus.value = S.focus; u.uBlur.value = S.blur; u.uBloom.value = S.bloom; u.uExp.value = S.exposure; u.uNear.value = cam.near; u.uFar.value = cam.far; u.uT.value = (u.uT.value + 1.37) % 97;
    first.forEach(f => f()); R.setRenderTarget(main); R.clear(); R.render(scene, cam);
    if (S.blur) { u.uPx.value.set(1 / soft.width, 1 / soft.height); draw(small, soft); u.tG.value = soft.texture; draw(dof, soft2); u.tG.value = soft2.texture; draw(fill, soft); u.tB.value = soft.texture; } else u.tB.value = main.texture;
    if (S.bloom) for (const [g, first] of [[g1, 1], [g2, 0]]) { if (first) draw(bright, g[0]); u.tG.value = g1[0].texture; u.uDir.value.set(1 / g[0].width, 0); draw(gauss, g[1]); u.tG.value = g[1].texture; u.uDir.value.set(0, 1 / g[0].height); draw(gauss, g[0]); }
    u.tG.value = g1[0].texture; u.tH.value = g2[0].texture; draw(last, null);
  }
  function run(step) {
    let prev = 0, load = .016, tick = .0167, t = 0, idle = 9;   // a slow machine draws smaller pictures while things move, and a sharp one as soon as they stand still
    const f = n => { requestAnimationFrame(f); const real = Math.min(.4, (n - prev) / 1000 || 0); prev = n; const dt = Math.min(.05, real); t += dt; if (step(dt, t) === false) { if (real < .04) tick += (real - tick) * .05; if (ratio < 1 && !sharp && ++idle > 9) { sharp = true; size(); render(); } return; } idle = 0; if (ratio < 1 && sharp) { sharp = false; size(); } render(); if (n > 5000) { load += (Math.min(.06, real) - load) * .04; if (load > Math.max(tick, .0164) * 1.19 && ratio > .6) { ratio *= .88; sharp = false; load = .016; size(); } } };
    size(); addEventListener('resize', size); requestAnimationFrame(f);
  }
  const at = v => { const p = v.clone().project(cam); return [(p.x + 1) / 2 * W, (1 - p.y) / 2 * H, p.z]; };
  return { R, scene, cam, set: S, run, render, size, onSize: f => on.push(f), before: f => first.push(f), at, main, get W() { return W; }, get H() { return H; }, get ratio() { return ratio; }, get dots() { return main.width / W; } };
}
