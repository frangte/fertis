import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Cluster } from '../api/types'
import { CmdOutcome } from './CmdOutcome'

// Mirrors protocol.DefaultThresholds (used when the stored config lacks a key).
const DEFAULTS: Record<string, number> = {
  p_trip_bar: 4.0, t_trip_ms: 400, p_min_bar: 1.0, t_rise_s: 10, t_low_s: 5, t_valve_s: 3, t_relief_s: 5, t_ec_s: 15,
  t_ec_rise_s: 30, p_idle_bar: 0.3, t_stop_s: 10, t_mismatch_ms: 1000, t_overhead_s: 120, ec_rise_min: 0.1,
  sensor_lo_ma: 3.6, sensor_hi_ma: 21,
}

type Row = { no: number; name: string; enabled: boolean }

const toHM = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`
const toMin = (s: string) => { const [h, m] = s.split(':').map(Number); return h * 60 + m }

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
  const ci = cluster.config?.circulation
  const [circ, setCirc] = useState({
    enabled: ci?.enabled ?? false, recipe: String(ci?.recipe_id ?? ''), rest: String((ci?.rest_s ?? 26 * 60) / 60),
    allDay: (ci?.from_min ?? 0) === (ci?.to_min ?? 0), from: toHM(ci?.from_min || 6 * 60), to: toHM(ci?.to_min || 18 * 60),
  })
  const recipes = useQuery({ queryKey: ['recipes', cluster.farm_id], queryFn: () => api.recipes(cluster.farm_id) })

  const m = useMutation({
    mutationFn: () => api.patchConfig(cluster.id, {
      name: name.trim(),
      greenhouses: ghs.map((g) => ({ ...g, name: g.name.trim() })),
      dosing_pairs: pairs.map((p) => ({ ...p, name: p.name.trim() })),
      thresholds: Object.fromEntries(Object.entries(th).map(([k, v]) => [k, Number(v)])),
      circulation: {
        enabled: circ.enabled, recipe_id: circ.recipe ? Number(circ.recipe) : undefined, rest_s: Math.round(Number(circ.rest) * 60),
        from_min: circ.allDay ? 0 : toMin(circ.from), to_min: circ.allDay ? 0 : toMin(circ.to),
      },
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
        <legend className="mb-1 font-medium">{t('config.circ.title')}</legend>
        <p className="mb-2 text-xs text-slate-500">{t('config.circ.hint')}</p>
        <div className="grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" className="h-4 w-4 accent-emerald-700" checked={circ.enabled} onChange={(e) => setCirc({ ...circ, enabled: e.target.checked })} />
            {t('config.circ.enabled')}
          </label>
          <div>
            <label className="label" htmlFor="circ-recipe">{t('config.circ.recipe')}</label>
            <select id="circ-recipe" className="input" required={circ.enabled} value={circ.recipe} onChange={(e) => setCirc({ ...circ, recipe: e.target.value })}>
              <option value="">—</option>
              {recipes.data?.items.map((r) => (
                <option key={r.id} value={r.id}>{r.name} · {t('config.circ.run', { m: +((r.pre_s + r.dose_s + r.flush_s) / 60).toFixed(1) })}</option>
              ))}
            </select>
          </div>
          <div>
            <label className="label" htmlFor="circ-rest">{t('config.circ.rest')}</label>
            <input id="circ-rest" className="input" type="number" min={0} step="any" required value={circ.rest} onChange={(e) => setCirc({ ...circ, rest: e.target.value })} />
          </div>
          <div className="space-y-1">
            <label className="flex items-center gap-2 text-sm">
              <input type="checkbox" className="h-4 w-4 accent-emerald-700" checked={circ.allDay} onChange={(e) => setCirc({ ...circ, allDay: e.target.checked })} />
              {t('config.circ.allDay')}
            </label>
            {!circ.allDay && (
              <div className="flex items-center gap-1">
                <input aria-label={t('config.circ.from')} className="input" type="time" required value={circ.from} onChange={(e) => setCirc({ ...circ, from: e.target.value })} />
                <span>–</span>
                <input aria-label={t('config.circ.to')} className="input" type="time" required value={circ.to} onChange={(e) => setCirc({ ...circ, to: e.target.value })} />
              </div>
            )}
          </div>
        </div>
      </fieldset>

      <fieldset>
        <legend className="mb-2 font-medium">{t('config.thresholds')}</legend>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
          {Object.keys(DEFAULTS).map((k) => (
            <div key={k}>
              <label className="label text-xs" htmlFor={`th-${k}`}>{t(`config.th.${k}`)}</label>
              <input id={`th-${k}`} className="input" type="number" step="any" min={0} required value={th[k]}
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
