import { useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Cluster } from '../api/types'
import { CmdOutcome } from './CmdOutcome'
import { NumberInput } from './NumberInput'

// Mirrors protocol.DefaultThresholds (used when the stored config lacks a key).
const DEFAULTS: Record<string, number> = {
  p_trip_bar: 4.0, t_trip_ms: 400, p_min_bar: 1.0, t_rise_s: 10, t_low_s: 5, t_valve_s: 3, t_relief_s: 5, t_ec_s: 15,
  t_ec_rise_s: 30, p_idle_bar: 0.3, t_stop_s: 10, t_mismatch_ms: 1000, t_overhead_s: 120, ec_rise_min: 0.1,
  sensor_lo_ma: 3.6, sensor_hi_ma: 21,
}

type Row = { no: number; name: string; enabled: boolean }

/** Edit cluster name, greenhouse/pair names + enabled, thresholds; PATCH sends set_config and shows the ack. */
export function ConfigEditor({ cluster }: { cluster: Cluster }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [name, setName] = useState(cluster.name)
  const [ghs, setGhs] = useState<Row[]>(cluster.greenhouses.map(({ no, name, enabled }) => ({ no, name, enabled })))
  const [pairs, setPairs] = useState<Row[]>([1, 2, 3, 4, 5].map((no) =>
    cluster.config?.dosing_pairs?.find((p) => p.no === no) ?? { no, name: '', enabled: true }))
  const [th, setTh] = useState<Record<string, string>>(() =>
    Object.fromEntries(Object.keys(DEFAULTS).map((k) => [k, String(cluster.config?.thresholds?.[k] || DEFAULTS[k])])))
  const m = useMutation({
    mutationFn: () => api.patchConfig(cluster.id, {
      name: name.trim(),
      greenhouses: ghs.map((g) => ({ ...g, name: g.name.trim() })),
      dosing_pairs: pairs.map((p) => ({ ...p, name: p.name.trim() })),
      thresholds: Object.fromEntries(Object.entries(th).map(([k, v]) => [k, Number(v)])),
    }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['cluster', cluster.id] })
      qc.invalidateQueries({ queryKey: ['overview'] })
      qc.invalidateQueries({ queryKey: ['commands', cluster.id] })
    },
  })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }

  return (
    <form onSubmit={submit} className="space-y-5">
      <p className="text-xs text-slate-500">{t('config.version', { v: cluster.config_version })}</p>
      <div className="max-w-sm">
        <label className="label" htmlFor="cfg-name">{t('config.clusterName')}</label>
        <input id="cfg-name" className="input" required value={name} onChange={(e) => setName(e.target.value)} />
      </div>

      <div className="grid gap-5 md:grid-cols-2">
        <RowTable title={t('config.greenhouses')} rows={ghs} onChange={setGhs} idPrefix="gh" />
        <RowTable title={t('config.pairs')} rows={pairs} onChange={setPairs} idPrefix="pair" />
      </div>

      <fieldset>
        <legend className="mb-2 font-medium">{t('config.thresholds')}</legend>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
          {Object.keys(DEFAULTS).map((k) => (
            <div key={k}>
              <label className="label text-xs" htmlFor={`th-${k}`}>{t(`config.th.${k}`)}</label>
              <NumberInput id={`th-${k}`} className="input" step="any" min={0} required value={th[k]}
                onChange={(e) => setTh({ ...th, [k]: e.target.value })} />
            </div>
          ))}
        </div>
      </fieldset>

      <div className="flex flex-wrap items-center gap-3">
        <button className="btn-primary" disabled={m.isPending}>{t('config.save')}</button>
        <CmdOutcome pending={m.isPending} error={m.error} result={m.data} />
      </div>
    </form>
  )
}

function RowTable({ title, rows, onChange, idPrefix }: { title: string; rows: Row[]; onChange: (r: Row[]) => void; idPrefix: string }) {
  const { t } = useTranslation()
  const set = (i: number, patch: Partial<Row>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)))
  return (
    <fieldset>
      <legend className="mb-2 font-medium">{title}</legend>
      <div className="space-y-2">
        {rows.map((r, i) => (
          <div key={r.no} className="flex items-center gap-2">
            <span className="w-6 text-right text-sm text-slate-500">{r.no}</span>
            <input aria-label={`${title} ${r.no} — ${t('config.name')}`} id={`${idPrefix}-${r.no}`} className="input"
              value={r.name} onChange={(e) => set(i, { name: e.target.value })} />
            <label className="flex items-center gap-1 text-sm whitespace-nowrap">
              <input type="checkbox" className="h-4 w-4 accent-emerald-700" checked={r.enabled} onChange={(e) => set(i, { enabled: e.target.checked })} />
              {t('config.enabled')}
            </label>
          </div>
        ))}
      </div>
    </fieldset>
  )
}
