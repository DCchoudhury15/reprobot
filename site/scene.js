// Core memory from close up: a few large magnet rings on tight wires, above black glass. One unit is the way from one ring to the next.
import { T, V, TAU, DEG, clamp, mix, studio, stage } from './stage.js';
const rnd = (s = 7) => () => { s = (Math.imul(s, 1664525) + 1013904223) >>> 0; return s / 4294967296; };

/* ---------- where the rings are. Four groups lie far apart along z, and only the one in front of the camera is drawn ---------- */
const span = (a, b, s = 1) => Array.from({ length: Math.round((b - a) / s) + 1 }, (_, i) => a + i * s);
export const ROWS = [0, -1.8, -3.6], CLAIM = 12, BUGX = [0, 1.7, 3.4], BUGZ = span(0, 8).map(i => -24 - i * 1.18), HUNTZ = -52, ENDX = span(0, 13).map(i => i * 1.5 - 9.75), ENDZ = span(0, 5).map(i => -72 - i * 2.4);
const GROUPS = { run: { xs: span(4, 12), zs: ROWS, corner: 5, seg: 88 }, bugs: { xs: BUGX, zs: BUGZ, corner: 4, seg: 56 }, hunt: { xs: span(-15, 16), zs: [HUNTZ], corner: 4, seg: 48 }, end: { xs: ENDX, zs: ENDZ, corner: 3, seg: 48 } };
const FLOOR = -.98, TEX = 3, GW = 144, GH = 108;   // the light around the rings, three dots per unit

/* ---------- shapes ---------- */
const geo = (pos, nor, uv, ix) => { const g = new T.BufferGeometry(); g.setAttribute('position', new T.Float32BufferAttribute(pos, 3)); g.setAttribute('normal', new T.Float32BufferAttribute(nor, 3)); g.setAttribute('uv', new T.Float32BufferAttribute(uv, 2)); g.setIndex(ix); return g; };
// a rectangle with round corners, turned around the z axis
function ringShape(Ro, Ri, H, r, corner, seg) {
  const m = (Ro + Ri) / 2, a = (Ro - Ri) / 2, P = [], pos = [], nor = [], uv = [], ix = [];
  [[1, 1], [-1, 1], [-1, -1], [1, -1]].forEach(([x, y], q) => { for (let i = 0; i <= corner; i++) { const t = (q + i / corner) * 90 * DEG, c = Math.cos(t), s = Math.sin(t); P.push([m + x * (a - r) + c * r, y * (H - r) + s * r, c, s]); } }); P.push(P[0]);
  P.forEach(([R, z, nr, nz], i) => { for (let j = 0; j <= seg; j++) { const t = j / seg * TAU, c = Math.cos(t), s = Math.sin(t), k = i * (seg + 1) + j; pos.push(R * c, R * s, z); nor.push(nr * c, nr * s, nz); uv.push(j / seg, i / (P.length - 1)); if (j < seg && i < P.length - 1) ix.push(k, k + 1, k + seg + 2, k, k + seg + 2, k + seg + 1); } });
  return geo(pos, nor, uv, ix);
}
// wires along curves; uv.x holds the place along the wire and uv.y the number of the wire
function wires(list, seg, box) {
  const pos = [], nor = [], uv = [], ix = [], dim = [];
  for (const { fn, n, r, id, along } of list) { const base = pos.length / 3; for (let i = 0; i <= n; i++) { const p = fn(i / n), k0 = 1 - clamp(Math.max(box[0] - p.x, p.x - box[2]) / 7), k1 = 1 - clamp(Math.max(box[1] - p.z, p.z - box[3]) / 2.6), d = fn(Math.min(1, i / n + .002)).sub(fn(Math.max(0, i / n - .002))).normalize(), s = V(-d.z, 0, d.x).normalize(), u = s.clone().cross(d); for (let j = 0; j <= seg; j++) { const t = j / seg * TAU, c = Math.cos(t), w = Math.sin(t), x = s.x * c + u.x * w, y = s.y * c + u.y * w, z = s.z * c + u.z * w; pos.push(p.x + x * r, p.y + y * r, p.z + z * r); nor.push(x, y, z); uv.push(p[along], id); dim.push((Math.min(k0, k1) ** 2) * (3 - 2 * Math.min(k0, k1))); if (i < n && j < seg) { const k = base + i * (seg + 1) + j; ix.push(k, k + 1, k + seg + 2, k, k + seg + 2, k + seg + 1); } } } }
  const g = geo(pos, nor, uv, ix); g.setAttribute('aDim', new T.Float32BufferAttribute(dim, 1)); return g;
}

/* ---------- where the camera stands: the point it looks at, the turn, the height angle, the distance; sx and sy move the picture in the window; turn is the way the rings face ---------- */
export const VIEWS = {
  hero: { x: 8.37, y: 0, z: -3, yaw: 41.9, el: 19, d: 9.5, fov: 50, sx: .22, sy: -.115, turn: 45, blur: .85, focus: 6.6 },
  dive: { x: 9.2, y: 0, z: -2.7, yaw: 40.5, el: 18, d: 8.6, fov: 50, sx: .205, sy: -.115, turn: 45, blur: .9, focus: 5.9 },
  type: { x: 7.6, y: .5, z: 0, yaw: -20, el: 20, d: 11.5, fov: 27, sx: 0, sy: 0, turn: -45, blur: 1.6, focus: 11 },
  answers: { x: 8.4, y: 0, z: -2, yaw: 24, el: 24, d: 19, fov: 27, sx: -.22, sy: 0, turn: 45, blur: 1.4, focus: 17 },
  nine: { x: 1.7, y: 0, z: -28.9, yaw: 13, el: 47, d: 25.5, fov: 27, sx: .16, sy: -.012, turn: 45, blur: .7, focus: 24 },
  cheat: { x: 9, y: 0, z: -2, yaw: 56, el: 17, d: 17, fov: 27, sx: .18, sy: 0, turn: 45, blur: 1.4, focus: 15 },
  bisect: { x: .5, y: 0, z: HUNTZ, yaw: 0, el: 24, d: 34, fov: 27, sx: 0, sy: 0, turn: 42, blur: 1, focus: 34, wide: 35 },
  low: { x: 9.2, y: 0, z: -1.8, yaw: 43, el: 14, d: 17.5, fov: 27, sx: .23, sy: -.225, turn: 45, blur: 1.3, focus: 14.5 },
  end: { x: 0, y: 0, z: -75, yaw: -9, el: 14.5, d: 16.5, fov: 40, sx: 0, sy: .13, turn: -38, blur: 1, focus: 12.5 },
};
// the same places for a tall, narrow window
const TALL = {
  hero: { x: 10.3, z: -1.9, yaw: 42, el: 20, fov: 30, d: 10.8, sx: 0, sy: -.055, focus: 9.4, blur: .8 }, dive: { x: 10.7, z: -1.9, yaw: 41, el: 19, fov: 30, d: 9.9, sx: 0, sy: -.055, focus: 8.5, blur: .8 }, type: { x: 8, y: .6, yaw: -7, el: 24, focus: 0, wide: 11 }, answers: { x: 9.2, z: -1.8, yaw: 30, d: 17, sx: 0, sy: -.12, focus: 15.5, blur: 1 },
  nine: { yaw: 8, d: 30, sx: 0, sy: .02, focus: 29, blur: .6 }, cheat: { x: 9.6, z: -1.8, yaw: 46, el: 19, d: 16, sx: 0, sy: .1, focus: 14.6, blur: 1 }, bisect: { wide: 18 }, low: { x: 10, z: -1.8, d: 20, sx: 0, sy: -.1, focus: 18 }, end: { d: 17.5, sy: .1, focus: 13.5 },
};
export const tall = () => innerWidth / innerHeight < .95, lens = (f, a) => a < 1 ? f * 1.48 : clamp(f * Math.sqrt(1.78 / a), f * .89, f * 1.26);
export function viewOf(k) { const v = { exp: 1.1, wide: 0, ...VIEWS[k], ...(tall() ? TALL[k] : {}) }; const a = innerWidth / innerHeight; if ((k === 'hero' || k === 'dive') && !tall() && a < 1.7) { v.sx += (1.7 - a) * .1; v.d *= 1 + (1.7 - a) * .34; v.focus *= 1 + (1.7 - a) * .34; } if (v.wide) { v.d = v.focus = v.wide / (2 * Math.tan(lens(v.fov, a) * DEG / 2) * a); } return v; }
export const GROUP = { hero: 'run', dive: 'run', type: 'run', answers: 'run', nine: 'bugs', cheat: 'run', bisect: 'hunt', low: 'run', end: 'end' };

export function openCore(canvas) {
  const st = stage(canvas, { fov: 27, near: .4, far: 260, focus: 14, blur: 1.2, radius: 12, bloom: .8, cut: 1.15, exposure: 1.1, vignette: .42, grain: .016, taps: 30 }), { scene: S, cam, R } = st, rand = rnd(11);
  S.environment = studio(R, '#070d1f', [[13, 4.5, 1, 9, 1, '#eef4ff', 8], [16, 2.2, -5, 3.6, -13, '#86a8ff', 9], [2.4, 9, 13, 3, 2, '#ffbe8e', 5], [18, 9, 5, 9, 15, '#aebfe6', .85], [2, 10, -14, 4, 4, '#7f9be0', 2.6], [40, 40, 0, -12, 0, '#0b173c', .7]], .025); S.environmentIntensity = 1;
  R.shadowMap.enabled = true; R.shadowMap.type = T.PCFSoftShadowMap; R.shadowMap.autoUpdate = false;

  /* ---------- light that comes from glowing rings and wires: one small picture of it, so forty lamps cost as much as one ---------- */
  const smooth = R.extensions.has('OES_texture_float_linear'), light = new Float32Array(GW * GH * 4), sent = smooth ? light : new Uint16Array(light.length), tGlow = new T.DataTexture(sent, GW, GH, T.RGBAFormat, smooth ? T.FloatType : T.HalfFloatType); tGlow.minFilter = tGlow.magFilter = T.LinearFilter; tGlow.needsUpdate = true;
  const run = new Float32Array(128 * 4 * 4), tRun = new T.DataTexture(run, 128, 4, T.RGBAFormat, T.FloatType); tRun.minFilter = tRun.magFilter = T.NearestFilter; tRun.needsUpdate = true;
  const u = { tGlow: { value: tGlow }, tRun: { value: tRun }, uAt: { value: new T.Vector2() } };
  const GLOW = `uniform sampler2D tGlow; uniform vec2 uAt; varying vec3 vW;
vec3 glowAt(vec2 p){ return texture2D(tGlow, p).rgb; } float sumOf(vec3 c){ return c.r + c.g + c.b; }
vec2 fieldAt(){ return vec2(vW.x - uAt.x, uAt.y - vW.z) * ${TEX}. / vec2(${GW}., ${GH}.); }
vec3 toLamp(vec2 p, float s){ vec2 px = 1. / vec2(${GW}., ${GH}.), g = vec2(sumOf(glowAt(p + vec2(px.x, 0.))) - sumOf(glowAt(p - vec2(px.x, 0.))), sumOf(glowAt(p - vec2(0., px.y))) - sumOf(glowAt(p + vec2(0., px.y)))); float l = length(g) + 1e-5, d = clamp(1.6 * s / l, 0., 7.); return normalize(vec3(g.x / l * d, .3 - vW.y, g.y / l * d) + vec3(0., .001, 0.)); }`;
  const NOISE = `float h3(vec3 p){ return fract(sin(dot(p, vec3(127.1, 311.7, 74.7))) * 43758.5453); }
float n3(vec3 p){ vec3 i = floor(p), f = fract(p); f = f * f * (3. - 2. * f); return mix(mix(mix(h3(i), h3(i + vec3(1., 0., 0.)), f.x), mix(h3(i + vec3(0., 1., 0.)), h3(i + vec3(1., 1., 0.)), f.x), f.y), mix(mix(h3(i + vec3(0., 0., 1.)), h3(i + vec3(1., 0., 1.)), f.x), mix(h3(i + vec3(0., 1., 1.)), h3(i + 1.), f.x), f.y), f.z); }`;
  function lit(m, { hot, wire } = {}) {
    m.onBeforeCompile = s => {
      Object.assign(s.uniforms, u);
      s.vertexShader = s.vertexShader.replace('#include <common>', `#include <common>\nvarying vec3 vW;${hot ? 'attribute vec4 aHot; varying vec4 vHot; varying vec3 vO; varying float vN;' : ''}${wire !== undefined ? 'uniform highp sampler2D tRun; attribute float aDim; varying float vX, vDim; varying vec4 vA, vB;' : ''}`)
        .replace('#include <begin_vertex>', `#include <begin_vertex>\n${hot ? 'vHot = aHot; vO = position; vN = float(gl_InstanceID) * 3.7;' : ''}${wire !== undefined ? `vA = texelFetch(tRun, ivec2(int(uv.y + .5), ${wire}), 0); vB = texelFetch(tRun, ivec2(int(uv.y + .5), ${wire + 1}), 0); vX = uv.x; vDim = aDim;` : ''}`)
        .replace('#include <project_vertex>', `#include <project_vertex>\n#ifdef USE_INSTANCING\nvW = (modelMatrix * instanceMatrix * vec4(transformed, 1.)).xyz;\n#else\nvW = (modelMatrix * vec4(transformed, 1.)).xyz;\n#endif`);
      s.fragmentShader = s.fragmentShader.replace('#include <common>', `#include <common>\n${GLOW}${hot ? NOISE + 'varying vec4 vHot; varying vec3 vO; varying float vN;' : ''}${wire !== undefined ? 'varying float vX, vDim; varying vec4 vA, vB;' : ''}`)
        .replace('#include <lights_fragment_begin>', `#include <lights_fragment_begin>\n{ vec2 p = fieldAt(); vec3 c = glowAt(p); float s = sumOf(c); if (s > .006) { IncidentLight g; g.color = c; g.direction = normalize((viewMatrix * vec4(toLamp(p, s), 0.)).xyz); g.visible = true; RE_Direct(g, geometryPosition, geometryNormal, geometryViewDir, geometryClearcoatNormal, material, reflectedLight); } }`);
      // fired clay: a fine grain, and small flat spots that catch the light
      if (hot) s.fragmentShader = s.fragmentShader.replace('#include <normal_fragment_maps>', `#include <normal_fragment_maps>\n{ vec3 q = vO * 44. + vN; float near = 1. - smoothstep(.02, .3, fwidth(vO.x * 44.) + fwidth(vO.y * 44.)); vec3 g = vec3(n3(q), n3(q + 7.3), n3(q + 13.1)) + .6 * vec3(n3(q * 2.7), n3(q * 2.7 + 5.), n3(q * 2.7 + 9.)) - .8; normal = normalize(normal + g * .15 * near); }`)
        .replace('#include <roughnessmap_fragment>', '#include <roughnessmap_fragment>\nroughnessFactor *= .82 + .4 * n3(vO * 9. + vN);')
        .replace('#include <emissivemap_fragment>', '#include <emissivemap_fragment>\n{ float r = length(vO.xy), in_ = 1. - smoothstep(.245, .405, r); totalEmissiveRadiance += vHot.rgb * vHot.a * (.05 + 3. * in_ * in_ * in_); }');
      if (wire !== undefined) s.fragmentShader = s.fragmentShader.replace('#include <emissivemap_fragment>', '#include <emissivemap_fragment>\n{ float d = (vA.x - vX) * vA.w; totalEmissiveRadiance += vB.rgb * vA.z * (d < 0. ? exp(d * 9.) * 5. : exp(-d * vA.y) * 5. + .16); }');
      if (wire !== undefined) s.fragmentShader = s.fragmentShader.replace('#include <opaque_fragment>', 'outgoingLight *= vDim;\n#include <opaque_fragment>');
    }; m.customProgramCacheKey = () => `core${m.type}${hot ? 1 : 0}${wire ?? 'x'}`; return m;
  }

  /* ---------- the rings ---------- */
  const ferrite = lit(new T.MeshPhysicalMaterial({ color: '#3a3c45', metalness: .72, roughness: .36, clearcoat: .35, clearcoatRoughness: .3, envMapIntensity: 1.25 }), { hot: 1 });
  const all = Object.entries(GROUPS).flatMap(([group, g]) => g.zs.flatMap(z => g.xs.map(x => ({ group, x, z })))), spot = new Map(all.map((o, i) => [o.x + ',' + o.z, i])), now = new Float32Array(all.length * 4), want = new Float32Array(all.length * 4), parts = {}; let first = 0;
  for (const [name, g] of Object.entries(GROUPS)) {
    const n = g.xs.length * g.zs.length, shape = ringShape(.415, .245, .135, .020, g.corner, g.seg), hot = new T.InstancedBufferAttribute(now.subarray(first * 4, (first + n) * 4), 4); hot.setUsage(T.DynamicDrawUsage); shape.setAttribute('aHot', hot);
    const mesh = new T.InstancedMesh(shape, ferrite, n), box = new T.Group(); mesh.castShadow = mesh.receiveShadow = true; mesh.frustumCulled = false; box.add(mesh); box.visible = false; S.add(box);
    if (name === 'run') for (let i = 0; i < n; i++) mesh.setColorAt(i, new T.Color(g.xs[i % g.xs.length] === CLAIM ? '#a02224' : '#ffffff')); parts[name] = { box, mesh, hot, first, n, rest: Array.from({ length: n }, () => [(rand() - .5) * .05, (rand() - .5) * .04, (rand() - .5) * .05, (rand() - .5) * .09, (rand() - .5) * .16]) }; first += n;
  }
  const m4 = new T.Matrix4(), q4 = new T.Quaternion(), eul = new T.Euler(), one = V(1, 1, 1); let faced = {};
  function face(name, deg) { if (faced[name] === deg) return; faced[name] = deg; const p = parts[name]; for (let i = 0; i < p.n; i++) { const o = all[p.first + i], [x, y, z, a, b] = p.rest[i]; eul.set(a, deg * DEG + b, 0); p.mesh.setMatrixAt(i, m4.compose(V(o.x + x, y, o.z + z), q4.setFromEuler(eul), one)); } p.mesh.instanceMatrix.needsUpdate = true; R.shadowMap.needsUpdate = true; }

  /* ---------- the wires: copper along a row, brass along a column ---------- */
  const wob = (a, f, p) => t => a * Math.sin(t * f + p), rowId = new Map(), colId = new Map();
  const copper = lit(new T.MeshStandardMaterial({ color: '#e4631c', metalness: 1, roughness: .42, envMapIntensity: 1.25 }), { wire: 0 }), brass = lit(new T.MeshStandardMaterial({ color: '#8a6a3c', metalness: 1, roughness: .4, envMapIntensity: 1.2 }), { wire: 2 });
  for (const [name, g] of Object.entries(GROUPS)) {
    const x0 = Math.min(...g.xs) - 7.2, x1 = Math.max(...g.xs) + 7.2, z0 = Math.max(...g.zs) + 2.7, z1 = Math.min(...g.zs) - 2.7;
    const rows = g.zs.map(z => { const id = rowId.size, w = wob(.018, 2.1, z * 7), v = wob(.016, 1.3, z * 3); rowId.set(z, id); return { fn: t => { const x = mix(x0, x1, t); return V(x, .058 + w(x), z + v(x)); }, n: 130, r: .043, id, along: 'x' }; });
    const cols = g.xs.map(x => { const id = colId.size, w = wob(.016, 1.7, x * 5), v = wob(.018, 1.2, x); colId.set(name + x, id); return { fn: t => { const z = mix(z0, z1, t); return V(x + w(z), -.058 + v(z), z); }, n: 60, r: .036, id, along: 'z' }; });
    for (const [l, m] of [[rows, copper], [cols, brass]]) { const o = new T.Mesh(wires(l, name === 'run' ? 14 : 9, [Math.min(...g.xs), Math.min(...g.zs), Math.max(...g.xs), Math.max(...g.zs)]), m); o.castShadow = true; o.frustumCulled = false; parts[name].box.add(o); }
  }

  /* ---------- the black glass, and the dark behind it ---------- */
  const back = { uSize: { value: new T.Vector2(1, 1) }, uSpot: { value: new T.Vector2(.72, .62) }, uLift: { value: 1 } };
  const BACK = `uniform vec2 uSize, uSpot; uniform float uLift; vec3 backdrop(vec2 p){ vec2 q = (p - uSpot) * vec2(uSize.x / uSize.y, 1.); return mix(vec3(.0016, .0030, .0085), vec3(.0040, .0080, .0230), smoothstep(.1, 1., p.y)) + vec3(.020, .036, .100) * uLift * exp(-dot(q, q) * 3.2); }`;
  const wall = new T.Mesh(new T.BufferGeometry().setAttribute('position', new T.Float32BufferAttribute([-1, -1, 0, 3, -1, 0, -1, 3, 0], 3)), new T.ShaderMaterial({ depthTest: false, depthWrite: false, uniforms: back, vertexShader: 'varying vec2 vP; void main(){ vP = position.xy * .5 + .5; gl_Position = vec4(position.xy, 1., 1.); }', fragmentShader: `varying vec2 vP; ${BACK} void main(){ gl_FragColor = vec4(backdrop(vP), 1.); }` })); wall.frustumCulled = false; wall.renderOrder = -10; S.add(wall);
  const mir = new T.PerspectiveCamera(), below = new T.WebGLRenderTarget(4, 4, { type: T.HalfFloatType, generateMipmaps: true, minFilter: T.LinearMipmapLinearFilter }), uMirror = { value: new T.Matrix4() }, bias = new T.Matrix4().set(.5, 0, 0, .5, 0, .5, 0, .5, 0, 0, .5, .5, 0, 0, 0, 1), dir = V();
  const glass = new T.Mesh(new T.PlaneGeometry(400, 400).rotateX(-Math.PI / 2), new T.ShaderMaterial({ uniforms: { ...back, ...u, tMirror: { value: below.texture }, uMirror }, vertexShader: 'varying vec3 vW; void main(){ vec4 w = modelMatrix * vec4(position, 1.); vW = w.xyz; gl_Position = projectionMatrix * viewMatrix * w; }', fragmentShader: `${GLOW} ${BACK} uniform sampler2D tMirror; uniform mat4 uMirror;
void main(){ vec4 q = uMirror * vec4(vW, 1.); vec2 p = q.xy / q.w; vec3 to = cameraPosition - vW; float far = length(to), up = to.y / far, f = .05 + .95 * pow(1. - up, 5.), turn = fract(sin(dot(gl_FragCoord.xy, vec2(12.9898, 78.233))) * 43758.5453) * 6.283; vec3 r = vec3(0.);
  for (int i = 0; i < 10; i++) { float a = float(i) * 2.39996 + turn, s = sqrt((float(i) + .5) / 10.); r += textureLod(tMirror, p + vec2(cos(a), sin(a) * 1.7) * s * .10 / far, 1.6).rgb; } r /= 10.;
  vec2 g = fieldAt(); vec3 c = backdrop(gl_FragCoord.xy / uSize) * mix(.55, 1., smoothstep(16., 60., far)); float in_ = step(0., min(g.x, g.y)) * step(max(g.x, g.y), 1.); c += r * mix(.10, .8, f) + glowAt(g) * in_ * vec3(.0035, .005, .008); gl_FragColor = vec4(c, 1.); }` })); glass.position.y = FLOOR; glass.renderOrder = 30; glass.frustumCulled = false; S.add(glass);
  st.onSize(() => { back.uSize.value.set(st.main.width, st.main.height); below.setSize(st.main.width >> 1, st.main.height >> 1); });
  st.before(() => { cam.getWorldDirection(dir); mir.position.set(cam.position.x, 2 * FLOOR - cam.position.y, cam.position.z); mir.up.set(0, 1, 0).applyQuaternion(cam.quaternion); mir.up.y *= -1; mir.lookAt(mir.position.x + dir.x, mir.position.y - dir.y, mir.position.z + dir.z); mir.projectionMatrix.copy(cam.projectionMatrix); mir.projectionMatrix.elements[8] *= -1; mir.projectionMatrixInverse.copy(mir.projectionMatrix).invert(); mir.updateMatrixWorld(); uMirror.value.copy(bias).multiply(mir.projectionMatrix).multiply(mir.matrixWorldInverse); glass.visible = wall.visible = false; R.setRenderTarget(below); R.clear(); R.render(S, mir); glass.visible = wall.visible = true; });

  const key = new T.DirectionalLight('#e9f1ff', 2.1); key.castShadow = true; key.shadow.mapSize.set(2048, 2048); key.shadow.bias = -.0006; key.shadow.normalBias = .012; key.shadow.radius = 3; Object.assign(key.shadow.camera, { left: -11, right: 11, top: 8, bottom: -8, near: 2, far: 40 }); S.add(key, key.target);

  /* ---------- the lamps ---------- */
  const lut = new Float32Array(512), REACH = 9; for (let i = 0; i < 512; i++) { const d = Math.sqrt(i / 512) * REACH, w = clamp(1 - (d / REACH) ** 4); lut[i] = w * w / Math.pow(Math.max(.75, Math.hypot(d, .55)), 1.6); }
  const lamps = []; const lamp = (x, z, c, power) => { if (power > .03) lamps.push([x, z, c[0] * power, c[1] * power, c[2] * power]); };
  function shine() {
    light.fill(0); const k = 512 / (REACH * REACH), ax = u.uAt.value.x, az = u.uAt.value.y;
    for (const [x, z, r, g, b] of lamps) { const cx = (x - ax) * TEX - .5, cy = (az - z) * TEX - .5, R0 = REACH * TEX, x0 = Math.max(0, Math.ceil(cx - R0)), x1 = Math.min(GW - 1, Math.floor(cx + R0)), y0 = Math.max(0, Math.ceil(cy - R0)), y1 = Math.min(GH - 1, Math.floor(cy + R0)); for (let y = y0; y <= y1; y++) for (let q = x0; q <= x1; q++) { const dx = (q - cx) / TEX, dy = (y - cy) / TEX, i = (dx * dx + dy * dy) * k | 0; if (i < 512) { const w = lut[i], o = (y * GW + q) * 4; light[o] += r * w; light[o + 1] += g * w; light[o + 2] += b * w; } } }
    if (!smooth) for (let i = 0; i < light.length; i++) sent[i] = T.DataUtils.toHalfFloat(light[i]); tGlow.needsUpdate = true;
  }

  /* ---------- what the page can do with it ---------- */
  let cur = ''; const on = z => GROUPS[Object.keys(GROUPS).find(k => GROUPS[k].zs.includes(z))].xs;
  // draw these groups; the light falls on the last of them
  function show(names, lead) { for (const k in parts) if (parts[k].box.visible !== names.includes(k)) { parts[k].box.visible = names.includes(k); R.shadowMap.needsUpdate = true; } if (cur === lead) return; cur = lead; const g = GROUPS[cur], x = (Math.min(...g.xs) + Math.max(...g.xs)) / 2, z = (Math.min(...g.zs) + Math.max(...g.zs)) / 2; u.uAt.value.set(x - GW / TEX / 2, z + GH / TEX / 2); key.target.position.set(x, 0, z); key.position.set(x - 5, 16, z + 7); R.shadowMap.needsUpdate = true; }
  // the colour and strength a ring should have; it gets there softly
  const ring = (x, z, c, w) => { const i = spot.get(x + ',' + z); if (i === undefined) return; const o = i * 4; if (w > 0) { want[o] = c[0]; want[o + 1] = c[1]; want[o + 2] = c[2]; if (now[o + 3] < .02) { now[o] = c[0]; now[o + 1] = c[1]; now[o + 2] = c[2]; } } want[o + 3] = w; };
  const dark = () => { for (let i = 3; i < want.length; i += 4) want[i] = 0; }, wire = (z, head, w, c, tail = .55, dir = 1) => put(rowId.get(z), 0, head, w, c, tail, dir), column = (x, head, w, c, tail = .55, dir = -1) => put(colId.get(cur + x), 2, head, w, c, tail, dir);
  const put = (n, k, head, w, c, tail, dir) => { if (n === undefined) return; const o = (k * 128 + n) * 4, q = o + 512; run[o] = head; run[o + 1] = tail; run[o + 2] = w; run[o + 3] = dir; if (c) { run[q] = c[0]; run[q + 1] = c[1]; run[q + 2] = c[2]; } tRun.needsUpdate = true; }, still = () => { for (let i = 0; i < 128; i++) run[i * 4 + 2] = run[(256 + i) * 4 + 2] = 0; tRun.needsUpdate = true; };
  function settle(dt) { const s = 1 - Math.exp(-dt * 10); let far = 0; for (let i = 0; i < want.length; i++) { const d = want[i] - now[i]; if (d) { if (Math.abs(d) < .002) now[i] = want[i]; else { now[i] += d * s; far = 1; } } } if (far) for (const k in parts) parts[k].hot.needsUpdate = true; return far; }
  const eye = V(), to = V();
  function look(v, px = 0, py = 0) { const yaw = v.yaw * DEG + px * .07, el = v.el * DEG + py * .035, a = st.W / st.H; cam.fov = lens(v.fov, a); cam.setViewOffset(st.W, st.H, -v.sx * st.W, -v.sy * st.H, st.W, st.H); to.set(v.x, v.y, v.z); eye.set(v.x + Math.sin(yaw) * v.d * Math.cos(el), v.y + v.d * Math.sin(el), v.z + Math.cos(yaw) * v.d * Math.cos(el)); cam.position.copy(eye); cam.lookAt(to); cam.updateProjectionMatrix(); cam.updateMatrixWorld(); st.set.focus = v.focus || v.d * .88; st.set.blur = v.blur; st.set.exposure = v.exp; for (const k in parts) if (parts[k].box.visible) face(k, v.turn); back.uSpot.value.set(.5 + v.sx * .9, .6 - v.sy); }
  show(['run'], 'run');
  return { st, S, cam, ring, dark, still, wire, column, settle, lamp, lamps, shine, look, show, on, at: (x, y, z) => st.at(V(x, y, z)), now, want, of: (x, z) => { const i = spot.get(x + ',' + z); return i === undefined ? null : [...want.subarray(i * 4, i * 4 + 4)]; }, count: all.length, key, mats: { ferrite, copper, brass }, back };
}
