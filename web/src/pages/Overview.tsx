import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Farm, Label, OverviewCluster } from '../api/types'
import { useLive } from '../live/store'
import { useSubscription } from '../live/ws'
import { useClusterSeries, useSeedLive } from '../live/hooks'
import { Sparkline } from '../components/Sparkline'
import { Dialog } from '../components/Dialog'
import { FarmSelect, useFarm } from '../components/FarmSelect'
import { useMe } from '../components/useMe'
import { Icon } from '../components/Icon'
import { accent, StatusLine, StatusPill, tone } from '../components/ClusterStatus'
import { num } from '../format'

export function Overview() {
  const { t } = useTranslation()
  const { farms, list, farm, setFarmId } = useFarm()
  const [farmDialog, setFarmDialog] = useState<'create' | 'edit' | null>(null)
  const { isSuper, canWrite } = useMe()

  useSubscription(farm ? { farm_id: farm.id } : null)

  return (
    <div className="space-y-6">
      {(list.length > 1 || isSuper) && (
        <div className="flex flex-wrap items-end gap-2">
          <FarmSelect />
          {isSuper && farm && <button className="btn-ghost" onClick={() => setFarmDialog('edit')}>{t('farm.edit')}</button>}
          {isSuper && <button className="btn-ghost" onClick={() => setFarmDialog('create')}>+ {t('farm.create')}</button>}
        </div>
      )}

      {farms.isSuccess && list.length === 0 && <p className="card text-slate-500">{t(isSuper ? 'farm.empty' : 'farm.emptyMember')}</p>}
      {farm && <ClusterGrid farmId={farm.id} canWrite={canWrite} />}

      <FarmDialog mode={farmDialog} farm={farmDialog === 'edit' ? farm : undefined}
        onClose={() => setFarmDialog(null)} onSaved={(f) => setFarmId(f.id)} />
    </div>
  )
}

/** The farm's clusters, grouped by label (unlabelled last); no headings while the farm has no labels. */
function ClusterGrid({ farmId, canWrite }: { farmId: number; canWrite: boolean }) {
  const { t } = useTranslation()
  const ov = useQuery({ queryKey: ['overview', farmId], queryFn: () => api.overview(farmId) })
  const [labelsOpen, setLabelsOpen] = useState(false)
  if (ov.isPending) return <p className="text-slate-500">{t('common.loading')}</p>
  if (ov.isError) return <p className="text-red-600">{t('common.error', { msg: ov.error.message })}</p>
  const { labels, clusters } = ov.data
  const groups = [
    ...labels.map((l) => ({ key: String(l.id), name: l.name, items: clusters.filter((c) => c.cluster.label_id === l.id) })),
    { key: 'none', name: t('label.none'), items: clusters.filter((c) => !labels.some((l) => l.id === c.cluster.label_id)) },
  ].filter((g) => g.items.length > 0)
  return (
    <section className="space-y-4">
      <div className="flex items-end gap-2">
        <h1 className="text-xl font-bold">{t('overview.clusters')}</h1>
        {canWrite && <button className="btn-ghost ml-auto" onClick={() => setLabelsOpen(true)}>{t('label.manage')}</button>}
      </div>
      {clusters.length === 0 && <p className="card text-slate-500">{t('overview.noClusters')}</p>}
      {groups.map((g) => (
        <div key={g.key} className="space-y-2">
          {labels.length > 0 && <h2 className="font-semibold text-slate-600">{g.name} <span className="font-normal text-slate-400">({g.items.length})</span></h2>}
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {g.items.map((c) => <ClusterCard key={c.cluster.id} item={c} />)}
          </div>
        </div>
      ))}
      <LabelsDialog open={labelsOpen} farmId={farmId} labels={labels} onClose={() => setLabelsOpen(false)} />
    </section>
  )
}

function LabelsDialog({ open, farmId, labels, onClose }: { open: boolean; farmId: number; labels: Label[]; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const refresh = () => qc.invalidateQueries({ queryKey: ['overview', farmId] })
  const add = useMutation({ mutationFn: () => api.createLabel(farmId, name.trim()), onSuccess: () => { setName(''); refresh() } })
  const rename = useMutation({ mutationFn: (l: Label) => api.renameLabel(l.id, l.name), onSettled: refresh })
  const del = useMutation({ mutationFn: (id: number) => api.deleteLabel(id), onSettled: refresh })
  const err = add.error ?? rename.error ?? del.error
  const submit = (e: FormEvent) => { e.preventDefault(); add.mutate() }
  return (
    <Dialog open={open} onClose={onClose} title={t('label.manage')}>
      <div className="space-y-3">
        <p className="text-sm text-slate-500">{t('label.hint')}</p>
        <ul className="space-y-2">
          {labels.map((l) => (
            <li key={l.id} className="flex gap-2">
              <input className="input" aria-label={t('label.name')} defaultValue={l.name}
                onBlur={(e) => { const v = e.target.value.trim(); if (v && v !== l.name) rename.mutate({ ...l, name: v }) }} />
              <button className="btn-ghost text-red-700" onClick={() => del.mutate(l.id)}>{t('common.delete')}</button>
            </li>
          ))}
          {labels.length === 0 && <li className="text-sm text-slate-500">{t('label.empty')}</li>}
        </ul>
        <form onSubmit={submit} className="flex gap-2">
          <input className="input" aria-label={t('label.name')} placeholder={t('label.name')} required maxLength={80} value={name} onChange={(e) => setName(e.target.value)} />
          <button className="btn-primary" disabled={add.isPending}>+ {t('label.add')}</button>
        </form>
        {err && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: err.message })}</p>}
        <div className="flex justify-end pt-2"><button className="btn-ghost" onClick={onClose}>{t('common.close')}</button></div>
      </div>
    </Dialog>
  )
}

function ClusterCard({ item }: { item: OverviewCluster }) {
  const { t } = useTranslation()
  const { cluster } = item
  useSeedLive(cluster.id, item.live)
  const live = useLive((s) => s.live[cluster.id]) ?? item.live
  const points = useClusterSeries(cluster.id)
  const tel = live.telemetry
  const spark = tone(live) === 'run' ? '#059669' : '#94a3b8'

  return (
    <Link to={`/clusters/${cluster.id}`} className={`card block space-y-3 border-l-4 transition hover:shadow-md active:bg-slate-50 ${accent[tone(live)]}`}>
      <div className="flex items-start justify-between gap-3">
        <h3 className="text-lg font-semibold leading-snug">{cluster.name}</h3>
        <StatusPill live={live} />
      </div>
      <StatusLine live={live} cluster={cluster} />
      <div className={`grid grid-cols-3 divide-x divide-slate-100 ${live.online ? '' : 'opacity-50'}`}>
        <Metric label="EC" unit="mS/cm" value={num(tel?.ec)} points={points} field="ec" color={spark} />
        <Metric label="pH" value={num(tel?.ph)} points={points} field="ph" color={spark} />
        <Metric label={t('cluster.pressureShort')} unit="bar" value={num(tel?.pressure_bar)} points={points} field="pressure_bar" color={spark} />
      </div>
      {item.open_alarms > 0 && (
        <p className="flex items-center gap-1.5 text-sm font-semibold text-red-700"><Icon name="bell" className="h-4 w-4" />{t('cluster.alarmCount', { n: item.open_alarms })}</p>
      )}
    </Link>
  )
}

function Metric(props: { label: string; unit?: string; value: string; points: ReturnType<typeof useClusterSeries>; field: 'pressure_bar' | 'ec' | 'ph'; color: string }) {
  return (
    <div className="px-3 first:pl-0 last:pr-0">
      <div className="text-xs font-medium text-slate-500">{props.label}</div>
      <div className="text-2xl font-semibold tabular-nums">{props.value}<span className="ml-1 text-xs font-normal text-slate-400">{props.unit}</span></div>
      <Sparkline points={props.points} field={props.field} color={props.color} />
    </div>
  )
}

function FarmDialog({ mode, farm, onClose, onSaved }: { mode: 'create' | 'edit' | null; farm?: Farm; onClose: () => void; onSaved: (f: Farm) => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const [address, setAddress] = useState('')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')

  useEffect(() => {
    if (!mode) return
    setName(farm?.name ?? '')
    setAddress(farm?.address ?? '')
    setUsername('')
    setPassword('')
  }, [mode, farm])

  const m = useMutation({
    mutationFn: () => {
      const body = { name: name.trim(), address: address.trim() }
      return farm ? api.updateFarm(farm.id, body) : api.createFarm({ ...body, admin: { username: username.trim(), password } })
    },
    onSuccess: (f) => {
      // Put the farm in the cache before selecting it, or the stale list would reset the selection.
      qc.setQueryData<{ items: Farm[] }>(['farms'], (old) => ({ items: [...(old?.items ?? []).filter((x) => x.id !== f.id), f] }))
      qc.invalidateQueries({ queryKey: ['farms'] })
      qc.invalidateQueries({ queryKey: ['overview', f.id] })
      onSaved(f)
      onClose()
    },
  })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }

  return (
    <Dialog open={!!mode} onClose={onClose} title={t(mode === 'edit' ? 'farm.edit' : 'farm.create')}>
      <form onSubmit={submit} className="space-y-3">
        <div>
          <label className="label" htmlFor="fn">{t('farm.name')}</label>
          <input id="fn" className="input" required value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div>
          <label className="label" htmlFor="fa">{t('farm.address')}</label>
          <input id="fa" className="input" value={address} onChange={(e) => setAddress(e.target.value)} />
        </div>
        {!farm && (
          <fieldset className="space-y-3 rounded-lg border border-slate-200 p-3">
            <legend className="px-1 text-sm font-medium">{t('farm.adminAccount')}</legend>
            <div>
              <label className="label" htmlFor="fu">{t('login.username')}</label>
              <input id="fu" className="input" required minLength={3} maxLength={64} autoComplete="off" value={username} onChange={(e) => setUsername(e.target.value)} />
            </div>
            <div>
              <label className="label" htmlFor="fp">{t('login.password')}</label>
              <input id="fp" className="input" type="password" required minLength={8} maxLength={72} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
            </div>
          </fieldset>
        )}
        {m.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: m.error.message })}</p>}
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  )
}
