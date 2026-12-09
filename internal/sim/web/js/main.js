// Entry: picks the transport (real hub or ?mock=1), keeps state, wires scene,
// annotations and panels. Only the selected device's snapshot drives the 3D view.
import { t, applyI18n } from './i18n.js';
import { createTransport } from './transport.js';
import { createMockTransport } from './mock.js';
import { createScene } from './scene.js';
import { createAnnotations } from './annotations.js';
import { createPanels } from './panels.js';

applyI18n();
const MOCK = new URLSearchParams(location.search).has('mock');
const LOG_MAX = 200;
const state = { devices: [], snaps: {}, mqtt: {}, logs: {}, selected: location.hash.slice(1) || localStorage.getItem('ferti.sel') || '' };

const toasts = document.getElementById('toasts');
function toast(text, ok = true) {
  const el = document.createElement('div'); el.className = `toast ${ok ? 'ok' : 'bad'}`; el.textContent = text;
  toasts.appendChild(el); setTimeout(() => el.remove(), 3500);
}

const ctx = {
  snap: () => state.snaps[state.selected],
  async post(action, body) {
    if (!state.selected) return { ok: false };
    const r = await transport.post(`/api/devices/${encodeURIComponent(state.selected)}/${action}`, body);
    toast(`${action}: ${r.ok ? t('ok') : t('failed')}${r.reason ? ' — ' + r.reason : ''}`, !!r.ok);
    return r;
  },
  select(id) {
    state.selected = id; localStorage.setItem('ferti.sel', id); history.replaceState(null, '', `${location.search}#${id}`);
    annotations.close(); panels.renderDevices(state.devices, id);
    const s = state.snaps[id]; if (s) { scene.update(s); annotations.update(s); }
  },
  setDense: (v) => annotations.setDense(v),
};

const viewport = document.getElementById('viewport');
const scene = createScene(viewport, {
  onPick(pick, e) {
    const s = ctx.snap(); if (!s) return;
    if (pick.kind === 'annot') annotations.open(pick.id, e);
    else if (pick.kind === 'estop') ctx.post('fault', { name: 'estop', on: !s.plant.estop });
    else if (pick.kind === 'mode') ctx.post('fault', { name: 'mode.manual', on: s.plant.auto_mode });
    else if (pick.kind === 'reset') ctx.post('reset', {});
    else if (pick.kind === 'switch') {
      const [kind, n] = pick.name.split('.');
      if (s.plant.auto_mode) {
        // Auto: the switch acts as a local HMI request through the firmware interlocks (hub `relay`).
        const [board, ch] = kind === 'pump' ? ['b8', 6] : kind === 'zone' ? ['b8', +n] : ['e8', +n];
        ctx.post('relay', { board, channel: ch, on: !s.io[board][ch - 1] });
        return;
      }
      const cur = kind === 'pump' ? s.plant.manual.pump : s.plant.manual[kind + 's'][n - 1];
      ctx.post('switch', { name: pick.name, on: !cur });
    }
  },
});
const annotations = createAnnotations(scene, viewport, ctx);
const panels = createPanels(ctx);

const wsEl = document.getElementById('ws-status');
function onStatus(st) {
  wsEl.textContent = MOCK ? t('mock') : t({ connecting: 'wsConnecting', connected: 'wsConnected', lost: 'wsLost' }[st]);
  wsEl.className = `ws-${st}`;
  if (st === 'connected') { state.mqtt = {}; state.logs = {}; } // the hub resends stored logs on connect
}
function push(map, id, entry) { const a = (map[id] ||= []); a.push(entry); if (a.length > LOG_MAX) a.shift(); }

function onMessage(m) {
  switch (m.type) {
    case 'devices':
      state.devices = m.data || [];
      if (!state.devices.some((d) => d.id === state.selected) && state.devices.length) {
        ctx.select((state.devices.find((d) => d.is_hub) || state.devices[0]).id);
      } else panels.renderDevices(state.devices, state.selected);
      break;
    case 'snapshot':
      state.snaps[m.device_id] = m.data;
      if (m.device_id === state.selected) { scene.update(m.data); annotations.update(m.data); }
      break;
    case 'mqtt': push(state.mqtt, m.device_id, m.data); break;
    case 'log': push(state.logs, m.device_id, m.data); break;
  }
}

panels.renderDevices([], state.selected);
const transport = (MOCK ? createMockTransport : createTransport)({ onMessage, onStatus });
setInterval(() => panels.refresh(state), 200);
