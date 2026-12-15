import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import { Dialog } from '../components/Dialog'
import { useMe } from '../components/useMe'

/** Superadmin, on the admin page: devices registered before shipping (id + product + farm). Registering creates the cluster. */
export function Devices() {
  const { t } = useTranslation()
  const { isSuper } = useMe()
  const devices = useQuery({ queryKey: ['devices'], queryFn: api.devices, enabled: isSuper })
  const [adding, setAdding] = useState(false)
  if (!isSuper) return <p className="card text-slate-500">{t('apiError.forbidden')}</p>
  return (
    <section className="space-y-3">
      <div className="flex items-center gap-2">
        <h2 className="text-lg font-semibold">{t('device.title')}</h2>
        <button className="btn-primary ml-auto" onClick={() => setAdding(true)}>+ {t('device.register')}</button>
      </div>
      <p className="text-sm text-slate-500">{t('device.hint')}</p>
      {devices.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: devices.error.message })}</p>}
      {devices.data?.items.length === 0 && <p className="card text-slate-500">{t('device.empty')}</p>}
      <ul className="card divide-y divide-slate-100 p-0 empty:hidden">
        {devices.data?.items.map((d) => (
          <li key={d.id} className="flex items-start gap-3 p-4">
            <span className={`mt-1.5 h-2.5 w-2.5 shrink-0 rounded-full ${d.online ? 'bg-emerald-500' : 'bg-slate-300'}`} aria-hidden />
            <div className="min-w-0 flex-1">
              <p className="font-semibold">
                {d.cluster_id ? <Link className="text-emerald-800 hover:underline" to={`/clusters/${d.cluster_id}`}>{d.cluster_name}</Link> : d.id}
              </p>
              <p className="text-sm text-slate-500"><span className="font-mono">{d.id}</span> · {d.product_name ?? '—'} · {d.farm_name ?? t('device.unassigned')}</p>
              <p className="text-sm text-slate-500">
                {d.online ? t('cluster.online') : d.last_seen ? `${t('cluster.offline')} · ${new Date(d.last_seen).toLocaleString('vi-VN')}` : t('device.neverSeen')}
                {d.fw_version && ` · FW ${d.fw_version}`}
              </p>
            </div>
          </li>
        ))}
      </ul>
      <RegisterDialog open={adding} onClose={() => setAdding(false)} />
    </section>
  )
}

function RegisterDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const products = useQuery({ queryKey: ['products'], queryFn: api.products, enabled: open })
  const farms = useQuery({ queryKey: ['farms'], queryFn: api.farms, enabled: open })
  const [id, setId] = useState('')
  const [name, setName] = useState('')
  const [productId, setProductId] = useState('')
  const [farmId, setFarmId] = useState('')
  const [greenhouses, setGreenhouses] = useState(5)
  useEffect(() => { if (open) { setId(''); setName(''); setGreenhouses(5) } }, [open])
  const m = useMutation({
    mutationFn: () => api.registerDevice({ id: id.trim(), product_id: Number(productId), farm_id: Number(farmId), greenhouses, name: name.trim() }),
    onSuccess: (c) => {
      qc.invalidateQueries({ queryKey: ['devices'] })
      qc.invalidateQueries({ queryKey: ['overview', c.farm_id] })
      onClose()
    },
  })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }
  return (
    <Dialog open={open} onClose={onClose} title={t('device.register')}>
      <form onSubmit={submit} className="space-y-3">
        <div>
          <label className="label" htmlFor="di">{t('device.id')}</label>
          <input id="di" className="input font-mono" required maxLength={64} autoComplete="off" value={id} onChange={(e) => setId(e.target.value)} />
        </div>
        <div>
          <label className="label" htmlFor="dn">{t('device.name')}</label>
          <input id="dn" className="input" maxLength={80} autoComplete="off" placeholder={t('device.namePlaceholder')} value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div>
          <label className="label" htmlFor="dp">{t('device.product')}</label>
          <select id="dp" className="input" required value={productId} onChange={(e) => setProductId(e.target.value)}>
            <option value="" disabled>{t('device.pickProduct')}</option>
            {products.data?.items.map((p) => <option key={p.id} value={p.id}>{p.name} ({p.code})</option>)}
          </select>
        </div>
        <div>
          <label className="label" htmlFor="df">{t('device.farm')}</label>
          <select id="df" className="input" required value={farmId} onChange={(e) => setFarmId(e.target.value)}>
            <option value="" disabled>{t('admin.pickFarm')}</option>
            {farms.data?.items.map((f) => <option key={f.id} value={f.id}>{f.name}</option>)}
          </select>
        </div>
        <div>
          <label className="label" htmlFor="dg">{t('device.greenhouses')}</label>
          <select id="dg" className="input" value={greenhouses} onChange={(e) => setGreenhouses(Number(e.target.value))}>
            {[1, 2, 3, 4, 5].map((n) => <option key={n} value={n}>{n}</option>)}
          </select>
        </div>
        <p className="text-sm text-slate-500">{t('device.registerHint')}</p>
        {m.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: m.error.message })}</p>}
        <div className="grid grid-cols-2 gap-2 pt-2 sm:flex sm:justify-end">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending}>{t('device.register')}</button>
        </div>
      </form>
    </Dialog>
  )
}
