import { useTranslation } from 'react-i18next'
import type { Cluster, Telemetry } from '../api/types'
import { num } from '../format'

const ON = '#059669', OFF = '#cbd5e1', WARN = '#d97706', BAD = '#dc2626', INK = '#0f172a', MUTED = '#64748b'
// Pipe looks: casing, inside, moving streak.
const WATER = { casing: '#2563eb', inner: '#93c5fd', streak: '#eff6ff' }
const DOSE = { casing: '#059669', inner: '#6ee7b7', streak: '#ecfdf5' }
const DRY = { casing: '#cbd5e1', inner: '#f1f5f9', streak: '' }

const bits = (s?: string) => Array.from({ length: 8 }, (_, i) => s?.[i] === '1')
const clamp = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v))

const CSS = `
text{font:11px system-ui,sans-serif;fill:#334155}
.v{font:600 12px ui-monospace,monospace}
.flow{stroke-dasharray:5 11;animation:flow .9s linear infinite}
@keyframes flow{to{stroke-dashoffset:-16}}
.spin{animation:spin .8s linear infinite;transform-box:fill-box;transform-origin:center}
@keyframes spin{to{transform:rotate(360deg)}}
.drop{animation:drop 1.2s ease-in infinite}
@keyframes drop{0%{transform:translateY(0);opacity:0}20%{opacity:1}100%{transform:translateY(12px);opacity:0}}
@media (prefers-reduced-motion:reduce){.flow,.spin,.drop{animation:none}}
`

/**
 * 2D schematic of one rig, colored from the device's real relay/DI bits and readings:
 * source → pump → P1 → disc filter → P2 → EC/pH probe → venturi (5 dosing pairs) → 5 zone valves → greenhouses.
 * Water streaks run along a pipe only while the pump's aux contact (DI1) says it is running.
 */
export function RigDiagram({ tel, cluster }: { tel: Telemetry | null; cluster: Cluster }) {
  const { t } = useTranslation()
  const b8 = bits(tel?.b8_relays), e8 = bits(tel?.e8_relays), di = bits(tel?.di)
  const th = cluster.config?.thresholds
  const pumpCmd = b8[5], pumpFb = di[0], flowing = pumpFb
  const pumpColor = pumpCmd && pumpFb ? ON : pumpCmd !== pumpFb ? WARN : OFF
  const dosing = flowing && e8.slice(0, 5).some(Boolean)
  const pColor = (v: number | null | undefined) =>
    v == null ? BAD : th && v > th.p_trip_bar ? BAD : flowing && th && v < th.p_min_bar ? WARN : INK
  const ghName = (n: number) => cluster.greenhouses.find((g) => g.no === n)?.name ?? `Nhà ${n}`
  const ghEnabled = (n: number) => cluster.greenhouses.find((g) => g.no === n)?.enabled ?? true
  const pairName = (n: number) => cluster.config?.dosing_pairs?.find((p) => p.no === n)?.name
  // DI6/DI7 are tank-low floats; config.floats says which tank (1..10) each one watches.
  const floats = cluster.config?.floats ?? {}
  const tankLow = (tank: number) => (floats.DI6 === tank && di[5]) || (floats.DI7 === tank && di[6])
  const safety: [boolean, string][] = [[di[2], t('io.di3')], [di[1], t('io.di2')], [di[4], t('io.di5')]]
  const MAIN = 165, MANIFOLD = 530, DOSE_Y = 222
  const zoneY = (i: number) => 60 + i * 52
  const pairX = (i: number) => 160 + i * 66

  return (
    <div className="overflow-x-auto">{/* phones scroll sideways instead of shrinking the labels */}
    <svg viewBox="0 0 780 345" className="h-auto w-full min-w-[640px]" role="img" aria-label={t('rig.title')}>
      <title>{t('rig.title')}</title>
      <style>{CSS}</style>

      {/* safety inputs + alarm lamp + mode */}
      <g>
        <circle cx={18} cy={19} r={9} fill={b8[6] ? BAD : OFF} stroke="#fff" strokeWidth={2} />
        {b8[6] && <circle cx={18} cy={19} r={13} fill="none" stroke={BAD} strokeOpacity={0.35} strokeWidth={3} />}
        <text x={34} y={23}>{t('io.alarm')}</text>
        {safety.map(([on, label], i) => (
          <g key={label} transform={`translate(${110 + i * 108},8)`}>
            <rect width={100} height={22} rx={11} fill={on ? BAD : '#f1f5f9'} stroke={on ? BAD : '#e2e8f0'} />
            <text x={50} y={15} textAnchor="middle" style={{ fill: on ? '#fff' : MUTED, fontWeight: on ? 600 : 400 }}>{label}</text>
          </g>
        ))}
        <g transform="translate(440,8)">
          <rect width={64} height={22} rx={11} fill={di[3] ? '#ecfdf5' : '#fffbeb'} stroke={di[3] ? ON : WARN} />
          <text x={32} y={15} textAnchor="middle" style={{ fill: di[3] ? ON : WARN, fontWeight: 600 }}>{t(di[3] ? 'mode.auto' : 'mode.manual')}</text>
        </g>
      </g>

      {/* dosing suction: tanks → manifold → venturi (drawn in flow direction) */}
      <Pipe d={`M${pairX(0)},${DOSE_Y} H425`} look={dosing ? DOSE : DRY} w={4} />
      <Pipe d={`M425,${DOSE_Y} V${MAIN + 8}`} look={dosing ? DOSE : DRY} w={4} />
      {[0, 1, 2, 3, 4].map((i) => {
        const x = pairX(i), on = e8[i], low = [tankLow(2 * i + 1), tankLow(2 * i + 2)]
        const name = pairName(i + 1)
        return (
          <g key={i}>
            <Pipe d={`M${x},${DOSE_Y + 22} V${DOSE_Y}`} look={on && flowing ? DOSE : DRY} w={4} />
            <g transform={`translate(${x - 25},${DOSE_Y + 22})`}>
              <Tank x={0} on={on} low={low[0]} />
              <Tank x={28} on={on} low={low[1]} />
            </g>
            <text x={x} y={DOSE_Y + 80} textAnchor="middle" style={{ fontWeight: 600, fill: on ? ON : INK }}>{t('rig.pairShort', { n: i + 1 })}</text>
            {name && name !== t('rig.pairShort', { n: i + 1 }) && (
              <text x={x} y={DOSE_Y + 93} textAnchor="middle" style={{ fill: MUTED }}>{name.slice(0, 10)}</text>
            )}
          </g>
        )
      })}

      {/* main line */}
      <Pipe d={`M20,${MAIN} H${MANIFOLD}`} look={flowing ? WATER : DRY} w={8} />
      <text x={14} y={MAIN - 14}>{t('rig.source')}</text>

      {/* pump */}
      <g transform={`translate(108,${MAIN})`}>
        <circle r={25} fill="#fff" stroke={pumpColor} strokeWidth={5} />
        <circle r={18} fill={pumpFb ? '#eff6ff' : '#f8fafc'} />
        <g className={pumpFb ? 'spin' : ''}>
          {[0, 90, 180, 270].map((a) => (
            <path key={a} d="M0,0 C4,-6 4,-12 0,-16 C-2,-11 -3,-5 0,0 Z" fill={pumpColor === OFF ? '#94a3b8' : pumpColor} transform={`rotate(${a})`} />
          ))}
          <circle r={3.5} fill={INK} />
        </g>
        <text y={44} textAnchor="middle" style={{ fontWeight: 600 }}>{t('rig.pump')}</text>
      </g>

      <Gauge x={172} y={MAIN} label="P1" value={tel?.pressure_bar} color={pColor(tel?.pressure_bar)} />

      {/* disc filter */}
      <g transform={`translate(214,${MAIN - 24})`}>
        <rect x={4} y={-6} width={32} height={8} rx={3} fill="#e2e8f0" stroke={MUTED} strokeWidth={1.5} />
        <rect width={40} height={48} rx={8} fill="#f8fafc" stroke={MUTED} strokeWidth={2} />
        {[10, 16, 22, 28, 34, 40].map((y) => <line key={y} x1={8} x2={32} y1={y} y2={y} stroke="#94a3b8" strokeWidth={2} strokeLinecap="round" />)}
        <text x={20} y={66} textAnchor="middle">{t('rig.filter')}</text>
      </g>

      <Gauge x={294} y={MAIN} label="P2" value={tel?.pressure2_bar} color={pColor(tel?.pressure2_bar)} />

      {/* EC / pH probe */}
      <g transform={`translate(322,${MAIN - 62})`}>
        <rect width={78} height={40} rx={8} fill="#fff" stroke={tel?.rs485.probe === false ? BAD : MUTED} strokeWidth={2} />
        <text x={8} y={16} className="v">EC {num(tel?.ec)}</text>
        <text x={8} y={32} className="v">pH {num(tel?.ph)}</text>
        <line x1={39} y1={40} x2={39} y2={58} stroke={MUTED} strokeWidth={3} />
        <circle cx={39} cy={60} r={3} fill={MUTED} />
      </g>

      {/* venturi injector */}
      <g transform={`translate(425,${MAIN})`}>
        <path d="M-18,-11 L-3,-4 L3,-4 L18,-11 L18,11 L3,4 L-3,4 L-18,11 Z" fill={dosing ? '#ecfdf5' : '#fff'} stroke={dosing ? ON : MUTED} strokeWidth={2} strokeLinejoin="round" />
        <text y={-18} textAnchor="middle">{t('rig.venturi')}</text>
      </g>

      {/* zone manifold: from the main line up and down */}
      <Pipe d={`M${MANIFOLD},${MAIN} V${zoneY(0)}`} look={flowing ? WATER : DRY} w={8} />
      <Pipe d={`M${MANIFOLD},${MAIN} V${zoneY(4)}`} look={flowing ? WATER : DRY} w={8} />
      {[0, 1, 2, 3, 4].map((i) => {
        const y = zoneY(i), on = b8[i], enabled = ghEnabled(i + 1), wet = on && flowing
        return (
          <g key={i} opacity={enabled ? 1 : 0.4}>
            <Pipe d={`M${MANIFOLD},${y} H652`} look={wet ? WATER : DRY} w={6} />
            <g transform={`translate(588,${y})`}>
              <path d="M-13,-10 L13,10 L13,-10 L-13,10 Z" fill={on ? ON : '#fff'} stroke={on ? ON : MUTED} strokeWidth={2} strokeLinejoin="round" />
              <line x1={0} y1={0} x2={0} y2={-14} stroke={on ? ON : MUTED} strokeWidth={2} />
              <rect x={-7} y={-20} width={14} height={7} rx={2} fill={on ? ON : '#fff'} stroke={on ? ON : MUTED} strokeWidth={1.5} />
              <text y={-25} textAnchor="middle" style={{ fontWeight: 600, fill: on ? ON : MUTED }}>R{i + 1}</text>
            </g>
            <Greenhouse x={654} y={y} on={on} wet={wet} />
            <text x={712} y={y + 4} style={{ fontWeight: on ? 700 : 400, fill: on ? ON : INK }}>{ghName(i + 1).slice(0, 10)}</text>
          </g>
        )
      })}

      {/* legend */}
      <g transform="translate(20,330)">
        <Swatch x={0} color={WATER.casing} label={t('rig.legendWater')} />
        <Swatch x={120} color={ON} label={t('rig.legendOn')} />
        <Swatch x={215} color={OFF} label={t('rig.legendOff')} />
        <Swatch x={290} color={BAD} label={t('rig.legendFault')} />
      </g>
    </svg>
    </div>
  )
}

/** A pipe: casing, inside, and while wet a streak moving in the path's direction. */
function Pipe({ d, look, w }: { d: string; look: { casing: string; inner: string; streak: string }; w: number }) {
  const line = { fill: 'none', strokeLinecap: 'round', strokeLinejoin: 'round' } as const
  return (
    <g>
      <path d={d} {...line} stroke={look.casing} strokeWidth={w + 4} />
      <path d={d} {...line} stroke={look.inner} strokeWidth={w} />
      {look.streak && <path d={d} {...line} className="flow" stroke={look.streak} strokeWidth={Math.max(2, w / 2.5)} />}
    </g>
  )
}

/** Dial gauge on a stem; the needle spans 0–10 bar (the 4–20 mA transmitter range). */
function Gauge({ x, y, label, value, color }: { x: number; y: number; label: string; value: number | null | undefined; color: string }) {
  const angle = -120 + 240 * clamp((value ?? 0) / 10, 0, 1)
  return (
    <g transform={`translate(${x},${y})`}>
      <line x1={0} y1={0} x2={0} y2={-22} stroke={MUTED} strokeWidth={3} />
      <g transform="translate(0,-42)">
        <circle r={19} fill="#fff" stroke={color === INK ? MUTED : color} strokeWidth={2.5} />
        {[-120, -60, 0, 60, 120].map((a) => (
          <line key={a} x1={0} y1={-15} x2={0} y2={-12} stroke="#94a3b8" strokeWidth={1.5} transform={`rotate(${a})`} />
        ))}
        {value != null && <line x1={0} y1={2} x2={0} y2={-13} stroke={color === INK ? '#e11d48' : color} strokeWidth={2} strokeLinecap="round" transform={`rotate(${angle})`} />}
        <circle r={2.5} fill={INK} />
        <text y={12} textAnchor="middle" style={{ fontSize: 8, fontWeight: 700, fill: MUTED }}>{label}</text>
      </g>
      <text y={30} textAnchor="middle" className="v" style={{ fill: color }}>{num(value)}</text>
      <text y={43} textAnchor="middle" style={{ fill: MUTED }}>bar</text>
    </g>
  )
}

/** One chemical tank; low = its float (DI6/DI7) says it is nearly empty. */
function Tank({ x, on, low }: { x: number; on: boolean; low: boolean }) {
  const level = low ? 6 : 24
  return (
    <g transform={`translate(${x},0)`}>
      <rect width={22} height={36} rx={5} fill="#fff" stroke={low ? BAD : on ? ON : '#94a3b8'} strokeWidth={2} />
      <rect x={3} y={33 - level} width={16} height={level} rx={2} fill={low ? BAD : on ? '#6ee7b7' : '#e2e8f0'} />
    </g>
  )
}

/** A tunnel greenhouse with seedlings; drops fall while its valve is open and water flows. */
function Greenhouse({ x, y, on, wet }: { x: number; y: number; on: boolean; wet: boolean }) {
  return (
    <g transform={`translate(${x},${y - 18})`}>
      <path d="M0,30 L0,16 Q24,-6 48,16 L48,30 Z" fill={on ? '#ecfdf5' : '#f8fafc'} stroke={on ? ON : '#94a3b8'} strokeWidth={2} strokeLinejoin="round" />
      <path d="M12,9 L12,30 M24,4 L24,30 M36,9 L36,30" stroke={on ? '#a7f3d0' : '#e2e8f0'} strokeWidth={1} />
      {[10, 22, 34].map((px) => (
        <path key={px} d={`M${px + 2},29 L${px + 2},24 M${px + 2},25 Q${px - 2},21 ${px - 1},20 M${px + 2},24 Q${px + 6},20 ${px + 6},19`}
          stroke={on ? ON : '#94a3b8'} strokeWidth={1.5} fill="none" strokeLinecap="round" />
      ))}
      {wet && [8, 20, 32, 42].map((px, i) => (
        <circle key={px} cx={px} cy={12} r={1.6} fill={WATER.casing} className="drop" style={{ animationDelay: `${i * 0.3}s` }} />
      ))}
    </g>
  )
}

function Swatch({ x, color, label }: { x: number; color: string; label: string }) {
  return (
    <g transform={`translate(${x},0)`}>
      <rect y={-10} width={12} height={12} rx={3} fill={color} />
      <text x={18} y={0}>{label}</text>
    </g>
  )
}
