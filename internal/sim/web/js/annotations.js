// Annotations: one label per measurement/actuator (value + unit + status
// color) with a leader line; click opens a popover for override + faults.
import { t } from './i18n.js';
import { zoneCount } from './scene.js';

const fmt = (v, d = 2) => (v == null || Number.isNaN(Number(v)) ? '—' : Number(v).toFixed(d));
const maToBar = (ma) => (ma < 3.6 || ma > 21 ? null : (ma - 4) / 1.6);
const offset = (s, name) => Number(s.faults?.[name]?.params?.value || 0);
// Controller-measured value from fw.readings (null = sensor faulted). undefined = readings not
// filled by this firmware build yet (all null), so the caller derives the value itself.
function measured(s, key) {
  const r = s.fw?.readings;
  return r && Object.values(r).some((v) => v != null) ? r[key] : undefined;
}

function definitions() {
  const d = [];
  const sensor = (id, ai) => d.push({
    id, title: t(`pt.${id}`), prio: 5,
    override: { point: id, min: 0, max: 10, step: 0.05, unit: 'bar' },
    faults: [{ name: `${id}.open_wire`, label: t('f.open_wire') }, { name: `${id}.short`, label: t('f.short') },
      { name: `${id}.offset`, label: t('f.offset'), param: 'value', def: 0.5, unit: 'bar' }],
    render(s) {
      const ma = s.io.ai_ma[ai], m = measured(s, id === 'pressure' ? 'pressure_bar' : 'pressure2_bar');
      const bar = m !== undefined ? m : maToBar(ma), trip = s.fw.config?.thresholds?.p_trip_bar ?? 4;
      if (bar == null) return { v: `${t('state.FAULT')} · ${fmt(ma, 1)} mA`, c: 'bad' };
      return { v: `${fmt(bar)} bar · ${fmt(ma, 1)} mA`, c: bar > trip ? 'bad' : bar >= 0.3 ? 'ok' : 'off' };
    },
  });
  sensor('pressure', 2);
  sensor('pressure2', 3);
  const probe = (id, unit, dec, max, step, range) => d.push({
    id, title: t(`pt.${id}`), prio: 5,
    override: { point: id, min: 0, max, step, unit },
    faults: id === 'water_temp' ? [] : [{ name: `${id}.offset`, label: t('f.offset'), param: 'value', def: id === 'ec' ? 0.5 : 0.5, unit }],
    render(s) {
      const m = measured(s, id === 'water_temp' ? 'water_temp_c' : id);
      if (m === null || (m === undefined && !s.io.rs485.probe)) return { v: t('rs485Probe'), c: 'bad' };
      const v = m ?? (s.overrides?.[id] ?? s.plant[id === 'water_temp' ? 'water_temp_c' : id]) + offset(s, `${id}.offset`);
      const [lo, hi] = range(s);
      return { v: `${fmt(v, dec)} ${unit}`, c: lo != null && (v < lo || v > hi) ? 'warn' : 'ok' };
    },
  });
  probe('ec', 'mS/cm', 2, 5, 0.05, (s) => [s.fw.job?.ec_min, s.fw.job?.ec_max ?? Infinity]);
  probe('ph', '', 2, 14, 0.05, (s) => [s.fw.job?.ph_min, s.fw.job?.ph_max ?? Infinity]);
  probe('water_temp', '°C', 1, 50, 0.1, () => [null]);
  for (let i = 1; i <= 10; i++) {
    d.push({
      id: `flowmeter.${i}`, group: 'dense', prio: 1, title: t('pt.flowmeter', { n: i }), short: `Q${i}`,
      override: { point: `flowmeter.${i}`, min: 0, max: 11, step: 0.1, unit: 'L/ph', label: 'setpoint' },
      faults: [],
      render(s) {
        const ln = s.plant.lines[i - 1];
        return { v: `${fmt(ln.flow_lpm, 1)} L/ph${ln.air ? ` ${t('air')}` : ''}`, c: ln.air ? 'warn' : ln.flow_lpm > 0.05 ? 'ok' : 'off' };
      },
    });
    d.push({
      id: `tank.${i}`, group: 'dense', prio: 1, title: t('pt.tank', { n: i }), short: `B${i}`,
      override: { point: `tank.${i}`, min: 0, max: 100, step: 1, unit: 'L' },
      faults: [{ name: `tank.${i}.empty`, label: t('f.empty') }],
      render(s) {
        const tk = s.plant.tanks[i - 1];
        return { v: `${fmt(tk.level_l, 0)} L`, c: tk.level_l <= 0.5 ? 'bad' : tk.low ? 'warn' : 'ok', swatch: tk.color };
      },
    });
  }
  const valve = (kind, n, get) => d.push({
    id: `${kind}.${n}`, prio: 3, title: t(`pt.${kind}`, { n }), short: kind === 'pair' ? `C${n}` : undefined,
    faults: [{ name: `${kind}.${n}.stuck_closed`, label: t('f.stuck_closed') }, { name: `${kind}.${n}.stuck_open`, label: t('f.stuck_open') }],
    render(s) {
      const v = get(s);
      const txt = (v.open ? t('open') : t('closed')) + (v.cmd !== v.open ? ` (≠ ${v.cmd ? t('open') : t('closed')})` : '');
      return { v: txt, c: v.stuck ? 'bad' : v.open ? 'ok' : 'off' };
    },
  });
  for (let n = 1; n <= 5; n++) valve('zone', n, (s) => s.plant.zones[n - 1]);
  for (let n = 1; n <= 5; n++) valve('pair', n, (s) => s.plant.pairs[n - 1]);
  d.push({
    id: 'pump', prio: 4, title: t('pt.pump'),
    faults: [{ name: 'pump.weak', label: t('f.weak') }, { name: 'pump.thermal_trip', label: t('f.thermal_trip') }],
    render(s) {
      const p = s.plant.pump;
      if (p.thermal_tripped) return { v: t('f.thermal_trip'), c: 'bad' };
      return { v: p.running ? `${t('running')} · ${fmt(s.plant.main_flow_lpm, 0)} L/ph` : t('stopped'), c: p.running ? 'ok' : 'off' };
    },
  });
  d.push({
    id: 'contactor', prio: 4, title: t('pt.contactor'),
    faults: [{ name: 'pump.contactor_stuck_closed', label: t('f.contactor_stuck_closed') }, { name: 'pump.contactor_stuck_open', label: t('f.contactor_stuck_open') }],
    render(s) {
      const p = s.plant.pump, b = (x) => (x ? 1 : 0);
      const odd = p.coil !== p.contactor || p.contactor !== p.aux; // contacts or aux disagree with the coil
      return { v: `${p.contactor ? t('closed') : t('open')} · ${t('aux')} ${b(p.aux)}${odd ? ` · ${t('coil')} ${b(p.coil)}` : ''}`, c: odd ? 'bad' : p.contactor ? 'ok' : 'off' };
    },
  });
  d.push({
    id: 'pswitch', prio: 4, title: t('pt.pswitch'), faults: [],
    render: (s) => ({ v: s.plant.pressure_switch_open ? t('tripped') : t('normal'), c: s.plant.pressure_switch_open ? 'bad' : 'ok' }),
  });
  d.push({
    id: 'filter', prio: 4, title: t('pt.filter'),
    faults: [{ name: 'filter.clog', label: t('f.clog'), param: 'pct', def: 50, unit: '%' }],
    render: (s) => ({ v: `${fmt(s.plant.filter_clog * 100, 0)} %`, c: s.plant.filter_clog > 0.5 ? 'warn' : 'ok' }),
  });
  return d;
}

export function createAnnotations(scene, container, ctx) {
  const defs = definitions();
  const byId = {};
  for (const def of defs) {
    const el = document.createElement('div');
    el.className = 'annot off';
    el.innerHTML = '<span class="sw"></span><span class="t"></span><span class="v">—</span>';
    el.querySelector('.t').textContent = def.short || def.title;
    el.title = def.title;
    el.addEventListener('click', (e) => { e.stopPropagation(); open(def.id, e); });
    const handle = scene.attachLabel(def.id, el);
    byId[def.id] = { def, el, handle, last: '', shown: true, rank: def.prio };
  }

  // ---------- popover ----------
  const pop = document.createElement('div'); pop.className = 'popover'; pop.hidden = true; container.appendChild(pop);
  let openId = null, snap = null;
  document.addEventListener('pointerdown', (e) => { if (!pop.hidden && !pop.contains(e.target) && !e.target.closest('.annot')) close(); });
  function close() { pop.hidden = true; openId = null; }

  function open(id, e) {
    const a = byId[id]; if (!a || !snap) return;
    openId = id;
    const { def } = a;
    const ov = def.override, cur = snap.overrides?.[ov?.point];
    let html = `<div class="pop-h"><b>${def.title}</b><button class="x" aria-label="${t('close')}">×</button></div><div class="pop-v"></div>`;
    if (ov) {
      const val = cur ?? ov.min + (ov.max - ov.min) / 4;
      html += `<div class="pop-sec"><label><input type="radio" name="m" value="sim" ${cur === undefined ? 'checked' : ''}> ${t('simulate')}</label>
        <label><input type="radio" name="m" value="ovr" ${cur !== undefined ? 'checked' : ''}> ${t('override')}</label>
        <div class="ovr-row"><input type="range" min="${ov.min}" max="${ov.max}" step="${ov.step}" value="${val}">
        <input type="number" min="${ov.min}" max="${ov.max}" step="${ov.step}" value="${val}"> <span>${ov.unit}</span></div></div>`;
    }
    html += `<div class="pop-sec"><div class="sec-t">${t('faults')}</div>`;
    if (!def.faults.length) html += `<div class="muted">${t('noFaults')}</div>`;
    for (const f of def.faults) {
      html += `<div class="fault-row" data-name="${f.name}"><span>${f.label}</span>`;
      if (f.param) html += `<input type="number" step="any" value="${snap.faults?.[f.name]?.params?.[f.param] ?? f.def}"> <span>${f.unit}</span>`;
      html += '<button class="tgl"></button></div>';
    }
    html += '</div>';
    pop.innerHTML = html;
    pop.hidden = false;
    const r = container.getBoundingClientRect();
    pop.style.left = `${Math.max(8, Math.min(e.clientX - r.left + 10, r.width - 290))}px`;
    pop.style.top = `${Math.max(8, Math.min(e.clientY - r.top + 10, r.height - pop.offsetHeight - 8))}px`;
    pop.querySelector('.x').onclick = close;

    if (ov) {
      const range = pop.querySelector('input[type=range]'), num = pop.querySelector('.ovr-row input[type=number]');
      const radios = pop.querySelectorAll('input[name=m]');
      let timer = null;
      const send = (v) => ctx.post('override', { point: ov.point, value: v });
      // Throttled while dragging so the server chart follows the slider live.
      const sendSoon = () => { if (timer) return; timer = setTimeout(() => { timer = null; send(Number(range.value)); }, 120); };
      const asOverride = () => { radios[1].checked = true; };
      range.oninput = () => { num.value = range.value; asOverride(); sendSoon(); };
      num.onchange = () => { range.value = num.value; asOverride(); send(Number(num.value)); };
      radios[0].onchange = () => send(null);
      radios[1].onchange = () => send(Number(range.value));
    }
    pop.querySelectorAll('.fault-row').forEach((row) => {
      const f = def.faults.find((x) => x.name === row.dataset.name);
      row.querySelector('.tgl').onclick = () => {
        const on = !snap.faults?.[f.name];
        const params = f.param ? { [f.param]: Number(row.querySelector('input').value) } : undefined;
        ctx.post('fault', { name: f.name, on, params });
      };
      if (f.param) row.querySelector('input').onchange = (ev) => { // changing the value of an active fault re-applies it
        if (snap.faults?.[f.name]) ctx.post('fault', { name: f.name, on: true, params: { [f.param]: Number(ev.target.value) } });
      };
    });
    refreshPopover();
  }

  function refreshPopover() {
    if (!openId || pop.hidden) return;
    const a = byId[openId];
    pop.querySelector('.pop-v').textContent = a.el.querySelector('.v').textContent;
    pop.querySelectorAll('.fault-row').forEach((row) => {
      const on = !!snap.faults?.[row.dataset.name];
      const b = row.querySelector('.tgl'); b.textContent = on ? t('on') : t('off'); b.classList.toggle('on', on);
    });
  }

  function update(s) {
    snap = s;
    const n = zoneCount(s);
    for (let i = 1; i <= 5; i++) setShown(byId[`zone.${i}`], i <= n);
    for (const id in byId) {
      const a = byId[id], r = a.def.render(s);
      // Faulty/overridden/open labels win collisions; active ones beat idle ones.
      a.rank = a.def.prio + (r.c === 'bad' || id === openId ? 10 : 0) + (r.c === 'ok' && a.def.prio < 4 ? 0.5 : 0);
      const ovr = a.def.override && s.overrides?.[a.def.override.point] !== undefined;
      const hasFault = a.def.faults.some((f) => s.faults?.[f.name]);
      if (ovr || hasFault) a.rank += 10;
      const key = `${r.v}|${r.c}|${ovr}|${hasFault}|${r.swatch}`;
      if (key === a.last) continue;
      a.last = key;
      const changed = a.lastC !== undefined && a.lastC !== r.c; // status flip (e.g. valve opened) → brief pulse
      a.lastC = r.c;
      a.el.className = `annot ${r.c}${ovr ? ' ovr' : ''}${hasFault ? ' flt' : ''}${changed ? ' chg' : ''}`;
      if (changed) { clearTimeout(a.chgT); a.chgT = setTimeout(() => a.el.classList.remove('chg'), 1500); }
      a.el.querySelector('.v').textContent = r.v;
      const sw = a.el.querySelector('.sw'); sw.style.background = r.swatch || ''; sw.style.display = r.swatch ? '' : 'none';
    }
    refreshPopover();
  }

  let dense = true;
  function setShown(a, v) { a.shown = v && (dense || a.def.group !== 'dense'); a.handle.setVisible(a.shown); }
  function setDense(visible) { dense = visible; for (const id in byId) if (byId[id].def.group === 'dense') setShown(byId[id], true); }

  // Screen-space declutter: place labels by rank, hide any that would overlap one already placed.
  function declutter() {
    const placed = [];
    const list = Object.values(byId).filter((a) => a.shown).sort((x, y) => y.rank - x.rank);
    for (const a of list) {
      const r = a.el.getBoundingClientRect();
      if (!r.width) continue; // behind the camera / off-frustum
      const hit = placed.some((q) => r.left < q.right - 2 && r.right > q.left + 2 && r.top < q.bottom - 1 && r.bottom > q.top + 1);
      a.el.style.visibility = hit ? 'hidden' : '';
      a.handle.line.visible = !hit;
      if (!hit) placed.push(r);
    }
  }
  setInterval(declutter, 200);
  return { update, open, close, setDense };
}
