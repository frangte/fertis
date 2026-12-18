import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api, ApiError } from '../api/client'
import type { Recipe } from '../api/types'
import { FarmSelect, useFarm } from '../components/FarmSelect'
import { Dialog } from '../components/Dialog'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { useMe } from '../components/useMe'
import { errorText, pairText } from '../format'
import { NumberInput } from '../components/NumberInput'

type Draft = Omit<Recipe, 'id' | 'farm_id'>
const EMPTY: Draft = { name: '', dosing_pair: 1, pre_s: 60, dose_s: 300, flush_s: 120, ec_min: null, ec_max: null, ph_min: null, ph_max: null, stop_on_ec: false }

const range = (lo: number | null, hi: number | null) => (lo == null && hi == null ? '—' : `${lo ?? '…'} – ${hi ?? '…'}`)

export function Recipes() {
  const { t } = useTranslation()
  const { canWrite } = useMe()
  const qc = useQueryClient()
  const { farm } = useFarm()
  const q = useQuery({ queryKey: ['recipes', farm?.id], queryFn: () => api.recipes(farm!.id), enabled: !!farm })
  const [editing, setEditing] = useState<Recipe | 'new' | null>(null)
  const [deleting, setDeleting] = useState<Recipe | null>(null)
  const del = useMutation({
    mutationFn: (id: number) => api.deleteRecipe(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['recipes'] }),
  })

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2">
        <h1 className="text-xl font-bold">{t('recipes.title')}</h1>
        {canWrite && <button className="btn-primary ml-auto" disabled={!farm} onClick={() => setEditing('new')}>+ {t('recipes.add')}</button>}
      </div>
      <FarmSelect />
      {del.isError && (
        <p role="alert" className="text-sm text-red-600">
          {del.error instanceof ApiError && del.error.status === 409 ? t('recipes.inUse') : errorText(t, del.error)}
        </p>
      )}
      {q.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, q.error)}</p>}
      {q.isSuccess && q.data.items.length === 0 && <p className="card text-slate-500">{t('recipes.empty')}</p>}
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
        {q.data?.items.map((r) => (
          <div key={r.id} className="card space-y-2">
            <div className="flex items-start justify-between gap-2">
              <h2 className="text-lg font-semibold leading-snug">{r.name}</h2>
              <span className="pill bg-emerald-50 text-emerald-800">{pairText(t, r.dosing_pair)}</span>
            </div>
            <dl className="grid grid-cols-2 gap-x-3 gap-y-1">
              <dt className="text-slate-500">{t('recipes.duration')}</dt><dd className="tabular-nums">{r.dosing_pair === 0 ? r.pre_s : `${r.pre_s} / ${r.dose_s} / ${r.flush_s}`}</dd>
              <dt className="text-slate-500">{t('recipes.ec')}</dt><dd className="tabular-nums">{range(r.ec_min, r.ec_max)}</dd>
              <dt className="text-slate-500">{t('recipes.ph')}</dt><dd className="tabular-nums">{range(r.ph_min, r.ph_max)}</dd>
              <dt className="text-slate-500">{t('recipes.stopOnEc')}</dt><dd>{t(r.stop_on_ec ? 'common.yes' : 'common.no')}</dd>
            </dl>
            {canWrite && <div className="grid grid-cols-2 gap-2 pt-1 sm:flex">
              <button className="btn-ghost" onClick={() => setEditing(r)}>{t('common.edit')}</button>
              <button className="btn-ghost text-red-700" onClick={() => setDeleting(r)}>{t('common.delete')}</button>
            </div>}
          </div>
        ))}
      </div>
      {farm && <RecipeDialog farmId={farm.id} recipe={editing} onClose={() => setEditing(null)} />}
      <ConfirmDialog open={!!deleting} danger title={t('recipes.deleteConfirm', { name: deleting?.name })}
        onClose={() => setDeleting(null)} onConfirm={() => deleting && del.mutate(deleting.id)} />
    </div>
  )
}

function RecipeDialog({ farmId, recipe, onClose }: { farmId: number; recipe: Recipe | 'new' | null; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const open = recipe !== null
  const [d, setD] = useState<Draft>(EMPTY)
  const [loadedFor, setLoadedFor] = useState<Recipe | 'new' | null>(null)
  if (open && loadedFor !== recipe) { // reset the form when a different recipe is opened
    setLoadedFor(recipe)
    if (recipe === 'new') setD(EMPTY)
    else { const { id: _id, farm_id: _farm, ...rest } = recipe; setD(rest) }
  }
  const m = useMutation({
    mutationFn: () => recipe && recipe !== 'new' ? api.updateRecipe(recipe.id, d) : api.createRecipe({ ...d, farm_id: farmId }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['recipes'] }); qc.invalidateQueries({ queryKey: ['preview'] }); onClose() },
  })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }
  const numField = (k: 'pre_s' | 'dose_s' | 'flush_s', label: string, min: number) => (
    <div>
      <label className="label" htmlFor={`r-${k}`}>{label}</label>
      <NumberInput id={`r-${k}`} className="input" min={min} step={1} required value={d[k]}
        onChange={(e) => setD({ ...d, [k]: Number(e.target.value) })} />
    </div>
  )
  const optField = (k: 'ec_min' | 'ec_max' | 'ph_min' | 'ph_max', label: string, max: number) => (
    <div>
      <label className="label" htmlFor={`r-${k}`}>{label}</label>
      <NumberInput id={`r-${k}`} className="input" min={0} max={max} step="any" value={d[k] ?? ''}
        onChange={(e) => setD({ ...d, [k]: e.target.value === '' ? null : Number(e.target.value) })} />
    </div>
  )
  const water = d.dosing_pair === 0 // plain water: only the watering time; the server zeroes the rest
  const badRange = !water && ((d.ec_min != null && d.ec_max != null && d.ec_min > d.ec_max) || (d.ph_min != null && d.ph_max != null && d.ph_min > d.ph_max))

  return (
    <Dialog open={open} onClose={onClose} title={t(recipe === 'new' ? 'recipes.add' : 'recipes.edit')}>
      <form onSubmit={submit} className="space-y-3">
        <div>
          <label className="label" htmlFor="r-name">{t('recipes.name')}</label>
          <input id="r-name" className="input" required value={d.name} onChange={(e) => setD({ ...d, name: e.target.value })} />
        </div>
        <div>
          <label className="label" htmlFor="r-pair">{t('recipes.pair')}</label>
          <select id="r-pair" className="input" value={d.dosing_pair} onChange={(e) => setD({ ...d, dosing_pair: Number(e.target.value) })}>
            {[1, 2, 3, 4, 5, 0].map((n) => <option key={n} value={n}>{pairText(t, n)}</option>)}
          </select>
        </div>
        {water ? numField('pre_s', t('recipes.waterTime'), 1) : <>
          <div className="grid grid-cols-3 gap-2">
            {numField('pre_s', t('recipes.pre'), 0)}{numField('dose_s', t('recipes.dose'), 1)}{numField('flush_s', t('recipes.flush'), 0)}
          </div>
          <div className="grid grid-cols-2 gap-2">
            {optField('ec_min', t('recipes.ecMin'), 20)}{optField('ec_max', t('recipes.ecMax'), 20)}
            {optField('ph_min', t('recipes.phMin'), 14)}{optField('ph_max', t('recipes.phMax'), 14)}
          </div>
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" className="h-4 w-4 accent-emerald-700" checked={d.stop_on_ec} onChange={(e) => setD({ ...d, stop_on_ec: e.target.checked })} />
            {t('recipes.stopOnEc')}
          </label>
        </>}
        {m.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, m.error)}</p>}
        <div className="grid grid-cols-2 gap-2 pt-2 sm:flex sm:justify-end">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending || badRange}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  )
}
