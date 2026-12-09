// 3D model of one cluster: cabinet, rig, 10 suction lines, 5 outlets.
// Geometry is built once; update(snapshot) only changes properties.
import * as THREE from 'three';
import { OrbitControls } from 'three/addons/OrbitControls.js';
import { CSS2DRenderer, CSS2DObject } from 'three/addons/CSS2DRenderer.js';
import { t } from './i18n.js';

const V = (x, y, z) => new THREE.Vector3(x, y, z);
const Y0 = 0.6; // main pipe height
const UP = V(0, 1, 0);
const LINE_X = (i) => -9.5 + (i - 1) * 1.6; // suction line i (1..10)
const OUT_Z = (i) => -4.4 + (i - 1) * 2.2; // outlet i (1..5)
const MAN_Y = [0.6, 1.3]; // manifold heights for chemical 1 / 2
const WATER = '#1e88e5';

const mat = (color, o = {}) => new THREE.MeshStandardMaterial({ color, roughness: 0.6, metalness: 0.1, ...o });
const M = {
  pipe: mat('#9aa5b1'), chem: mat('#dfe6ec', { transparent: true, opacity: 0.85 }), dark: mat('#37474f'),
  metal: mat('#b0bec5', { metalness: 0.5, roughness: 0.4 }), white: mat('#fafafa'), cabinet: mat('#c5ccd3'),
  pcb: mat('#1b5e20'), pcbE8: mat('#0d47a1'), yellow: mat('#fdd835'), red: mat('#d32f2f'), blue: mat('#1565c0'),
  glass: mat('#e3f2fd', { transparent: true, opacity: 0.25, depthWrite: false }),
};

// Dashed texture scrolled along pipes to show flow.
function makeDashTexture() {
  const c = document.createElement('canvas'); c.width = 4; c.height = 64;
  const g = c.getContext('2d'); g.fillStyle = '#fff'; g.fillRect(0, 0, 4, 28);
  const tx = new THREE.CanvasTexture(c); tx.wrapS = tx.wrapT = THREE.RepeatWrapping; return tx;
}
const dashTex = makeDashTexture();

export function createScene(container, { onPick }) {
  const renderer = new THREE.WebGLRenderer({ antialias: true });
  renderer.setPixelRatio(Math.min(devicePixelRatio, 2));
  container.appendChild(renderer.domElement);
  const labelRenderer = new CSS2DRenderer();
  labelRenderer.domElement.className = 'label-layer';
  container.appendChild(labelRenderer.domElement);

  const scene = new THREE.Scene();
  scene.background = new THREE.Color('#e8edf1');
  const camera = new THREE.PerspectiveCamera(42, 1, 0.1, 300);
  camera.position.set(3.5, 26, 21);
  const controls = new OrbitControls(camera, renderer.domElement);
  controls.target.set(3.5, 0, -3);
  controls.enableDamping = true;
  controls.zoomToCursor = true;
  controls.maxPolarAngle = Math.PI * 0.49;

  scene.add(new THREE.HemisphereLight('#ffffff', '#8d9aa5', 1.6));
  const sun = new THREE.DirectionalLight('#ffffff', 1.4); sun.position.set(-10, 20, 12); scene.add(sun);
  const ground = new THREE.Mesh(new THREE.PlaneGeometry(70, 40), mat('#d5dbe0'));
  ground.rotation.x = -Math.PI / 2; ground.position.set(4, 0, -2); scene.add(ground);

  const pickables = []; // meshes with userData.pick = {kind, ...}
  const flows = []; // {mats, speed, color}
  const anchors = {}; // annotation id → {pos, off}

  function add(mesh, pick, tip, parent = scene) {
    parent.add(mesh);
    if (pick) { mesh.userData.pick = pick; mesh.userData.tip = tip; pickables.push(mesh); }
    return mesh;
  }
  function cylBetween(a, b, r, m, open = false) {
    const dir = V().subVectors(b, a), len = dir.length();
    const mesh = new THREE.Mesh(new THREE.CylinderGeometry(r, r, len, 12, 1, open), m);
    mesh.position.copy(a).addScaledVector(dir, 0.5);
    mesh.quaternion.setFromUnitVectors(UP, dir.normalize());
    return mesh;
  }
  // A pipe along points, with an elbow at every joint and a flow overlay. Returns the flow handle.
  function pipePath(points, r, m, color = WATER, parent = scene) {
    const f = { mats: [], speed: 0, color };
    for (let i = 0; i < points.length - 1; i++) {
      parent.add(cylBetween(points[i], points[i + 1], r, m));
      if (i > 0) { const e = new THREE.Mesh(new THREE.SphereGeometry(r * 1.15, 10, 8), m); e.position.copy(points[i]); parent.add(e); }
      const len = points[i].distanceTo(points[i + 1]);
      const tx = dashTex.clone(); tx.needsUpdate = true; tx.repeat.set(1, len / 0.35);
      const fm = new THREE.MeshBasicMaterial({ map: tx, color, transparent: true, depthWrite: false, opacity: 0.9 });
      const ov = cylBetween(points[i], points[i + 1], r * 1.12, fm, true);
      ov.visible = false; parent.add(ov); fm.userData.mesh = ov;
      f.mats.push(fm);
    }
    flows.push(f);
    return f;
  }
  const box = (w, h, d, m, x, y, z) => { const b = new THREE.Mesh(new THREE.BoxGeometry(w, h, d), m); b.position.set(x, y, z); return b; };
  const cyl = (r, h, m, x, y, z, seg = 16) => { const c = new THREE.Mesh(new THREE.CylinderGeometry(r, r, h, seg), m); c.position.set(x, y, z); return c; };
  const sphere = (r, m, x, y, z) => { const s = new THREE.Mesh(new THREE.SphereGeometry(r, 12, 10), m); s.position.set(x, y, z); return s; };
  const lamp = (color, x, y, z) => { const m = new THREE.MeshStandardMaterial({ color: '#555', emissive: color, emissiveIntensity: 0 }); const s = sphere(0.09, m, x, y, z); scene.add(s); return m; };

  // ---------- pump ----------
  const inletFlow = pipePath([V(-8, Y0, 5), V(-8, Y0, 0.3)], 0.12, M.pipe);
  add(cyl(0.5, 0.45, M.blue, -8, Y0, 0), { kind: 'annot', id: 'pump' }).rotation.z = Math.PI / 2; // volute
  add(cyl(0.36, 1.6, M.blue, -9.1, Y0, 0), { kind: 'annot', id: 'pump' }).rotation.z = Math.PI / 2; // motor
  add(box(1.7, 0.15, 0.8, M.dark, -8.8, 0.08, 0)); // base
  const cage = cyl(0.38, 0.3, new THREE.MeshStandardMaterial({ color: '#90a4ae', wireframe: true }), -10.05, Y0, 0, 10);
  cage.rotation.z = Math.PI / 2; scene.add(cage);
  const rotor = new THREE.Group(); rotor.position.set(-10.05, Y0, 0);
  for (let i = 0; i < 6; i++) {
    const blade = box(0.04, 0.6, 0.12, M.yellow, 0, 0, 0);
    blade.rotation.x = (i * Math.PI) / 3; blade.rotation.y = 0.4; rotor.add(blade);
  }
  scene.add(rotor);
  anchors.pump = { pos: V(-9, Y0 + 0.4, 0.3), off: V(-1.2, 0.6, 2.6) };

  // ---------- main pipe & instruments ----------
  const mainFlow = pipePath([V(-7.75, Y0, 0), V(9, Y0, 0)], 0.12, M.pipe);
  // pressure switch (mechanical)
  add(cylBetween(V(-7.3, Y0, 0), V(-7.3, Y0 + 0.45, 0), 0.03, M.metal));
  const pswMat = mat('#78909c'); add(box(0.25, 0.2, 0.18, pswMat, -7.3, Y0 + 0.55, 0), { kind: 'annot', id: 'pswitch' });
  anchors.pswitch = { pos: V(-7.3, Y0 + 0.65, 0), off: V(-2.5, 1.6, 1.0) };
  // PT1, gauge, filter, PT2
  const ptMats = {};
  for (const [id, x] of [['pressure', -6.8], ['pressure2', -3.2]]) {
    add(cylBetween(V(x, Y0, 0), V(x, Y0 + 0.4, 0), 0.03, M.metal));
    add(cyl(0.09, 0.35, M.metal, x, Y0 + 0.55, 0), { kind: 'annot', id });
    ptMats[id] = lamp('#4caf50', x, Y0 + 0.78, 0);
    anchors[id] = { pos: V(x, Y0 + 0.8, 0), off: id === 'pressure' ? V(0.4, 1.2, 1.9) : V(1.5, 2.6, 0.6) };
  }
  add(cylBetween(V(-6, Y0, 0), V(-6, Y0 + 0.5, 0), 0.03, M.metal));
  const dial = cyl(0.36, 0.08, M.white, -6, Y0 + 0.85, 0.05, 24); dial.rotation.x = Math.PI / 2; scene.add(dial);
  const rim = new THREE.Mesh(new THREE.TorusGeometry(0.36, 0.03, 6, 24), M.dark); rim.position.set(-6, Y0 + 0.85, 0.1); scene.add(rim);
  for (let b = 0; b <= 10; b++) { // tick marks 0..10 bar
    const a = gaugeAngle(b), tick = box(0.015, b % 5 ? 0.05 : 0.09, 0.01, b >= 4 ? M.red : M.dark, 0, 0, 0);
    tick.position.set(-6 + Math.sin(a) * 0.29, Y0 + 0.85 + Math.cos(a) * 0.29, 0.1); tick.rotation.z = -a; scene.add(tick);
  }
  const needle = new THREE.Group(); needle.position.set(-6, Y0 + 0.85, 0.11);
  const nb = box(0.02, 0.3, 0.01, M.red, 0, 0.13, 0); needle.add(nb); scene.add(needle);
  const filterMat = mat('#c62828');
  add(cyl(0.34, 1.0, filterMat, -4.5, Y0 + 0.15, 0), { kind: 'annot', id: 'filter' });
  add(cyl(0.38, 0.12, M.dark, -4.5, Y0 + 0.7, 0));
  anchors.filter = { pos: V(-4.5, Y0 + 0.75, 0), off: V(0.3, 0.1, 3.0) };

  // venturis (converging + diverging cones)
  const venturiMats = [];
  for (const [x, k] of [[-1, 0], [1, 1]]) {
    const vm = mat('#8d6e63', { emissive: '#000000' }); venturiMats.push(vm);
    const c1 = new THREE.Mesh(new THREE.CylinderGeometry(0.07, 0.18, 0.4, 12), vm); c1.rotation.z = Math.PI / 2; c1.position.set(x - 0.2, Y0, 0); scene.add(c1);
    const c2 = new THREE.Mesh(new THREE.CylinderGeometry(0.18, 0.07, 0.4, 12), vm); c2.rotation.z = Math.PI / 2; c2.position.set(x + 0.2, Y0, 0); scene.add(c2);
  }
  // EC/pH probe
  add(cyl(0.16, 0.25, M.metal, 3, Y0 + 0.15, 0));
  add(cyl(0.07, 0.8, M.dark, 3, Y0 + 0.65, 0), { kind: 'annot', id: 'ec' });
  const probeLed = lamp('#4caf50', 3, Y0 + 1.1, 0);
  anchors.ec = { pos: V(3, Y0 + 1.05, 0), off: V(-1.0, 0.9, 2.0) };
  anchors.ph = { pos: V(3, Y0 + 1.05, 0), off: V(0.2, 1.9, 0.8) };
  anchors.water_temp = { pos: V(3, Y0 + 1.05, 0), off: V(0.6, -0.2, 2.6) };

  // ---------- outlets ----------
  // One group per outlet so only the physical outlet count is drawn (snapshot.greenhouses).
  const zoneGroups = [1, 2, 3, 4, 5].map(() => { const g = new THREE.Group(); scene.add(g); return g; });
  // Header segments between outlets; the main pipe joins at outlet 3 (z=0), so 1–2 and 2–3 always exist.
  const header = [[1, 2, scene], [2, 3, scene], [3, 4, zoneGroups[3]], [4, 5, zoneGroups[4]]]
    .map(([a, b, parent]) => pipePath([V(9, Y0, OUT_Z(b === 4 || b === 5 ? a : b)), V(9, Y0, OUT_Z(b === 4 || b === 5 ? b : a))], 0.12, M.pipe, WATER, parent));
  const zones = [];
  for (let i = 1; i <= 5; i++) {
    const z = OUT_Z(i), g = zoneGroups[i - 1];
    const flow = pipePath([V(9, Y0, z), V(17, Y0, z)], 0.09, M.pipe, WATER, g);
    const body = add(sphere(0.18, mat('#546e7a'), 11.5, Y0, z), { kind: 'annot', id: `zone.${i}` }, undefined, g);
    const actMat = new THREE.MeshStandardMaterial({ color: '#455a64', emissive: '#ffb300', emissiveIntensity: 0 });
    add(box(0.28, 0.3, 0.28, actMat, 11.5, Y0 + 0.35, z), { kind: 'annot', id: `zone.${i}` }, undefined, g);
    const handle = box(0.5, 0.05, 0.06, M.red, 11.5, Y0 + 0.55, z); g.add(handle);
    const ghMat = new THREE.MeshStandardMaterial({ color: '#ffffff', transparent: true, opacity: 0.45, side: THREE.DoubleSide });
    const gh = new THREE.Mesh(new THREE.CylinderGeometry(0.9, 0.9, 5, 14, 1, true, -Math.PI / 2, Math.PI), ghMat);
    gh.rotation.z = Math.PI / 2; gh.position.set(19.5, 0, z); g.add(gh);
    for (let p = 0; p < 6; p++) g.add(box(0.5, 0.25, 0.9, mat('#66bb6a'), 17.6 + p * 0.75, 0.13, z));
    const lblEl = document.createElement('div'); lblEl.className = 'gh-label';
    const lbl = new CSS2DObject(lblEl); lbl.position.set(19.5, 1.4, z); g.add(lbl);
    zones.push({ body, actMat, handle, flow, ghMat, lblEl, name: '' });
    anchors[`zone.${i}`] = { pos: V(11.5, Y0 + 0.5, z), off: V(-0.6, 1.3, 0.7) };
  }

  // ---------- suction lines ----------
  const tanks = [], lines = [], solenoids = [];
  for (let i = 1; i <= 10; i++) {
    const x = LINE_X(i), chem = ((i - 1) % 2) + 1, hm = MAN_Y[chem - 1];
    add(cyl(0.38, 1.6, M.glass, x, 0.8, -10), { kind: 'annot', id: `tank.${i}` });
    const liqMat = mat('#888', { transparent: true, opacity: 0.85 });
    const liquid = cyl(0.34, 1.5, liqMat, x, 0.05, -10); liquid.geometry.translate(0, 0.75, 0); scene.add(liquid);
    tanks.push({ liquid, liqMat });
    anchors[`tank.${i}`] = { pos: V(x, 1.65, -10), off: V(0, 3.4 + ((i - 1) % 4) * 1.4, -0.6) }; // 4 staggered rows so neighbours don't collide

    const flow = pipePath([V(x, 0.25, -9.6), V(x, 0.25, -7.3), V(x, 1.75, -7.3), V(x, 1.75, -5.0), V(x, hm, -5.0), V(x, hm, -4.2)], 0.035, M.chem, '#888');
    add(cylBetween(V(x - 0.12, 0.25, -9.0), V(x + 0.12, 0.25, -9.0), 0.06, M.blue)); // hand valve
    add(box(0.05, 0.05, 0.25, M.red, x, 0.36, -9.0));
    add(cyl(0.08, 0.28, M.dark, x, 0.3, -8.3)); // line filter
    add(cyl(0.085, 1.1, M.glass, x, 1.0, -7.3), { kind: 'annot', id: `flowmeter.${i}` }); // flowmeter tube
    const flt = new THREE.Mesh(new THREE.ConeGeometry(0.07, 0.12, 10), M.red); flt.rotation.x = Math.PI; flt.position.set(x, 0.5, -7.3); scene.add(flt);
    lines.push({ flow, float: flt });
    anchors[`flowmeter.${i}`] = { pos: V(x, 1.55, -7.3), off: V(0, 0.3 + ((i - 1) % 4) * 1.4, 0) };
    const coilMat = new THREE.MeshStandardMaterial({ color: '#263238', emissive: '#ffd600', emissiveIntensity: 0 });
    add(box(0.13, 0.13, 0.18, M.metal, x, 1.75, -6.0));
    add(cyl(0.07, 0.18, coilMat, x, 1.9, -6.0), { kind: 'annot', id: `pair.${Math.ceil(i / 2)}` });
    solenoids.push(coilMat);
  }
  for (let k = 1; k <= 5; k++) anchors[`pair.${k}`] = { pos: V((LINE_X(2 * k - 1) + LINE_X(2 * k)) / 2, 2.0, -6.0), off: V(0, 0.3, 1.6) };
  // Each manifold: left run, right run (lines on both sides of the branch), branch to its venturi.
  const manifolds = [[0, -1, [V(-1, MAN_Y[0], -0.15)]], [1, 1, [V(1, MAN_Y[1], 0), V(1, Y0 + 0.1, 0)]]].map(([c, xb, tail]) => {
    const y = MAN_Y[c], xs = [1, 2, 3, 4, 5].map((n) => LINE_X(2 * n - 1 + c));
    return [pipePath([V(xs[0], y, -4.2), V(xb, y, -4.2)], 0.06, M.chem, '#888'), pipePath([V(xs[4], y, -4.2), V(xb, y, -4.2)], 0.06, M.chem, '#888'),
      pipePath([V(xb, y, -4.2), ...tail], 0.06, M.chem, '#888')];
  });

  // ---------- cabinet ----------
  const CX = -12.6, CZ = 4, FZ = CZ + 0.36;
  scene.add(box(3.2, 3.0, 0.7, M.cabinet, CX, 1.7, CZ));
  scene.add(box(3.0, 2.8, 0.02, M.white, CX, 1.7, FZ + 0.005)); // in front of the cabinet face (no z-fighting)
  scene.add(box(1.0, 0.6, 0.04, M.pcb, CX - 0.9, 2.65, FZ + 0.03));
  scene.add(box(0.8, 0.45, 0.04, M.pcbE8, CX + 0.1, 2.7, FZ + 0.03));
  const ledRow = (n, x0, y, color) => Array.from({ length: n }, (_, i) => lamp(color, x0 + i * 0.11, y, FZ + 0.06));
  const b8Leds = ledRow(8, CX - 1.28, 2.78, '#ff5252'), diLeds = ledRow(8, CX - 1.28, 2.52, '#69f0ae'), e8Leds = ledRow(8, CX - 0.27, 2.7, '#ff5252');
  const contactorMat = mat('#eceff1');
  add(box(0.4, 0.5, 0.3, contactorMat, CX + 0.95, 2.65, FZ + 0.1), { kind: 'annot', id: 'contactor' });
  anchors.contactor = { pos: V(CX + 0.95, 2.9, FZ + 0.1), off: V(0, 1.9, -0.3) };
  const cabLabel = (text, x, y) => { const el = document.createElement('div'); el.className = 'cab-label'; el.textContent = text; const o = new CSS2DObject(el); o.position.set(x, y, FZ + 0.05); scene.add(o); };
  cabLabel('B8', CX - 0.9, 3.05); cabLabel('E8v3', CX + 0.1, 3.05);
  const greenLamp = lamp('#00e676', CX - 1.2, 1.9, FZ + 0.02), redLamp = lamp('#ff1744', CX - 0.85, 1.9, FZ + 0.02);
  add(cyl(0.16, 0.06, M.yellow, CX - 0.35, 1.9, FZ + 0.02)).rotation.x = Math.PI / 2;
  const estop = add(cyl(0.12, 0.12, M.red, CX - 0.35, 1.9, FZ + 0.1), { kind: 'estop' }, t('estop')); estop.rotation.x = Math.PI / 2;
  const key = new THREE.Group(); key.position.set(CX + 0.25, 1.9, FZ + 0.05);
  const keyBody = cyl(0.11, 0.06, M.dark, 0, 0, 0); keyBody.rotation.x = Math.PI / 2; key.add(keyBody);
  const keyBar = box(0.04, 0.18, 0.05, M.white, 0, 0.03, 0.04); key.add(keyBar);
  keyBody.userData = { pick: { kind: 'mode' }, tip: t('modeSwitch') }; pickables.push(keyBody); scene.add(key);
  add(cyl(0.08, 0.08, M.blue, CX + 0.75, 1.9, FZ + 0.05), { kind: 'reset' }, t('resetBtn')).rotation.x = Math.PI / 2;
  const handSwitches = {};
  const hs = (name, x, y, tip) => {
    scene.add(box(0.14, 0.18, 0.04, M.dark, x, y, FZ + 0.035));
    const lever = new THREE.Group(); lever.position.set(x, y, FZ + 0.04);
    const lv = box(0.04, 0.16, 0.04, M.metal, 0, 0.06, 0); lever.add(lv); scene.add(lever);
    lv.userData = { pick: { kind: 'switch', name }, tip }; pickables.push(lv);
    handSwitches[name] = lever;
  };
  hs('pump', CX - 1.2, 1.3, t('handPump'));
  for (let i = 1; i <= 5; i++) hs(`zone.${i}`, CX - 0.7 + (i - 1) * 0.35, 1.3, t('handZone', { n: i }));
  for (let k = 1; k <= 5; k++) hs(`pair.${k}`, CX - 0.7 + (k - 1) * 0.35, 0.8, t('handPair', { n: k }));

  // ---------- labels with leader lines ----------
  const leaderMat = new THREE.LineBasicMaterial({ color: '#607d8b' });
  function attachLabel(id, el) {
    const a = anchors[id];
    const pos = a.pos.clone().add(a.off);
    const obj = new CSS2DObject(el); obj.position.copy(pos); scene.add(obj);
    const line = new THREE.Line(new THREE.BufferGeometry().setFromPoints([a.pos, pos]), leaderMat); scene.add(line);
    return { obj, line, setVisible(v) { obj.visible = v; line.visible = v; el.style.display = v ? '' : 'none'; } };
  }

  // ---------- picking & tooltip ----------
  const ray = new THREE.Raycaster(), ndc = new THREE.Vector2();
  function hit(e) {
    const r = renderer.domElement.getBoundingClientRect();
    ndc.set(((e.clientX - r.left) / r.width) * 2 - 1, -((e.clientY - r.top) / r.height) * 2 + 1);
    ray.setFromCamera(ndc, camera);
    return ray.intersectObjects(pickables, false).find((h) => shown(h.object))?.object;
  }
  let downAt = null;
  renderer.domElement.addEventListener('pointerdown', (e) => { downAt = [e.clientX, e.clientY]; });
  renderer.domElement.addEventListener('pointerup', (e) => {
    if (!downAt || Math.hypot(e.clientX - downAt[0], e.clientY - downAt[1]) > 4) return; // a drag, not a click
    const o = hit(e); if (o) onPick(o.userData.pick, e);
  });
  const tipEl = document.createElement('div'); tipEl.className = 'tooltip'; container.appendChild(tipEl);
  let lastMove = 0;
  renderer.domElement.addEventListener('pointermove', (e) => {
    if (performance.now() - lastMove < 60) return; lastMove = performance.now();
    const o = hit(e);
    renderer.domElement.style.cursor = o ? 'pointer' : '';
    tipEl.style.display = o?.userData.tip ? 'block' : 'none';
    if (o?.userData.tip) { const r = container.getBoundingClientRect(); tipEl.textContent = o.userData.tip; tipEl.style.left = `${e.clientX - r.left + 12}px`; tipEl.style.top = `${e.clientY - r.top + 12}px`; }
  });

  // ---------- update from snapshot ----------
  const anim = { speed: 0, needle: 0 };
  const setFlow = (f, speed, color) => { f.speed = speed; if (color && color !== f.color) { f.color = color; f.mats.forEach((m) => m.color.set(color)); } };
  const glow = (m, on, k = 1.2) => { m.emissiveIntensity = on ? k : 0; };

  function update(s) {
    const pl = s.plant, io = s.io;
    const flowing = pl.main_flow_lpm > 1;
    anim.speed = pl.pump.speed_frac || 0;
    anim.needle = gaugeAngle(Math.min(10, pl.pressure_bar));
    setFlow(inletFlow, flowing ? pl.main_flow_lpm / 40 : 0);
    setFlow(mainFlow, flowing ? pl.main_flow_lpm / 40 : 0);
    pswMat.color.set(pl.pressure_switch_open ? '#e53935' : '#78909c');
    filterMat.color.setRGB(0.78 - pl.filter_clog * 0.4, 0.16 + pl.filter_clog * 0.15, 0.16);
    ptMats.pressure.emissive.set(sensorOK(io.ai_ma[2]) ? '#4caf50' : '#f44336'); ptMats.pressure.emissiveIntensity = 1;
    ptMats.pressure2.emissive.set(sensorOK(io.ai_ma[3]) ? '#4caf50' : '#f44336'); ptMats.pressure2.emissiveIntensity = 1;
    probeLed.emissive.set(io.rs485.probe ? '#4caf50' : '#f44336'); probeLed.emissiveIntensity = 1;

    const names = Object.fromEntries((s.fw.config?.greenhouses || []).map((g) => [g.no, g]));
    pl.zones.forEach((z, i) => {
      const zz = zones[i];
      glow(zz.actMat, z.cmd, 0.9);
      zz.handle.rotation.y = z.open ? Math.PI / 2 : 0; // handle along the pipe = open
      zz.body.material.color.set(z.stuck ? '#e53935' : '#546e7a');
      const q = z.open && flowing ? pl.main_flow_lpm / 40 : 0;
      setFlow(zz.flow, q);
      zz.ghMat.color.set(q > 0 ? '#bbdefb' : '#ffffff');
      const g = names[i + 1], name = g?.name || t('greenhouseN', { n: i + 1 });
      if (name !== zz.name) { zz.name = name; zz.lblEl.textContent = name; }
      zz.lblEl.classList.toggle('disabled', !!s.fw.config && (!g || !g.enabled));
    });
    const zq = pl.zones.map((z) => z.open && flowing), q = pl.main_flow_lpm / 40;
    [zq[0], zq[0] || zq[1], zq[3] || zq[4], zq[4]].forEach((on, k) => setFlow(header[k], on ? q : 0));
    const n = zoneCount(s);
    zoneGroups.forEach((g, i) => { g.visible = i < n; });

    const chemFlow = [0, 0], chemColor = ['#888', '#888'];
    pl.tanks.forEach((tk, i) => {
      const frac = Math.max(0.001, tk.level_l / tk.capacity_l);
      tanks[i].liquid.scale.y = frac;
      tanks[i].liqMat.color.set(tk.color || '#888');
    });
    pl.lines.forEach((ln, i) => {
      const L = lines[i], pair = pl.pairs[Math.floor(i / 2)], chem = i % 2; // wiring is fixed: line i → pair ⌈i/2⌉
      L.float.position.y = 0.5 + Math.min(1, ln.flow_lpm / 11) * 1.0;
      const color = ln.air ? '#ff9800' : pl.tanks[i].color || '#888';
      setFlow(L.flow, ln.flow_lpm > 0.05 ? 0.3 + ln.flow_lpm / 6 : ln.air ? 0.3 : 0, color);
      glow(solenoids[i], pair.cmd, 1.4);
      solenoids[i].color.set(pair.stuck ? '#e53935' : '#263238');
      if (ln.flow_lpm > 0.05) { chemFlow[chem] += ln.flow_lpm; chemColor[chem] = pl.tanks[i].color || '#888'; }
    });
    manifolds.forEach((fs, k) => {
      fs.forEach((f) => setFlow(f, chemFlow[k] > 0.05 ? 0.3 + chemFlow[k] / 6 : 0, chemColor[k]));
      venturiMats[k].emissive.set(chemFlow[k] > 0.05 ? chemColor[k] : '#000000'); venturiMats[k].emissiveIntensity = 0.6;
    });

    // cabinet
    io.b8.forEach((on, i) => glow(b8Leds[i], on, 2));
    io.di.forEach((on, i) => glow(diLeds[i], on, 2));
    io.e8.forEach((on, i) => glow(e8Leds[i], on, 2));
    glow(greenLamp, pl.pump.running, 2);
    glow(redLamp, io.b8[6] && Math.floor(performance.now() / 400) % 2 === 0, 2.5);
    estop.position.z = FZ + (pl.estop ? 0.04 : 0.1);
    key.rotation.z = pl.auto_mode ? -0.6 : 0.6;
    contactorMat.color.set(pl.pump.contactor ? '#a5d6a7' : '#eceff1');
    handSwitches.pump.rotation.x = pl.manual.pump ? -0.6 : 0.6;
    pl.manual.zones.forEach((on, i) => { handSwitches[`zone.${i + 1}`].rotation.x = on ? -0.6 : 0.6; });
    pl.manual.pairs.forEach((on, k) => { handSwitches[`pair.${k + 1}`].rotation.x = on ? -0.6 : 0.6; });
  }

  // ---------- render loop ----------
  let last = performance.now();
  function resize() {
    const w = container.clientWidth, h = container.clientHeight;
    renderer.setSize(w, h); labelRenderer.setSize(w, h);
    camera.aspect = w / h; camera.updateProjectionMatrix();
  }
  new ResizeObserver(resize).observe(container); resize();
  renderer.setAnimationLoop(() => {
    const now = performance.now(), dt = Math.min((now - last) / 1000, 0.1); last = now;
    rotor.rotation.x += anim.speed * 28 * dt;
    needle.rotation.z += (-anim.needle - needle.rotation.z) * Math.min(1, dt * 6);
    for (const f of flows) {
      const on = f.speed > 0;
      for (const m of f.mats) { m.userData.mesh.visible = on; if (on) m.map.offset.y -= f.speed * dt * 2.5; }
    }
    controls.update();
    renderer.render(scene, camera);
    labelRenderer.render(scene, camera);
  });

  return { update, attachLabel, anchors };
}

// Physical outlets: snapshot.greenhouses, else the configured count, else 5.
export function zoneCount(s) { return Math.min(5, s.greenhouses || s.fw?.config?.greenhouses?.length || 5); }
function shown(o) { for (; o; o = o.parent) if (!o.visible) return false; return true; }

// 0 bar at -135°, 10 bar at +135° (clockwise from top).
function gaugeAngle(bar) { return ((-135 + (bar / 10) * 270) * Math.PI) / 180; }
function sensorOK(ma) { return ma >= 3.6 && ma <= 21; }
