import { useTranslation } from 'react-i18next'
import type { Cluster, Telemetry } from '../api/types'
import { num } from '../format'

const ON = '#059669', OFF = '#cbd5e1', WARN = '#d97706', BAD = '#dc2626', WATER = '#2563eb'

const bits = (s?: string) => Array.from({ length: 8 }, (_, i) => s?.[i] === '1')

/**
 * 2D schematic of one rig, colored from the device's real relay/DI bits and readings:
 * source → pump → P1 → disc filter → P2 → EC/pH probe → venturi (5 dosing pairs) → 5 zone valves → greenhouses.
 */
export function RigDiagram({ tel, cluster }: { tel: Telemetry | null; cluster: Cluster }) {
  const { t } = useTranslation()
  const b8 = bits(tel?.b8_relays), e8 = bits(tel?.e8_relays), di = bits(tel?.di)
  const th = cluster.config?.thresholds
  const pumpCmd = b8[5], pumpFb = di[0], flowing = pumpFb
  const pumpColor = pumpCmd && pumpFb ? ON : pumpCmd !== pumpFb ? WARN : OFF
  const pipe = flowing ? WATER : OFF
  const pColor = (v: number | null | undefined) =>
    v == null ? BAD : th && v > th.p_trip_bar ? BAD : flowing && th && v < th.p_min_bar ? WARN : '#0f172a'
  const ghName = (n: number) => cluster.greenhouses.find((g) => g.no === n)?.name ?? `Nhà ${n}`
  const ghEnabled = (n: number) => cluster.greenhouses.find((g) => g.no === n)?.enabled ?? true
  const pairName = (n: number) => cluster.config?.dosing_pairs?.find((p) => p.no === n)?.name
  const safety: [boolean, string][] = [[di[2], t('io.di3')], [di[1], t('io.di2')], [di[4], t('io.di5')]]
  const zoneY = (i: number) => 40 + i * 50

  return (
    <div className="overflow-x-auto">{/* phones scroll sideways instead of shrinking the labels */}
    <svg viewBox="0 0 760 330" className="h-auto w-full min-w-[640px]" role="img" aria-label={t('rig.title')}>
      <title>{t('rig.title')}</title>
      <style>{'text{font:11px system-ui,sans-serif;fill:#334155} .v{font:600 12px ui-monospace,monospace} @keyframes s{to{transform:rotate(360deg)}} .spin{animation:s 1s linear infinite;transform-box:fill-box;transform-origin:center}'}</style>

      {/* safety inputs + alarm lamp */}
      <g>
        <circle cx={18} cy={18} r={8} fill={b8[6] ? BAD : OFF} />
        <text x={32} y={22}>{t('io.alarm')}</text>
        {safety.map(([on, label], i) => (
          <g key={label} transform={`translate(${110 + i * 105},10)`}>
            <rect width={98} height={18} rx={9} fill={on ? BAD : '#f1f5f9'} />
            <text x={49} y={13} textAnchor="middle" style={{ fill: on ? '#fff' : '#64748b' }}>{label}</text>
          </g>
        ))}
        <text x={430} y={22} style={{ fill: di[3] ? ON : WARN, fontWeight: 600 }}>{t(di[3] ? 'mode.auto' : 'mode.manual')}</text>
      </g>

      {/* main line */}
      <line x1={20} y1={150} x2={500} y2={150} stroke={pipe} strokeWidth={6} strokeLinecap="round" />
      <text x={20} y={140}>{t('rig.source')}</text>

      {/* pump */}
      <g transform="translate(75,150)">
        <circle r={22} fill="#fff" stroke={pumpColor} strokeWidth={4} />
        <g className={pumpFb ? 'spin' : ''}>
          <path d="M0,-14 L4,0 L0,14 L-4,0 Z M-14,0 L0,-4 L14,0 L0,4 Z" fill={pumpColor} />
        </g>
        <text y={40} textAnchor="middle">{t('rig.pump')}</text>
      </g>

      {/* pressure 1 */}
      <Gauge x={140} label="P1" value={tel?.pressure_bar} color={pColor(tel?.pressure_bar)} />
      {/* filter */}
      <g transform="translate(190,132)">
        <rect width={34} height={36} rx={5} fill="#f8fafc" stroke="#64748b" strokeWidth={2} />
        {[8, 14, 20, 26].map((y) => <line key={y} x1={6} x2={28} y1={y} y2={y} stroke="#94a3b8" />)}
        <text x={17} y={52} textAnchor="middle">{t('rig.filter')}</text>
      </g>
      <Gauge x={255} label="P2" value={tel?.pressure2_bar} color={pColor(tel?.pressure2_bar)} />

      {/* EC / pH probe */}
      <g transform="translate(305,108)">
        <rect width={70} height={34} rx={6} fill="#fff" stroke={tel?.rs485.probe === false ? BAD : '#64748b'} strokeWidth={2} />
        <text x={6} y={14} className="v">EC {num(tel?.ec)}</text>
        <text x={6} y={28} className="v">pH {num(tel?.ph)}</text>
        <line x1={35} y1={34} x2={35} y2={42} stroke="#64748b" strokeWidth={2} />
      </g>

      {/* venturi + dosing pairs */}
      <g transform="translate(400,150)">
        <path d="M-14,-9 L0,-3 L14,-9 L14,9 L0,3 L-14,9 Z" fill="#fff" stroke="#64748b" strokeWidth={2} />
        <text y={-14} textAnchor="middle">{t('rig.venturi')}</text>
        <line x1={0} y1={3} x2={0} y2={200 - 150} stroke={e8.slice(0, 5).some(Boolean) && flowing ? ON : OFF} strokeWidth={3} />
      </g>
      <line x1={130} y1={200} x2={410} y2={200} stroke={e8.slice(0, 5).some(Boolean) && flowing ? ON : OFF} strokeWidth={3} />
      {[0, 1, 2, 3, 4].map((i) => {
        const x = 130 + i * 70, on = e8[i]
        return (
          <g key={i} transform={`translate(${x},200)`}>
            <line x1={0} y1={0} x2={0} y2={30} stroke={on ? ON : OFF} strokeWidth={3} />
            <rect x={-31} y={30} width={62} height={44} rx={6} fill={on ? '#d1fae5' : '#f8fafc'} stroke={on ? ON : '#94a3b8'} strokeWidth={2} />
            <text y={47} textAnchor="middle" style={{ fontWeight: 600 }}>{t('rig.pairShort', { n: i + 1 })}</text>
            <text y={63} textAnchor="middle" style={{ fill: '#64748b' }}>{pairName(i + 1) === t('rig.pairShort', { n: i + 1 }) ? '' : (pairName(i + 1) ?? '').slice(0, 10)}</text>
          </g>
        )
      })}

      {/* zone manifold + valves */}
      <line x1={500} y1={zoneY(0)} x2={500} y2={zoneY(4)} stroke={pipe} strokeWidth={6} strokeLinecap="round" />
      {[0, 1, 2, 3, 4].map((i) => {
        const y = zoneY(i), on = b8[i], enabled = ghEnabled(i + 1)
        const out = on && flowing ? WATER : OFF
        return (
          <g key={i} opacity={enabled ? 1 : 0.4}>
            <line x1={500} y1={y} x2={630} y2={y} stroke={out} strokeWidth={5} />
            <g transform={`translate(555,${y})`}>
              <path d="M-12,-9 L12,9 L12,-9 L-12,9 Z" fill={on ? ON : '#fff'} stroke={on ? ON : '#64748b'} strokeWidth={2} />
              <text y={-13} textAnchor="middle">R{i + 1}</text>
            </g>
            <g transform={`translate(632,${y - 14})`}>
              <path d="M0,14 L0,28 L40,28 L40,14 L20,0 Z" fill={on ? '#ecfdf5' : '#f8fafc'} stroke={on ? ON : '#94a3b8'} strokeWidth={2} />
            </g>
            <text x={680} y={y + 4} style={{ fontWeight: on ? 700 : 400 }}>{ghName(i + 1).slice(0, 10)}</text>
          </g>
        )
      })}

      {/* legend */}
      <g transform="translate(20,305)">
        {([[ON, 'rig.legendOn'], [OFF, 'rig.legendOff'], [BAD, 'rig.legendFault']] as const).map(([c, k], i) => (
          <g key={k} transform={`translate(${i * 90},0)`}>
            <rect width={12} height={12} rx={3} fill={c} />
            <text x={18} y={10}>{t(k)}</text>
          </g>
        ))}
      </g>
    </svg>
    </div>
  )

}

function Gauge({ x, label, value, color }: { x: number; label: string; value: number | null | undefined; color: string }) {
  return (
    <g transform={`translate(${x},150)`}>
      <line x1={0} y1={0} x2={0} y2={-20} stroke="#64748b" strokeWidth={2} />
      <circle cy={-34} r={15} fill="#fff" stroke={color} strokeWidth={2} />
      <text y={-30} textAnchor="middle" style={{ fontWeight: 600 }}>{label}</text>
      <text y={30} textAnchor="middle" className="v" style={{ fill: color }}>{num(value)}</text>
      <text y={43} textAnchor="middle" style={{ fill: '#64748b' }}>bar</text>
    </g>
  )
}
