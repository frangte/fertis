import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Device, Farm, OverviewCluster } from '../api/types'
import { useLive } from '../live/store'
import { useSubscription } from '../live/ws'
import { activeZone, useClusterSeries, useSeedLive } from '../live/hooks'
import { Sparkline } from '../components/Sparkline'
import { Dialog } from '../components/Dialog'
import { FarmSelect, useFarm } from '../components/FarmSelect'
import { useMe } from '../components/useMe'
import { ms, num } from '../format'

export function Overview() {
  const { t } = useTranslation()
  const { farms, list, farm, setFarmId } = useFarm()
  const [farmDialog, setFarmDialog] = useState<'create' | 'edit' | null>(null)
  const { isSuper } = useMe()

  useSubscription(farm ? { farm_id: farm.id } : null)

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end gap-2">
        <FarmSelect />
        {isSuper && farm && <button className="btn-ghost" onClick={() => setFarmDialog('edit')}>{t('farm.edit')}</button>}
        {isSuper && <button className="btn-primary" onClick={() => setFarmDialog('create')}>{t('farm.create')}</button>}
      </div>

      {farms.isSuccess && list.length === 0 && <p className="card text-slate-500">{t(isSuper ? 'farm.empty' : 'farm.emptyTenant')}</p>}
      {farm && <ClusterGrid farmId={farm.id} />}
      {isSuper && <Pending farms={list} defaultFarmId={farm?.id} />}

      <FarmDialog mode={farmDialog} farm={farmDialog === 'edit' ? farm : undefined}
        onClose={() => setFarmDialog(null)} onSaved={(f) => setFarmId(f.id)} />
    </div>
  )
}

function ClusterGrid({ farmId }: { farmId: number }) {
  const { t } = useTranslation()
  const ov = useQuery({ queryKey: ['overview', farmId], queryFn: () => api.overview(farmId) })
  if (ov.isPending) return <p className="text-slate-500">{t('common.loading')}</p>
  if (ov.isError) return <p className="text-red-600">{t('common.error', { msg: ov.error.message })}</p>
  return (
    <section>
      <h2 className="mb-3 text-lg font-semibold">{t('overview.clusters')}</h2>
      {ov.data.clusters.length === 0
        ? <p className="card text-slate-500">{t('overview.noClusters')}</p>
        : <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
            {ov.data.clusters.map((c) => <ClusterCard key={c.cluster.id} item={c} />)}
          </div>}
    </section>
  )
}

function ClusterCard({ item }: { item: OverviewCluster }) {
  const { t } = useTranslation()
  const { cluster } = item
  useSeedLive(cluster.id, item.live)
  const live = useLive((s) => s.live[cluster.id]) ?? item.live
  const lat = useLive((s) => s.latency[cluster.id])
  const points = useClusterSeries(cluster.id)
  const tel = live.telemetry
  const zone = activeZone(tel?.b8_relays) ?? item.active_greenhouse_no
  const zoneName = zone ? cluster.greenhouses.find((g) => g.no === zone)?.name ?? `#${zone}` : null

  return (
    <Link to={`/clusters/${cluster.id}`} className="card block space-y-3 hover:border-emerald-400">
      <div className="flex items-start justify-between gap-2">
        <div>
          <h3 className="font-semibold">{cluster.name}</h3>
          <p className="text-xs text-slate-500">{cluster.device_id}</p>
        </div>
        <span className={`rounded-full px-2 py-0.5 text-xs font-medium ${live.online ? 'bg-emerald-100 text-emerald-800' : 'bg-slate-200 text-slate-600'}`}>
          {live.online ? t('cluster.online') : t('cluster.offline')}
        </span>
      </div>
      {live.fault && (
        <p className="rounded-lg bg-red-50 px-2 py-1 text-sm font-medium text-red-700">{t('cluster.fault')}: {live.fault.code}</p>
      )}
      <dl className="grid grid-cols-2 gap-x-3 gap-y-1 text-sm">
        <dt className="text-slate-500">{t('cluster.mode')}</dt><dd>{live.mode ? t(`mode.${live.mode}`) : '—'}</dd>
        <dt className="text-slate-500">{t('cluster.state')}</dt>
        <dd className={live.state === 'FAULT' ? 'font-semibold text-red-700' : ''}>{live.state ? t(`state.${live.state}`, live.state) : '—'}</dd>
        <dt className="text-slate-500">{t('cluster.active')}</dt><dd>{zoneName ?? '—'}</dd>
        <dt className="text-slate-500">{t('cluster.alarms')}</dt>
        <dd className={item.open_alarms ? 'font-semibold text-red-700' : ''}>{item.open_alarms}</dd>
        <dt className="text-slate-500">{t('cluster.latency')}</dt><dd>{ms(lat?.e2e ?? live.latency_ms)}</dd>
      </dl>
      <div className="space-y-1">
        <SparkRow label={`${t('cluster.pressure')} (bar)`} value={num(tel?.pressure_bar)} points={points} field="pressure_bar" color="#2563eb" />
        <SparkRow label={`${t('cluster.ec')} (mS/cm)`} value={num(tel?.ec)} points={points} field="ec" color="#059669" />
        <SparkRow label={t('cluster.ph')} value={num(tel?.ph)} points={points} field="ph" color="#d97706" />
      </div>
    </Link>
  )
}

function SparkRow(props: { label: string; value: string; points: ReturnType<typeof useClusterSeries>; field: 'pressure_bar' | 'ec' | 'ph'; color: string }) {
  return (
    <div className="grid grid-cols-[7rem_3.5rem_1fr] items-center gap-2 text-xs">
      <span className="truncate text-slate-500">{props.label}</span>
      <span className="text-right font-mono tabular-nums">{props.value}</span>
      <Sparkline points={props.points} field={props.field} color={props.color} />
    </div>
  )
}

function Pending({ farms, defaultFarmId }: { farms: Farm[]; defaultFarmId?: number }) {
  const { t } = useTranslation()
  const setPending = useLive((s) => s.setPending)
  const pending = useLive((s) => s.pending)
  const q = useQuery({ queryKey: ['pending'], queryFn: api.pendingDevices })
  useEffect(() => { if (q.data) setPending(q.data.items) }, [q.data, setPending])
  const [assigning, setAssigning] = useState<Device | null>(null)
  const devices = Object.values(pending).sort((a, b) => a.id.localeCompare(b.id))

  return (
    <section>
      <h2 className="mb-3 text-lg font-semibold">{t('pending.title')} <span className="text-slate-400">({devices.length})</span></h2>
      {devices.length === 0
        ? <p className="card text-slate-500">{t('pending.empty')}</p>
        : <ul className="card divide-y divide-slate-100 p-0">
            {devices.map((d) => (
              <li key={d.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3">
                <span className={`h-2 w-2 rounded-full ${d.online ? 'bg-emerald-500' : 'bg-slate-300'}`} aria-label={d.online ? t('cluster.online') : t('cluster.offline')} />
                <span className="font-mono font-medium">{d.id}</span>
                <span className="text-xs text-slate-500">{t('pending.model')}: {d.model} · {t('pending.fw')}: {d.fw_version}</span>
                <span className="text-xs text-slate-500">{t('pending.firstSeen')}: {new Date(d.first_seen).toLocaleString('vi-VN')}</span>
                <button className="btn-primary ml-auto py-1" disabled={farms.length === 0} onClick={() => setAssigning(d)}>{t('pending.assign')}</button>
              </li>
            ))}
          </ul>}
      <AssignDialog device={assigning} farms={farms} defaultFarmId={defaultFarmId} onClose={() => setAssigning(null)} />
    </section>
  )
}

function AssignDialog({ device, farms, defaultFarmId, onClose }: { device: Device | null; farms: Farm[]; defaultFarmId?: number; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const removePending = useLive((s) => s.removePending)
  const [farmId, setFarmId] = useState(0)
  const [name, setName] = useState('')
  const [names, setNames] = useState<string[]>([])

  useEffect(() => {
    if (!device) return
    setFarmId(defaultFarmId ?? farms[0]?.id ?? 0)
    setName(device.id)
    setNames(Array.from({ length: device.greenhouses || 5 }, (_, i) => `Nhà ${i + 1}`))
  }, [device, defaultFarmId, farms])

  const m = useMutation({
    mutationFn: () => api.assign(device!.id, { farm_id: farmId, cluster_name: name.trim(), greenhouse_names: names.map((n) => n.trim()) }),
    onSuccess: () => {
      removePending(device!.id)
      qc.invalidateQueries({ queryKey: ['overview'] })
      qc.invalidateQueries({ queryKey: ['pending'] })
      onClose()
    },
  })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }

  return (
    <Dialog open={!!device} onClose={onClose} title={t('pending.dialogTitle', { id: device?.id })}>
      <form onSubmit={submit} className="space-y-3">
        <div>
          <label className="label" htmlFor="af">{t('farm.select')}</label>
          <select id="af" className="input" value={farmId} onChange={(e) => setFarmId(Number(e.target.value))}>
            {farms.map((f) => <option key={f.id} value={f.id}>{f.name}{f.tenant_id ? '' : ` · ${t('farm.unassigned')}`}</option>)}
          </select>
        </div>
        <div>
          <label className="label" htmlFor="cn">{t('pending.clusterName')}</label>
          <input id="cn" className="input" required value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        {names.map((n, i) => (
          <div key={i}>
            <label className="label" htmlFor={`gh${i}`}>{t('pending.greenhouseName', { n: i + 1 })}</label>
            <input id={`gh${i}`} className="input" required value={n}
              onChange={(e) => setNames(names.map((x, j) => (j === i ? e.target.value : x)))} />
          </div>
        ))}
        {m.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: m.error.message })}</p>}
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending || !farmId}>{t('pending.submit')}</button>
        </div>
      </form>
    </Dialog>
  )
}

function FarmDialog({ mode, farm, onClose, onSaved }: { mode: 'create' | 'edit' | null; farm?: Farm; onClose: () => void; onSaved: (f: Farm) => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const [address, setAddress] = useState('')
  const [pumps, setPumps] = useState(2)
  const [tenantId, setTenantId] = useState('')
  const tenants = useQuery({ queryKey: ['tenants'], queryFn: api.tenants, enabled: !!mode })

  useEffect(() => {
    if (!mode) return
    setName(farm?.name ?? '')
    setAddress(farm?.address ?? '')
    setPumps(farm?.max_concurrent_pumps ?? 2)
    setTenantId(farm?.tenant_id ? String(farm.tenant_id) : '')
  }, [mode, farm])

  const m = useMutation({
    mutationFn: () => {
      const body = { name: name.trim(), address: address.trim(), max_concurrent_pumps: pumps, tenant_id: tenantId ? Number(tenantId) : undefined }
      return farm ? api.updateFarm(farm.id, body) : api.createFarm(body)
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
        <div>
          <label className="label" htmlFor="fp">{t('farm.maxPumps')}</label>
          <input id="fp" className="input" type="number" min={1} max={100} required value={pumps}
            onChange={(e) => setPumps(Number(e.target.value))} />
        </div>
        <div>
          <label className="label" htmlFor="ft">{t('admin.tenant')}</label>
          <select id="ft" className="input" value={tenantId} onChange={(e) => setTenantId(e.target.value)}>
            <option value="" disabled={!!farm?.tenant_id}>{t('admin.noTenant')}</option>
            {tenants.data?.items.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
          </select>
        </div>
        {m.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: m.error.message })}</p>}
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  )
}
