// Sidebar + job bar + side panels + MQTT log. Static markup is built once;
// refresh(state) only updates text/classes (called ~5×/s for the selected device).
import { t } from './i18n.js';
import { zoneCount } from './scene.js';

const $ = (s, r = document) => r.querySelector(s);
const esc = (s) => String(s ?? '').replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
const STEPS = ['PRECHECK', 'OPEN_ZONE', 'PUMP_START', 'PRE_WATER', 'DOSING', 'FLUSH', 'PUMP_STOP', 'CLOSE_ZONE'];
const SCENARIOS = ['overpressure', 'pressure_open_wire', 'tank_empty', 'filter_clog', 'net_loss', 'power_loss', 'contactor_stuck', 'thermal_trip', 'estop', 'ec_high', 'rs485_e8_lost'];
const ago = (ts) => (ts ? t('ago', { s: ((Date.now() - Date.parse(ts)) / 1000).toFixed(1) }) : t('never'));
const hhmmss = (ts) => (ts ? new Date(ts).toLocaleTimeString('vi-VN', { hour12: false }) + '.' + String(new Date(ts).getMilliseconds()).padStart(3, '0') : '');

const pairTxt = (n) => (n === 0 ? t('water') : `${t('pair')} ${n}`); // 0 = plain water

export function createPanels(ctx) {
  // ---------- device list ----------
  const list = $('#device-list');
  function renderDevices(devices, selected) {
    if (!devices.length) { list.innerHTML = `<li class="muted">${t('noDevices')}</li>`; return; }
    list.innerHTML = devices.map((d) => `
      <li data-id="${esc(d.id)}" class="${d.id === selected ? 'sel' : ''}">
        <div class="row1"><span class="dot mqtt-${esc(d.mqtt)}" title="${esc(t('mqtt.' + d.mqtt))}"></span><b>${esc(d.id)}</b>${d.is_hub ? `<span class="badge hub">${t('hub')}</span>` : ''}</div>
        <div class="row2"><span class="chip claim-${esc(d.claim_state)}">${esc(t('claim.' + (d.claim_state || '')))}</span>
          <span class="chip st-${esc(d.state)}">${esc(t('state.' + (d.state || '')))}</span><span class="muted">${esc(t('mode.' + (d.mode || '')))}</span></div>
        <div class="row3">${esc(t('mqtt.' + d.mqtt))}${d.fault ? ` · <span class="bad">${esc(d.fault)}</span>` : ''}</div>
      </li>`).join('');
  }
  list.addEventListener('click', (e) => { const li = e.target.closest('li[data-id]'); if (li) ctx.select(li.dataset.id); });

  // ---------- job bar ----------
  const jobbar = $('#jobbar');
  jobbar.innerHTML = `<div class="jb-top"><b id="jb-dev"></b><span id="jb-mode" class="chip"></span><span id="jb-state" class="chip"></span>
      <span id="jb-claim" class="chip"></span><span id="jb-fault" class="fault-banner" hidden></span><button id="jb-reset" class="btn danger" hidden>${t('resetBtn')}</button>
      <label class="dense-tgl"><input type="checkbox" id="dense"> ${t('labelsCompact')}</label></div>
    <div class="steps">${STEPS.map((s) => `<span class="step" data-s="${s}">${t('state.' + s)}</span>`).join('')}<span class="step fault" data-s="FAULT">${t('state.FAULT')}</span></div>
    <div id="jb-job" class="muted"></div>`;
  $('#jb-reset').onclick = () => ctx.post('reset', {});
  $('#dense').onchange = (e) => ctx.setDense(!e.target.checked);

  // ---------- HUD over the 3D view: big state + step progress, scenario banner ----------
  const vp = $('#viewport');
  const hud = document.createElement('div'); hud.id = 'hud';
  hud.innerHTML = '<div class="hud-state"></div><div class="hud-sub"></div><div class="hud-bar"><i></i></div>';
  const banner = document.createElement('div'); banner.id = 'scbanner'; banner.hidden = true;
  vp.append(hud, banner);

  // ---------- connection ----------
  const conn = $('#conn');
  const connRows = [['mqttState', 'mqtt'], ['broker', 'broker'], ['claimState', 'claim'], ['lastSeq', 'seq'], ['bufferLen', 'buf'], ['lastTx', 'tx'], ['lastRx', 'rx'], ['pingRtt', 'rtt'], ['netDownUntil', 'nd']];
  conn.innerHTML = connRows.map(([k, id]) => `<dt>${t(k)}</dt><dd id="c-${id}"></dd>`).join('');
  const spark = $('#buf-spark'), bufHist = {};

  // ---------- compare ----------
  const cmp = $('#compare');

  // ---------- global faults ----------
  const gf = $('#gfaults');
  gf.innerHTML = `
    <div class="gf-row" data-f="net.down"><span>${t('netDown')}</span><input type="number" value="60" min="1"> ${t('seconds')} <button class="tgl"></button></div>
    <div class="gf-row" data-f="power.loss"><span>${t('powerLoss')}</span><input type="number" value="3" min="1"> ${t('seconds')} <button class="tgl"></button></div>
    <div class="gf-row" data-f="rs485.e8"><span>${t('rs485E8')}</span><button class="tgl"></button></div>
    <div class="gf-row" data-f="rs485.probe"><span>${t('rs485Probe')}</span><button class="tgl"></button></div>
    <div class="gf-row" data-f="estop"><span>${t('estop')}</span><button class="tgl" data-on="${t('release')}" data-off="${t('press')}"></button></div>
    <div class="gf-row" data-f="mode.manual"><span>${t('modeSwitch')}</span><button class="tgl" data-on="${t('toAuto')}" data-off="${t('toManual')}"></button></div>
    <div class="gf-row" data-f="fw.hang"><span>${t('fwHang')}</span><input type="number" value="3" min="1"> ${t('seconds')} <button class="tgl"></button></div>
    <div class="gf-row"><button class="btn" id="gf-reset">${t('resetBtn')}</button></div>`;
  gf.querySelectorAll('.gf-row[data-f]').forEach((row) => {
    row.querySelector('.tgl').onclick = () => {
      const name = row.dataset.f, on = !ctx.snap()?.faults?.[name], inp = row.querySelector('input');
      ctx.post('fault', { name, on, params: inp ? { seconds: Number(inp.value) } : undefined });
    };
  });
  $('#gf-reset').onclick = () => ctx.post('reset', {});

  // ---------- scenarios ----------
  const sc = $('#scenarios');
  sc.innerHTML = SCENARIOS.map((n) => `<button class="btn sc" data-n="${n}">${t('sc.' + n)}</button>`).join('') + `<button class="btn ghost" data-n="clear">${t('clearAll')}</button>`;
  sc.onclick = (e) => { const b = e.target.closest('button[data-n]'); if (b) ctx.post('scenario', { name: b.dataset.n }); };
  const narr = $('#narration');

  // ---------- run now via server ----------
  const rn = $('#runnow');
  rn.innerHTML = `<label>${t('greenhouse')} <select id="rn-gh"></select></label>
    <label>${t('recipeId')} <input id="rn-recipe" type="number" min="1"></label><button class="btn primary" id="rn-send">${t('send')}</button>
    <pre id="rn-res" class="muted"></pre>`;
  let ghKey = '';
  $('#rn-send').onclick = async () => {
    const r = await ctx.post('run-now-server', { greenhouse_no: Number($('#rn-gh').value), recipe_id: Number($('#rn-recipe').value) || undefined });
    $('#rn-res').textContent = JSON.stringify(r, null, 1);
  };

  // ---------- MQTT log ----------
  const logBody = $('#ml-body'), logFilter = $('#ml-filter'), logView = $('#ml-json');
  logFilter.innerHTML = ['', 'status', 'telemetry', 'event', 'cmd', 'cmd/ack'].map((s) => `<option value="${s}">${s || t('allTopics')}</option>`).join('');
  let logRows = [], logKey = '';
  logFilter.onchange = () => { logKey = ''; };
  logBody.addEventListener('click', (e) => {
    const tr = e.target.closest('tr[data-i]'); if (!tr) return;
    logView.textContent = JSON.stringify(logRows[tr.dataset.i]?.payload, null, 2);
    logBody.querySelectorAll('tr.sel').forEach((x) => x.classList.remove('sel')); tr.classList.add('sel');
  });

  function refresh(state) {
    const s = state.snaps[state.selected];
    const setText = (sel, v) => { const el = typeof sel === 'string' ? $(sel) : sel; if (el.textContent !== String(v)) el.textContent = v; };
    if (!s) { setText('#jb-dev', state.selected || '—'); return; }
    const fw = s.fw;
    // job bar
    setText('#jb-dev', s.device_id + (s.is_hub ? ` · ${t('hub')}` : ''));
    setText('#jb-mode', t('mode.' + fw.mode)); setText('#jb-state', t('state.' + fw.state));
    $('#jb-state').className = `chip st-${fw.state}`;
    setText('#jb-claim', t('claim.' + (fw.claim_state || ''))); $('#jb-claim').className = `chip claim-${fw.claim_state}`;
    const fb = $('#jb-fault');
    fb.hidden = !fw.fault; $('#jb-reset').hidden = !fw.fault;
    if (fw.fault) setText(fb, `${t('fault')}: ${fw.fault.code}${fw.fault.message && fw.fault.message !== fw.fault.code ? ' — ' + fw.fault.message : ''}`);
    const cur = fw.job?.step || fw.state, idx = STEPS.indexOf(cur);
    jobbar.querySelectorAll('.step').forEach((el) => {
      const i = STEPS.indexOf(el.dataset.s);
      el.classList.toggle('cur', el.dataset.s === cur || (el.dataset.s === 'FAULT' && fw.state === 'FAULT'));
      el.classList.toggle('done', idx >= 0 && i >= 0 && i < idx);
    });
    const j = fw.job;
    if (j) {
      const ghName = fw.config?.greenhouses?.find((g) => g.no === j.greenhouse)?.name || t('greenhouseN', { n: j.greenhouse });
      const th = fw.config?.thresholds || {};
      const target = { PRE_WATER: j.pre_s, DOSING: j.dose_s, FLUSH: j.flush_s, OPEN_ZONE: th.t_valve_s ?? 3 }[j.step];
      const el = ((Date.parse(s.ts) - Date.parse(j.step_started_at)) / 1000).toFixed(0);
      setText('#jb-job', `${t('job')} ${j.job_id} · ${ghName} · ${pairTxt(j.dosing_pair)} · ${t('step')} ${t('state.' + j.step)}: ${el}${target ? '/' + target : ''} s`);
    } else setText('#jb-job', t('noJob') + (fw.warnings?.length ? ` · ${t('warnings')}: ${fw.warnings.join(', ')}` : ''));

    // HUD
    const hs = hud.querySelector('.hud-state'), sub = hud.querySelector('.hud-sub'), bar = hud.querySelector('.hud-bar i');
    const off = s.conn.mqtt === 'power_off';
    setText(hs, off ? t('mqtt.power_off').toUpperCase() : fw.state === 'FAULT' ? `${t('state.FAULT')}: ${fw.fault?.code || ''}` : t('state.' + (fw.state || '')).toUpperCase());
    hs.className = `hud-state st-${off ? 'FAULT' : fw.state}`;
    let subTxt = `${t('mode.' + (fw.mode || ''))}${fw.warnings?.length ? ' · ⚠ ' + fw.warnings.join(', ') : ''}`, frac = 0;
    if (j) {
      const th = fw.config?.thresholds || {};
      const target = { PRE_WATER: j.pre_s, DOSING: j.dose_s, FLUSH: j.flush_s, OPEN_ZONE: th.t_valve_s ?? 3, PUMP_START: th.t_rise_s ?? 10, PUMP_STOP: th.t_stop_s ?? 10 }[j.step];
      const el = Math.max(0, (Date.parse(s.ts) - Date.parse(j.step_started_at)) / 1000);
      const ghName = fw.config?.greenhouses?.find((g) => g.no === j.greenhouse)?.name || t('greenhouseN', { n: j.greenhouse });
      subTxt = `${ghName} · ${pairTxt(j.dosing_pair)} · ${el.toFixed(0)}${target ? ' / ' + target : ''} s`;
      frac = target ? Math.min(1, el / target) : 0;
    }
    setText(sub, subTxt);
    bar.style.width = `${(frac * 100).toFixed(1)}%`;
    const sc = s.scenario;
    banner.hidden = !sc;
    if (sc) setText(banner, `▶ ${t('sc.' + sc.name)} · ${t('step')} ${sc.step}/${sc.steps}${sc.done ? ' ✓' : ''} — ${sc.narration || ''}`);

    // connection
    const c = s.conn;
    setText('#c-mqtt', t('mqtt.' + c.mqtt)); $('#c-mqtt').className = `mqtt-${c.mqtt}`;
    setText('#c-broker', c.broker || '—'); setText('#c-claim', t('claim.' + (c.claim_state || '')));
    setText('#c-seq', c.last_seq ?? '—'); setText('#c-buf', c.buffer_len ?? 0); $('#c-buf').className = c.buffer_len ? 'warn big' : 'big';
    setText('#c-tx', ago(c.last_tx)); setText('#c-rx', ago(c.last_rx));
    setText('#c-rtt', c.ping_rtt_ms != null ? `${c.ping_rtt_ms} ms` : '—');
    setText('#c-nd', c.net_down_until ? `${hhmmss(c.net_down_until)} (${Math.max(0, (Date.parse(c.net_down_until) - Date.now()) / 1000).toFixed(0)} s)` : '—');
    drawSpark(s.device_id, c.buffer_len || 0);

    // compare
    const cp = s.compare;
    const ck = cp ? JSON.stringify([cp.ok, cp.lag_ms, cp.fields, cp.error, cp.checked_at]) : '';
    if (cmp.dataset.k !== ck) {
      cmp.dataset.k = ck;
      cmp.innerHTML = !cp ? `<div class="muted">${t('compareNone')}</div>` : `
        <div class="cmp-head ${cp.ok ? 'okbg' : 'badbg'}">${cp.ok ? t('compareOk') : t('compareBad')} · ${t('lag')} ${cp.lag_ms} ms</div>
        ${cp.error ? `<div class="bad">${esc(cp.error)}</div>` : ''}
        <table class="cmp"><tr><th>${t('field')}</th><th>${t('device')}</th><th>${t('server')}</th><th></th></tr>
        ${(cp.fields || []).map((f) => `<tr class="${f.match ? '' : 'mis'}"><td>${esc(f.name)}</td><td>${esc(fmtVal(f.device))}</td><td>${esc(fmtVal(f.server))}</td><td>${f.match ? '✓' : '✗'}</td></tr>`).join('')}</table>
        <div class="muted small">${t('checkedAt')} ${hhmmss(cp.checked_at)}</div>`;
    }

    // global faults
    gf.querySelectorAll('.gf-row[data-f]').forEach((row) => {
      const on = !!s.faults?.[row.dataset.f], b = row.querySelector('.tgl');
      const txt = on ? (b.dataset.on || t('on')) : (b.dataset.off || t('off')); // state, or an explicit verb for e-stop/mode
      if (b.textContent !== txt) b.textContent = txt;
      b.classList.toggle('on', on);
    });

    // scenario + narration
    const sn = s.scenario;
    const logs = (state.logs[s.device_id] || []).slice(-12);
    const nk = JSON.stringify([sn, logs.length, logs.at(-1)?.ts]);
    if (narr.dataset.k !== nk) {
      narr.dataset.k = nk;
      narr.innerHTML = (sn ? `<div class="sc-cur"><b>${esc(t('sc.' + sn.name))}</b> · ${t('step')} ${sn.step}/${sn.steps}${sn.done ? ' ✓' : ''}<br>${esc(sn.narration)}</div>` : '') +
        `<div class="sec-t">${t('narration')}</div><ul class="loglist">${logs.reverse().map((l) => `<li class="lv-${esc(l.level)} src-${esc(l.source)}"><span class="muted">${hhmmss(l.ts)}</span> ${esc(l.msg)}</li>`).join('')}</ul>`;
    }

    // run-now greenhouse options
    const nz = zoneCount(s);
    const ghs = Array.from({ length: nz }, (_, i) => fw.config?.greenhouses?.find((g) => g.no === i + 1) || { no: i + 1, name: t('greenhouseN', { n: i + 1 }), enabled: !fw.config });
    const gk = JSON.stringify(ghs);
    if (gk !== ghKey) { ghKey = gk; $('#rn-gh').innerHTML = ghs.map((g) => `<option value="${g.no}" ${g.enabled ? '' : 'disabled'}>${g.no}. ${esc(g.name)}</option>`).join(''); }

    // MQTT log (newest first)
    const all = state.mqtt[s.device_id] || [], f = logFilter.value;
    const key = `${s.device_id}|${f}|${all.length}|${all.at(-1)?.ts}|${all.at(-1)?.seq}`;
    if (key !== logKey) {
      logKey = key;
      logRows = (f ? all.filter((e) => e.topic.endsWith('/' + f) && !(f === 'cmd' && e.topic.endsWith('/cmd/ack'))) : all).slice().reverse();
      $('#ml-count').textContent = `${logRows.length}/200`;
      logBody.innerHTML = logRows.map((e, i) => `<tr data-i="${i}" class="dir-${esc(e.dir)}${e.replayed ? ' replayed' : ''}"><td>${hhmmss(e.ts)}</td><td>${esc(e.dir)}</td>
        <td>${esc(e.topic.split('/').slice(2).join('/'))}</td><td>${e.seq || ''}</td><td>${e.size} B</td></tr>`).join('');
    }
  }

  function drawSpark(id, v) {
    const h = (bufHist[id] ||= []);
    const nowS = Math.floor(Date.now() / 500);
    if (h.at(-1)?.[0] !== nowS) { h.push([nowS, v]); if (h.length > 120) h.shift(); }
    const g = spark.getContext('2d'), W = (spark.width = spark.clientWidth || 240), H = (spark.height = 36);
    g.clearRect(0, 0, W, H);
    const max = Math.max(1, ...h.map((x) => x[1]));
    g.strokeStyle = '#ef6c00'; g.lineWidth = 1.5; g.beginPath();
    h.forEach(([, y], i) => { const px = (i / 119) * W, py = H - 2 - (y / max) * (H - 4); i ? g.lineTo(px, py) : g.moveTo(px, py); });
    g.stroke();
  }

  return { renderDevices, refresh };
}

function fmtVal(v) {
  if (v == null) return '—';
  return typeof v === 'number' ? (Number.isInteger(v) ? v : v.toFixed(2)) : v;
}
