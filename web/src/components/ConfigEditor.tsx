import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Circulation, Cluster } from '../api/types'
import { CmdOutcome } from './CmdOutcome'
import { NumberInput } from './NumberInput'
import { circPlan, toHM } from '../circulation'

// Mirrors protocol.DefaultThresholds (used when the stored config lacks a key).
const DEFAULTS: Record<string, number> = {
  p_trip_bar: 4.0, t_trip_ms: 400, p_min_bar: 1.0, t_rise_s: 10, t_low_s: 5, t_valve_s: 3, t_relief_s: 5, t_ec_s: 15,
  t_ec_rise_s: 30, p_idle_bar: 0.3, t_stop_s: 10, t_mismatch_ms: 1000, t_overhead_s: 120, ec_rise_min: 0.1,
  sensor_lo_ma: 3.6, sensor_hi_ma: 21,
}

type Row = { no: number; name: string; enabled: boolean }

const toMin = (s: string) => { const [h, m] = s.split(':').map(Number); return h * 60 + m }

/** Circulation rest + daily window as form strings; from_min == to_min on the wire = all day. */
type Win = { rest: string; allDay: boolean; from: string; to: string }
const winFrom = (rest_s?: number, from?: number, to?: number): Win => ({
  rest: String((rest_s ?? 26 * 60) / 60), allDay: (from ?? 0) === (to ?? 0), from: toHM(from || 6 * 60), to: toHM(to || 18 * 60),
})
const winTo = (w: Win) => ({ rest_s: Math.round(Number(w.rest) * 60), from_min: w.allDay ? 0 : toMin(w.from), to_min: w.allDay ? 0 : toMin(w.to) })
type GhCirc = Win & { no: number; mode: 'cluster' | 'custom' | 'off' }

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
    enabled: ci?.enabled ?? false, recipe: String(ci?.recipe_id ?? ''), ...winFrom(ci?.rest_s, ci?.from_min, ci?.to_min),
  })
  // A greenhouse without an override starts its "custom" fields from the cluster's values.
  const [ghCirc, setGhCirc] = useState<GhCirc[]>(() => cluster.greenhouses.map(({ no }) => {
    const o = ci?.greenhouses?.find((g) => g.no === no)
    return { no, mode: !o ? 'cluster' : o.off ? 'off' : 'custom', ...(o && !o.off ? winFrom(o.rest_s, o.from_min, o.to_min) : winFrom(ci?.rest_s, ci?.from_min, ci?.to_min)) }
  }))
  const setGh = (i: number, p: Partial<GhCirc>) => setGhCirc(ghCirc.map((g, j) => (j === i ? { ...g, ...p } : g)))
  const recipes = useQuery({ queryKey: ['recipes', cluster.farm_id], queryFn: () => api.recipes(cluster.farm_id) })

  const circWire: Circulation = {
    enabled: circ.enabled, recipe_id: circ.recipe ? Number(circ.recipe) : undefined, ...winTo(circ),
    greenhouses: ghCirc.filter((g) => g.mode !== 'cluster').map((g) =>
      g.mode === 'off' ? { no: g.no, off: true, rest_s: 0, from_min: 0, to_min: 0 } : { no: g.no, ...winTo(g) }),
  }
  const perDay = new Map(circPlan(circWire, ghs, recipes.data?.items.find((r) => r.id === Number(circ.recipe))).map((r) => [r.no, r.perDay]))
  const m = useMutation({
    mutationFn: () => api.patchConfig(cluster.id, {
      name: name.trim(),
      greenhouses: ghs.map((g) => ({ ...g, name: g.name.trim() })),
      dosing_pairs: pairs.map((p) => ({ ...p, name: p.name.trim() })),
      thresholds: Object.fromEntries(Object.entries(th).map(([k, v]) => [k, Number(v)])),
      circulation: circWire,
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
          <WindowFields id="circ" value={circ} onChange={(w) => setCirc({ ...circ, ...w })} />
        </div>
        <p className="mt-4 mb-1 text-sm font-medium">{t('config.circ.perGh')}</p>
        <p className="mb-2 text-xs text-slate-500">{t('config.circ.perGhHint')}</p>
        <div className="space-y-2">
          {ghCirc.map((g, i) => {
            const label = ghs.find((h) => h.no === g.no)?.name || String(g.no)
            return (
              <div key={g.no} role="group" aria-label={label} className="grid items-end gap-3 sm:grid-cols-2 lg:grid-cols-4">
                <div>
                  <label className="label" htmlFor={`circ-gh-${g.no}`}>{label}</label>
                  <select id={`circ-gh-${g.no}`} className="input" value={g.mode} onChange={(e) => setGh(i, { mode: e.target.value as GhCirc['mode'] })}>
                    <option value="cluster">{t('config.circ.mode.cluster')}</option>
                    <option value="custom">{t('config.circ.mode.custom')}</option>
                    <option value="off">{t('config.circ.mode.off')}</option>
                  </select>
                </div>
                {g.mode === 'custom' && <WindowFields id={`circ-gh-${g.no}`} value={g} onChange={(w) => setGh(i, w)} />}
                {circ.enabled && (perDay.get(g.no) ?? 0) > 0 && (
                  <p className="pb-2.5 text-sm font-semibold text-emerald-800">{t('schedule.circ.perDay', { n: perDay.get(g.no) })}</p>
                )}
              </div>
            )
          })}
        </div>
      </fieldset>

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

/** Rest minutes + "all day" or a from–to window; two grid cells. */
function WindowFields({ id, value: w, onChange }: { id: string; value: Win; onChange: (w: Win) => void }) {
  const { t } = useTranslation()
  const set = (p: Partial<Win>) => onChange({ rest: w.rest, allDay: w.allDay, from: w.from, to: w.to, ...p })
  return (
    <>
      <div>
        <label className="label" htmlFor={`${id}-rest`}>{t('config.circ.rest')}</label>
        <NumberInput id={`${id}-rest`} className="input" min={0} step="any" required value={w.rest} onChange={(e) => set({ rest: e.target.value })} />
      </div>
      <div className="space-y-1">
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" className="h-4 w-4 accent-emerald-700" checked={w.allDay} onChange={(e) => set({ allDay: e.target.checked })} />
          {t('config.circ.allDay')}
        </label>
        {!w.allDay && (
          <div className="flex items-center gap-1">
            <input aria-label={t('config.circ.from')} className="input" type="time" required value={w.from} onChange={(e) => set({ from: e.target.value })} />
            <span>–</span>
            <input aria-label={t('config.circ.to')} className="input" type="time" required value={w.to} onChange={(e) => set({ to: e.target.value })} />
          </div>
        )}
      </div>
    </>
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
