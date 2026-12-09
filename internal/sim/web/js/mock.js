// Mock hub (?mock=1): an in-page fake that speaks the same messages as the real
// hub (docs/hub-protocol.md) so the UI can be built and demoed without Go.
// shortcut: physics and firmware here are rough look-alikes, not the real plant/fw; only for UI dev.

const STEP_SECS = { PRECHECK: 1, OPEN_ZONE: 3, PRE_WATER: 5, DOSING: 18, FLUSH: 6, CLOSE_ZONE: 1 };
const COLORS = ['#2e7d32', '#1565c0', '#6a1b9a', '#ef6c00', '#00838f', '#ad1457', '#558b2f', '#4527a0', '#c62828', '#f9a825'];
const now = () => new Date();
const iso = (d = now()) => {
  const p = (n, w = 2) => String(n).padStart(w, '0');
  const tz = -d.getTimezoneOffset(), s = tz >= 0 ? '+' : '-', a = Math.abs(tz);
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}${s}${p(Math.floor(a / 60))}:${p(a % 60)}`;
};
const approach = (v, target, tau, dt) => v + (target - v) * (1 - Math.exp(-dt / tau));
const rnd = (a) => (Math.random() * 2 - 1) * a;
const bits = (arr) => arr.map((b) => (b ? '1' : '0')).join('');

function makeDevice(id, isHub, assigned, ghCount) {
  const names = ['A1', 'A2', 'A3', 'A4', 'A5'];
  return {
    id, isHub, ghCount, claim: assigned ? 'assigned' : 'pending',
    config: assigned ? {
      config_version: 1,
      greenhouses: names.slice(0, ghCount).map((n, i) => ({ no: i + 1, name: `Nhà ${n}`, enabled: true })),
      dosing_pairs: [1, 2, 3, 4, 5].map((no) => ({ no, name: `Cặp ${no}`, enabled: true })),
      thresholds: { p_trip_bar: 4, t_trip_ms: 400, p_min_bar: 1, t_rise_s: 10, t_low_s: 5, t_valve_s: 3, t_relief_s: 5, t_ec_s: 15, t_ec_rise_s: 30 },
      telemetry: { running_ms: 2000, idle_ms: 60000 },
    } : null,
    mode: 'auto', state: 'IDLE', fault: null, warnings: [], job: null, stepT: 0, idleT: 2 + Math.random() * 4, jobNo: 0,
    p: 0, p2: 0, flow: 0, speed: 0, ec: 0.3, ph: 7.0, temp: 27, pswOpen: false, overT: 0, reliefT: 0,
    tanks: COLORS.map((c, i) => ({ no: i + 1, level_l: 60 + Math.random() * 40, capacity_l: 100, color: c, ec_coef: 8 + i, ph_coef: -1.5 + (i % 3) * 0.4, low: false })),
    lineFlow: Array(10).fill(0), lineAir: Array(10).fill(false),
    b8: Array(8).fill(false), e8: Array(8).fill(false), aux: false,
    manual: { pump: false, zones: Array(5).fill(false), pairs: Array(5).fill(false) },
    overrides: {}, faults: {}, clog: 0,
    seq: 1000 + Math.floor(Math.random() * 9000), buffer: 0, mqtt: 'connected', lastTx: null, lastRx: null,
    powerOffUntil: 0, netDownUntil: 0, hangUntil: 0, pingRtt: 12, lastTel: 0, lastIO: '', lastStatusKey: '',
    scenario: null, cv: assigned ? 1 : 0, sv: assigned ? 3 : 0, bootReason: 'power_on',
    serverTel: null, serverRecv: 0,
  };
}

export function createMockTransport({ onMessage, onStatus }) {
  const devs = [makeDevice('sim-001', true, true, 5), makeDevice('sim-002', false, true, 4), makeDevice('sim-003', false, false, 5)];
  const byId = Object.fromEntries(devs.map((d) => [d.id, d]));
  const mqttLogs = {}, logs = {};
  devs.forEach((d) => { mqttLogs[d.id] = []; logs[d.id] = []; });
  const emit = (msg) => onMessage(msg);

  function log(d, msg, source = 'device', level = 'info') {
    const e = { ts: iso(), level, source, msg };
    logs[d.id].push(e); if (logs[d.id].length > 200) logs[d.id].shift();
    emit({ type: 'log', device_id: d.id, data: e });
  }
  function mq(d, dir, suffix, payload, extra = {}) {
    const body = JSON.stringify(payload);
    const e = { ts: iso(), dir, topic: `ferti/${d.id}/${suffix}`, seq: payload.seq || 0, size: body.length, payload, ...extra };
    mqttLogs[d.id].push(e); if (mqttLogs[d.id].length > 200) mqttLogs[d.id].shift();
    emit({ type: 'mqtt', device_id: d.id, data: e });
    if (dir === 'tx') d.lastTx = iso(); else if (dir === 'rx') d.lastRx = iso();
  }
  // Device → broker: sent live, or buffered while the network is down.
  function send(d, suffix, payload) {
    payload.seq = ++d.seq;
    if (d.mqtt !== 'connected') { d.buffer++; mq(d, 'buf', suffix, { ...payload, replayed: true }); return; }
    mq(d, 'tx', suffix, payload);
    if (suffix === 'telemetry') { d.serverTel = payload; d.serverRecv = Date.now(); }
  }
  const telemetry = (d) => ({
    ts: iso(), mode: d.mode, state: d.state, job_id: d.job?.job_id,
    pressure_bar: reading(d, 'pressure'), pressure2_bar: reading(d, 'pressure2'),
    ec: d.faults['rs485.probe'] ? null : +probe(d, 'ec').toFixed(2), ph: d.faults['rs485.probe'] ? null : +probe(d, 'ph').toFixed(2),
    water_temp_c: d.faults['rs485.probe'] ? null : +probe(d, 'water_temp').toFixed(1),
    b8_relays: bits(d.b8), e8_relays: bits(d.e8), di: bits(di(d)), ai_ma: aiMA(d), rs485: { e8: !d.faults['rs485.e8'], probe: !d.faults['rs485.probe'] },
  });
  const status = (d) => ({ ts: iso(), online: true, fw_version: '0.1.0', model: 'B8+E8v3-sim', mode: d.mode, state: d.state, job_id: d.job?.job_id, claim_state: d.claim, fault: d.fault || undefined, config_version: d.cv, schedule_version: d.sv, buffer_len: d.buffer });

  function maOf(d, which) {
    const name = which === 'pressure' ? 'pressure' : 'pressure2';
    if (d.faults[`${name}.open_wire`]) return 0;
    if (d.faults[`${name}.short`]) return 22;
    let bar = d.overrides[name] ?? (which === 'pressure' ? d.p : d.p2);
    bar += Number(d.faults[`${name}.offset`]?.params?.value || 0);
    return 4 + Math.max(0, Math.min(10, bar)) * 1.6;
  }
  const aiMA = (d) => [0, 0, +maOf(d, 'pressure').toFixed(2), +maOf(d, 'pressure2').toFixed(2)];
  function reading(d, which) { const ma = maOf(d, which); return ma < 3.6 || ma > 21 ? null : +(((ma - 4) / 1.6)).toFixed(2); }
  function probe(d, pt) {
    const base = pt === 'ec' ? d.ec : pt === 'ph' ? d.ph : d.temp;
    return (d.overrides[pt] ?? base) + Number(d.faults[`${pt}.offset`]?.params?.value || 0);
  }
  const di = (d) => [d.aux, !!d.faults['pump.thermal_trip'], !!d.faults.estop, d.mode === 'auto', d.pswOpen, d.tanks[0].low, d.tanks[1].low, false];
  const zoneOpen = (d, i) => (d.faults[`zone.${i + 1}.stuck_closed`] ? false : d.faults[`zone.${i + 1}.stuck_open`] ? true : d.b8[i]);
  const pairOpen = (d, k) => (d.faults[`pair.${k + 1}.stuck_closed`] ? false : d.faults[`pair.${k + 1}.stuck_open`] ? true : d.e8[k]);

  function setState(d, s, extra) {
    const prev = d.state; d.state = s; d.stepT = 0;
    if (d.job) send(d, 'event', { ts: iso(), type: 'job_step', job_id: d.job.job_id, data: { step: s, prev, greenhouse: d.job.greenhouse, dosing_pair: d.job.dosing_pair, ...extra } });
  }
  function enterFault(d, code) {
    if (d.state === 'FAULT') return;
    const jobId = d.job?.job_id;
    d.fault = { code, message: code, since: iso(), job_id: jobId };
    setState(d, 'FAULT');
    send(d, 'event', { ts: iso(), type: 'alarm_raised', job_id: jobId, data: { code, severity: 'critical', latched: true } });
    if (d.job) send(d, 'event', { ts: iso(), type: 'job_done', job_id: jobId, data: { result: 'failed', fault_code: code, ended_at: iso() } });
    d.b8[5] = false; d.e8.fill(false); d.b8[6] = true; d.reliefT = 5;
    log(d, `FAULT: ${code}`, 'fw', 'error');
  }
  function finishJob(d, result) {
    send(d, 'event', { ts: iso(), type: 'job_done', job_id: d.job.job_id, data: { result, ended_at: iso() } });
    d.job = null; d.state = 'IDLE'; d.idleT = 6; d.jobNo++;
  }
  function startJob(d) {
    const gh = (d.jobNo % d.ghCount) + 1, pair = (d.jobNo % 5) + 1;
    const n = now();
    d.job = { job_id: `j-mock-${d.id}-${d.jobNo}`, greenhouse: gh, dosing_pair: pair, pre_s: STEP_SECS.PRE_WATER, dose_s: STEP_SECS.DOSING, flush_s: STEP_SECS.FLUSH, started_at: iso(n), step: 'PRECHECK' };
    setState(d, 'PRECHECK');
  }

  function fwTick(d, dt) {
    if (d.mode === 'manual') {
      d.manual.zones.forEach((on, i) => (d.b8[i] = on)); d.b8[5] = d.manual.pump; d.manual.pairs.forEach((on, i) => (d.e8[i] = on));
      return;
    }
    // safety inputs → FAULT immediately (DI2, DI3, DI5)
    if (d.faults['pump.thermal_trip']) enterFault(d, 'thermal');
    if (d.faults.estop) enterFault(d, 'estop');
    if (d.pswOpen) enterFault(d, 'pressure_switch');
    if (d.state === 'FAULT') {
      if (d.reliefT > 0 && (d.reliefT -= dt) <= 0) d.b8.fill(false, 0, 5);
      d.b8[6] = true; d.job = null; return;
    }
    const pRead = reading(d, 'pressure');
    const running = ['PUMP_START', 'PRE_WATER', 'DOSING', 'FLUSH'].includes(d.state);
    if (running && pRead === null) return enterFault(d, 'pressure_sensor_fault');
    if (running && pRead > 4) { d.overT += dt; if (d.overT >= 0.4) return enterFault(d, 'overpressure'); } else d.overT = 0;
    d.stepT += dt;
    const j = d.job;
    switch (d.state) {
      case 'IDLE':
        d.b8.fill(false, 0, 6); d.e8.fill(false);
        if (d.claim === 'assigned' && (d.idleT -= dt) <= 0) startJob(d);
        break;
      case 'PRECHECK': if (d.stepT >= STEP_SECS.PRECHECK) { d.b8[j.greenhouse - 1] = true; setState(d, 'OPEN_ZONE'); } break;
      case 'OPEN_ZONE': if (d.stepT >= STEP_SECS.OPEN_ZONE) { d.b8[5] = true; setState(d, 'PUMP_START'); } break;
      case 'PUMP_START':
        if (d.aux && pRead >= 1) setState(d, 'PRE_WATER');
        else if (d.stepT >= 10) enterFault(d, 'no_pressure_rise');
        break;
      case 'PRE_WATER': if (d.stepT >= j.pre_s) { d.e8[j.dosing_pair - 1] = true; setState(d, 'DOSING'); } break;
      case 'DOSING':
        if (d.faults['rs485.e8']) { if (!d.warnings.includes('rs485_e8_lost')) { d.warnings.push('rs485_e8_lost'); send(d, 'event', { ts: iso(), type: 'alarm_raised', job_id: j.job_id, data: { code: 'rs485_e8_lost', severity: 'high', latched: false } }); } d.e8.fill(false); setState(d, 'FLUSH'); break; }
        if (d.stepT >= j.dose_s) { d.e8.fill(false); setState(d, 'FLUSH'); }
        break;
      case 'FLUSH': if (d.stepT >= j.flush_s) { d.b8[5] = false; setState(d, 'PUMP_STOP'); } break;
      case 'PUMP_STOP': if (pRead < 0.3 || d.stepT >= 10) setState(d, 'CLOSE_ZONE'); break;
      case 'CLOSE_ZONE': if (d.stepT >= STEP_SECS.CLOSE_ZONE) { d.b8.fill(false, 0, 5); finishJob(d, 'done'); } break;
    }
    if (j && d.job) d.job.step = d.state;
  }

  function plantTick(d, dt) {
    const anyZone = [0, 1, 2, 3, 4].some((i) => zoneOpen(d, i));
    const chain = !d.faults.estop && !d.pswOpen && !d.faults['pump.thermal_trip'];
    const coil = d.b8[5] && chain && d.mode !== 'off';
    const contactor = d.faults['pump.contactor_stuck_closed'] ? true : d.faults['pump.contactor_stuck_open'] ? false : coil;
    d.aux = contactor; d.coil = coil; d.contactor = contactor;
    d.speed = approach(d.speed, contactor ? (d.faults['pump.weak'] ? 0.5 : 1) : 0, 0.35, dt);
    const clog = Number(d.faults['filter.clog']?.params?.pct || 0) / 100;
    d.clog = clog;
    d.flow = anyZone ? 40 * d.speed * (1 - clog * 0.5) : 0;
    const pTarget = d.speed > 0.05 ? (anyZone ? 2.5 * d.speed * (1 - clog * 0.7) : 6.0 * d.speed) : (anyZone ? 0 : d.p);
    d.p = Math.max(0, approach(d.p, pTarget, anyZone || d.speed > 0.05 ? 0.8 : 99, dt) + (d.speed > 0.1 ? rnd(0.01) : 0));
    d.p2 = Math.max(0, d.p * (1 - clog * 0.5) - (d.flow > 1 ? 0.15 : 0));
    if (d.p >= 4.5) d.pswOpen = true; else if (d.p < 3.5) d.pswOpen = false;
    let ecAdd = 0, phAdd = 0;
    for (let i = 0; i < 10; i++) {
      const k = Math.floor(i / 2), tank = d.tanks[i];
      const sp = d.overrides[`flowmeter.${i + 1}`] ?? 3;
      const empty = d.faults[`tank.${i + 1}.empty`] || tank.level_l <= 0.5;
      let f = pairOpen(d, k) && d.flow >= 20 && !empty ? sp * Math.min(1, d.p / 2) : 0;
      d.lineFlow[i] = approach(d.lineFlow[i], f, 0.4, dt);
      d.lineAir[i] = pairOpen(d, k) && d.flow >= 20 && !!empty;
      if (d.overrides[`tank.${i + 1}`] !== undefined) tank.level_l = d.overrides[`tank.${i + 1}`];
      else if (d.faults[`tank.${i + 1}.empty`]) tank.level_l = 0;
      else tank.level_l = Math.max(0, tank.level_l - (d.lineFlow[i] / 60) * dt);
      tank.low = tank.level_l < 10;
      if (d.flow > 1) { ecAdd += (d.lineFlow[i] / d.flow) * tank.ec_coef; phAdd += (d.lineFlow[i] / d.flow) * tank.ph_coef; }
    }
    d.ec = approach(d.ec, 0.3 + ecAdd, 3, dt);
    d.ph = approach(d.ph, 7.0 + phAdd, 3, dt);
    d.temp = 27 + Math.sin(Date.now() / 20000) * 0.4;
  }

  function netTick(d) {
    const t = Date.now();
    if (d.powerOffUntil) {
      if (t < d.powerOffUntil) { d.mqtt = 'power_off'; return; }
      d.powerOffUntil = 0; delete d.faults['power.loss'];
      const interrupted = d.job?.job_id;
      d.b8.fill(false); d.e8.fill(false); d.state = 'IDLE'; d.job = null; d.fault = null; d.idleT = 8;
      d.bootReason = interrupted ? 'power_loss' : 'power_on'; d.mqtt = 'connected';
      send(d, 'status', status(d));
      send(d, 'event', { ts: iso(), type: 'boot', data: { reason: d.bootReason, fw_version: '0.1.0', interrupted_job_id: interrupted } });
      if (interrupted) send(d, 'event', { ts: iso(), type: 'job_done', job_id: interrupted, data: { result: 'interrupted', ended_at: iso() } });
      log(d, `Khởi động lại sau mất điện (${d.bootReason}), mọi relay OFF`, 'device', 'warn');
    }
    if (d.netDownUntil) {
      if (t < d.netDownUntil) { d.mqtt = 'net_fault'; return; }
      d.netDownUntil = 0; delete d.faults['net.down']; d.mqtt = 'connected'; send(d, 'status', status(d));
      log(d, `Có mạng lại, gửi bù ${d.buffer} bản tin`, 'device');
    }
    if (d.mqtt === 'connected' && d.buffer > 0) {
      const n = Math.min(d.buffer, 3);
      for (let i = 0; i < n; i++) mq(d, 'tx', 'telemetry', { seq: d.seq - d.buffer + 1, replayed: true }, { replayed: true }), d.buffer--;
      if (d.buffer === 0) send(d, 'event', { ts: iso(), type: 'buffer_replayed', data: { count: n } });
    }
  }

  function snapshot(d) {
    const t = Date.now();
    const pairs = [0, 1, 2, 3, 4].map((k) => ({ cmd: d.e8[k], open: pairOpen(d, k), stuck: d.faults[`pair.${k + 1}.stuck_closed`] ? 'closed' : d.faults[`pair.${k + 1}.stuck_open`] ? 'open' : '' }));
    const zones = [0, 1, 2, 3, 4].map((i) => ({ cmd: d.b8[i], open: zoneOpen(d, i), stuck: d.faults[`zone.${i + 1}.stuck_closed`] ? 'closed' : d.faults[`zone.${i + 1}.stuck_open`] ? 'open' : '' }));
    const tel = telemetry(d);
    const srv = d.serverTel;
    const lag = srv ? Math.max(40, t - d.serverRecv - 2000 > 0 && d.mqtt !== 'connected' ? t - d.serverRecv : 60 + Math.random() * 60) : 0;
    const fields = [
      ['state', tel.state, srv?.state], ['mode', tel.mode, srv?.mode], ['pressure_bar', tel.pressure_bar, srv?.pressure_bar, 0.05],
      ['ec', tel.ec, srv?.ec, 0.05], ['ph', tel.ph, srv?.ph, 0.05], ['b8_relays', tel.b8_relays, srv?.b8_relays],
      ['e8_relays', tel.e8_relays, srv?.e8_relays], ['di', tel.di, srv?.di], ['config_version', d.cv, d.cv], ['schedule_version', d.sv, d.sv],
    ].map(([name, dv, sv, db]) => ({ name, device: dv, server: sv ?? null, match: db ? dv !== null && sv != null && Math.abs(dv - sv) <= db : dv === sv }));
    return {
      device_id: d.id, ts: iso(), is_hub: d.isHub,
      conn: { mqtt: d.mqtt, broker: 'tcp://localhost:1883', claim_state: d.claim, last_seq: d.seq, buffer_len: d.buffer, last_tx: d.lastTx, last_rx: d.lastRx, ping_rtt_ms: d.pingRtt, net_down_until: d.netDownUntil ? iso(new Date(d.netDownUntil)) : undefined },
      fw: {
        mode: d.mode, state: d.state, claim_state: d.claim, fault: d.fault || undefined,
        job: d.job ? { ...d.job, step: d.state, step_started_at: iso(new Date(t - d.stepT * 1000)) } : undefined,
        config_version: d.cv, schedule_version: d.sv, config: d.config || undefined, schedule: [], warnings: d.warnings, boot_reason: d.bootReason, seq: d.seq,
      },
      io: { b8: [...d.b8], e8: [...d.e8], di: di(d), ai_ma: aiMA(d), rs485: { e8: !d.faults['rs485.e8'], probe: !d.faults['rs485.probe'] } },
      plant: {
        pump: { coil: !!d.coil, contactor: !!d.contactor, aux: d.aux, running: d.speed > 0.05, speed_frac: d.speed, thermal_tripped: !!d.faults['pump.thermal_trip'], safety_chain_ok: !d.faults.estop && !d.pswOpen && !d.faults['pump.thermal_trip'] },
        main_flow_lpm: d.flow, pressure_bar: d.p, pressure2_bar: d.p2, pressure_switch_open: d.pswOpen, ec: d.ec, ph: d.ph, water_temp_c: d.temp,
        filter_clog: d.clog, estop: !!d.faults.estop, auto_mode: d.mode === 'auto', zones, pairs,
        lines: d.lineFlow.map((f, i) => ({ no: i + 1, pair: Math.floor(i / 2) + 1, chemical: (i % 2) + 1, setpoint_lpm: d.overrides[`flowmeter.${i + 1}`] ?? 3, flow_lpm: f, valve_open: pairs[Math.floor(i / 2)].open, air: d.lineAir[i] })),
        tanks: d.tanks.map((x) => ({ ...x })), manual: { pump: d.manual.pump, zones: [...d.manual.zones], pairs: [...d.manual.pairs] },
      },
      overrides: { ...d.overrides }, faults: { ...d.faults },
      scenario: d.scenario || undefined,
      compare: srv ? { ok: fields.every((f) => f.match) && lag < 2000, lag_ms: Math.round(lag), fields, checked_at: iso() } : undefined,
    };
  }

  function telemetryPolicy(d) {
    const io = bits(d.b8) + bits(d.e8) + bits(di(d));
    const running = d.job != null;
    const gap = running ? 2000 : 10000; // shortcut: mock idles at 10 s instead of 60 s so the log stays lively
    const statusKey = [d.mode, d.state, d.claim, d.fault?.code, d.cv, d.sv].join('|');
    if (statusKey !== d.lastStatusKey && d.mqtt !== 'power_off') { d.lastStatusKey = statusKey; send(d, 'status', status(d)); }
    if (d.mqtt === 'power_off') return;
    const tel = telemetry(d), last = d.lastSent || {};
    const moved = ['pressure_bar', 'ec', 'ph'].some((k) => (tel[k] == null) !== (last[k] == null) || Math.abs((tel[k] ?? 0) - (last[k] ?? 0)) > 0.05);
    if (io !== d.lastIO || moved || Date.now() - d.lastTel >= gap) {
      if (Date.now() - d.lastTel < 200) return; // max 5 msg/s
      d.lastIO = io; d.lastTel = Date.now(); d.lastSent = tel; send(d, 'telemetry', tel);
    }
  }

  const DT = 0.1;
  let tickNo = 0;
  const timer = setInterval(() => {
    tickNo++;
    for (const d of devs) {
      netTick(d);
      const powered = d.mqtt !== 'power_off';
      if (!powered) { d.b8.fill(false); d.e8.fill(false); }
      d.mode = d.faults['mode.manual'] ? 'manual' : 'auto';
      if (powered && Date.now() >= d.hangUntil) {
        if (d.hangUntil) { d.hangUntil = 0; delete d.faults['fw.hang']; d.b8.fill(false); d.e8.fill(false); d.job = null; d.state = 'IDLE'; d.bootReason = 'watchdog'; log(d, 'Watchdog khởi động lại logic, relay OFF', 'fw', 'warn'); }
        fwTick(d, DT);
      }
      plantTick(d, DT);
      telemetryPolicy(d);
      emit({ type: 'snapshot', device_id: d.id, data: snapshot(d) });
      if (tickNo % 150 === 0 && d.mqtt === 'connected') { // a ping from the server every 15 s
        const cmd = { cmd_id: `c-${Math.floor(Math.random() * 1e5)}`, type: 'ping' };
        mq(d, 'rx', 'cmd', cmd); send(d, 'cmd/ack', { cmd_id: cmd.cmd_id, ok: true, device_ts: iso() });
        d.pingRtt = 8 + Math.round(Math.random() * 20);
      }
    }
    if (tickNo % 10 === 0) emit({ type: 'devices', data: summaries() });
  }, DT * 1000);

  const summaries = () => devs.map((d) => ({ id: d.id, is_hub: d.isHub, mqtt: d.mqtt, claim_state: d.claim, state: d.state, mode: d.mode, fault: d.fault?.code, last_seen: iso() }));

  function setFault(d, name, on, params) {
    if (on) d.faults[name] = { name, params: params || undefined, since: iso() }; else delete d.faults[name];
    if (name === 'net.down') d.netDownUntil = on ? Date.now() + Number(params?.seconds || 60) * 1000 : Date.now();
    if (name === 'power.loss' && on) { d.powerOffUntil = Date.now() + Number(params?.seconds || 3) * 1000; log(d, 'Mất điện!', 'device', 'error'); }
    if (name === 'fw.hang' && on) d.hangUntil = Date.now() + Number(params?.seconds || 3) * 1000;
    return { ok: true };
  }

  function runScenario(d, name) {
    if (name === 'clear') { d.faults = {}; d.overrides = {}; d.scenario = null; d.netDownUntil = 0; log(d, 'Đã xóa mọi lỗi và ghi đè', 'scenario'); return { ok: true }; }
    const gh = d.job?.greenhouse || 1, pair = d.job?.dosing_pair || 1;
    // Each step: [narration, action?, waitUntil?]. A step waits for waitUntil() before narrating.
    const plans = {
      overpressure: [['Chờ job đang bơm…'], [`Van nhà ${gh} kẹt đóng → áp tăng`, () => setFault(d, `zone.${gh}.stuck_closed`, true), () => d.speed > 0.5], ['Áp > 4 bar trong 400 ms → firmware cắt bơm']],
      pressure_open_wire: [['Đứt dây cảm biến áp (0 mA)', () => setFault(d, 'pressure.open_wire', true)]],
      tank_empty: [[`Bồn ${2 * pair - 1} cạn → hút khí, EC không tăng`, () => setFault(d, `tank.${2 * pair - 1}.empty`, true)]],
      filter_clog: [['Lọc tắc dần 0 → 90 %', () => { let p = 0; const iv = setInterval(() => { p += 10; setFault(d, 'filter.clog', true, { pct: p }); if (p >= 90) clearInterval(iv); }, 1500); }]],
      net_loss: [['Mất mạng 60 s, bản tin ghi vào thẻ SD', () => setFault(d, 'net.down', true, { seconds: 60 })]],
      power_loss: [['Mất điện 3 s giữa job', () => setFault(d, 'power.loss', true, { seconds: 3 })]],
      contactor_stuck: [['Contactor kẹt mở → DI1 lệch lệnh R6', () => setFault(d, 'pump.contactor_stuck_open', true)]],
      thermal_trip: [['Rơ-le nhiệt nhảy (DI2)', () => setFault(d, 'pump.thermal_trip', true)]],
      estop: [['Nhấn dừng khẩn (DI3)', () => setFault(d, 'estop', true)]],
      ec_high: [[`Bồn ${2 * pair - 1} quá đặc → EC vượt ngưỡng`, () => { d.tanks[2 * pair - 2].ec_coef *= 5; }]],
      rs485_e8_lost: [['Mất RS485 tới E8 khi đang châm', () => setFault(d, 'rs485.e8', true)]],
    };
    const steps = plans[name];
    if (!steps) return { ok: false, reason: 'unknown scenario' };
    d.scenario = { name, step: 0, steps: steps.length, narration: '', started_at: iso(), done: false };
    let i = 0;
    const next = () => {
      if (i >= steps.length) { d.scenario.done = true; return; }
      const [text, act, until] = steps[i];
      if (until && !until()) { setTimeout(next, 300); return; }
      d.scenario.step = i + 1; d.scenario.narration = text;
      log(d, `[${name}] ${i + 1}/${steps.length}: ${text}`, 'scenario');
      act?.();
      i++; setTimeout(next, 1500);
    };
    next();
    return { ok: true };
  }

  function handle(method, path, body) {
    if (path === '/api/devices') return summaries();
    const m = path.match(/^\/api\/devices\/([^/]+)\/([a-z-]+)/);
    const d = m && byId[m[1]];
    if (!d) return { ok: false, reason: 'not found' };
    switch (m[2]) {
      case 'state': return snapshot(d);
      case 'mqtt-log': return mqttLogs[d.id];
      case 'override':
        if (body.value === null || body.value === undefined) delete d.overrides[body.point]; else d.overrides[body.point] = Number(body.value);
        return { ok: true };
      case 'fault': return setFault(d, body.name, body.on, body.params);
      case 'scenario': return runScenario(d, body.name);
      case 'switch': {
        if (d.mode !== 'manual') return { ok: false, reason: 'not_manual_mode' };
        const [kind, n] = body.name.split('.');
        if (kind === 'pump') d.manual.pump = body.on; else d.manual[kind + 's'][n - 1] = body.on;
        return { ok: true };
      }
      case 'relay': {
        if (body.board === 'b8' && body.channel <= 5 && !body.on && d.b8[5]) return { ok: false, reason: 'pump_running' };
        return { ok: false, reason: 'interlock' };
      }
      case 'reset':
        if (d.state !== 'FAULT') return { ok: false, reason: 'no_fault' };
        if (d.faults.estop || d.faults['pump.thermal_trip'] || d.pswOpen) return { ok: false, reason: 'safety_input_active' };
        send(d, 'event', { ts: iso(), type: 'alarm_cleared', data: { code: d.fault.code } });
        d.fault = null; d.state = 'IDLE'; d.b8[6] = false; d.idleT = 5; d.warnings = [];
        return { ok: true };
      case 'run-now-server':
        if (d.job) return { ok: false, reason: 'busy', data: { ack: { ok: false, reason: 'busy' } } };
        if (d.claim !== 'assigned') return { ok: false, reason: 'not_assigned' };
        mq(d, 'rx', 'cmd', { cmd_id: 'c-mock', type: 'run_now', job: { greenhouse: body.greenhouse_no } });
        d.jobNo = (body.greenhouse_no || 1) - 1; d.idleT = 0;
        return { ok: true, data: { ack: { ok: true, rtt_ms: 25 } } };
    }
    return { ok: false, reason: 'unknown endpoint' };
  }

  setTimeout(() => {
    onStatus('connected');
    emit({ type: 'devices', data: summaries() });
    devs.forEach((d) => log(d, 'Thiết bị giả lập khởi động', 'device'));
  }, 50);
  return {
    post: async (path, body) => handle('POST', path, body ?? {}),
    get: async (path) => handle('GET', path),
    close: () => clearInterval(timer),
  };
}
