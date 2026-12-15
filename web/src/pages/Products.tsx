import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api, type ProductBody } from '../api/client'
import type { Component, Product } from '../api/types'
import { Dialog } from '../components/Dialog'
import { NumberInput } from '../components/NumberInput'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { useMe } from '../components/useMe'

/** Superadmin: the smartfarm kits Ferti sells (catalog, components, current firmware file). */
export function Products() {
  const { t } = useTranslation()
  const { isSuper } = useMe()
  const qc = useQueryClient()
  const products = useQuery({ queryKey: ['products'], queryFn: api.products, enabled: isSuper })
  const [editing, setEditing] = useState<Product | 'new' | null>(null)
  const [deleting, setDeleting] = useState<Product | null>(null)
  const del = useMutation({
    mutationFn: (id: number) => api.deleteProduct(id),
    onSettled: () => qc.invalidateQueries({ queryKey: ['products'] }),
  })
  if (!isSuper) return <p className="card text-slate-500">{t('apiError.forbidden')}</p>
  return (
    <section className="space-y-3">
      <div className="flex items-end">
        <h1 className="text-lg font-semibold">{t('product.title')}</h1>
        <button className="btn-primary ml-auto" onClick={() => setEditing('new')}>+ {t('product.add')}</button>
      </div>
      {del.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: del.error.message })}</p>}
      {products.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: products.error.message })}</p>}
      <ul className="grid gap-4 md:grid-cols-2">
        {products.data?.items.map((p) => (
          <li key={p.id} className="card space-y-2">
            <div className="flex items-start gap-2">
              <div className="min-w-0">
                <p className="font-semibold">{p.name}</p>
                <p className="text-xs text-slate-500">{p.code}{p.fw_version && ` · firmware ${p.fw_version}`}</p>
              </div>
              <button className="btn-ghost ml-auto" onClick={() => setEditing(p)}>{t('common.edit')}</button>
              <button className="btn-ghost text-red-700" onClick={() => setDeleting(p)}>{t('common.delete')}</button>
            </div>
            {p.description && <p className="text-sm text-slate-600">{p.description}</p>}
            {p.components.length > 0 && (
              <ul className="text-sm text-slate-600">
                {p.components.map((c, i) => <li key={i}>{c.qty} × {c.name}</li>)}
              </ul>
            )}
            <Firmware product={p} />
          </li>
        ))}
        {products.data?.items.length === 0 && <li className="card text-slate-500">{t('product.empty')}</li>}
      </ul>
      <ProductDialog product={editing} onClose={() => setEditing(null)} />
      <ConfirmDialog open={!!deleting} danger title={t('product.deleteConfirm', { name: deleting?.name })}
        onClose={() => setDeleting(null)} onConfirm={() => deleting && del.mutate(deleting.id)} />
    </section>
  )
}

function Firmware({ product }: { product: Product }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const input = useRef<HTMLInputElement>(null)
  const up = useMutation({
    mutationFn: (f: File) => api.uploadFirmware(product.id, f),
    onSettled: () => qc.invalidateQueries({ queryKey: ['products'] }),
  })
  return (
    <div className="flex flex-wrap items-center gap-2 border-t border-slate-100 pt-2 text-sm">
      {product.firmware_filename
        ? <a className="text-emerald-700 hover:underline" href={api.firmwareUrl(product.id)}>
            {product.firmware_filename} ({Math.ceil((product.firmware_size ?? 0) / 1024)} KB)
          </a>
        : <span className="text-slate-500">{t('product.noFirmware')}</span>}
      {product.firmware_uploaded_at && <span className="text-xs text-slate-500">{new Date(product.firmware_uploaded_at).toLocaleString('vi-VN')}</span>}
      <input ref={input} type="file" className="hidden" aria-label={t('product.upload')}
        onChange={(e) => { const f = e.target.files?.[0]; if (f) up.mutate(f); e.target.value = '' }} />
      <button className="btn-ghost ml-auto" disabled={up.isPending} onClick={() => input.current?.click()}>
        {up.isPending ? t('product.uploading') : t('product.upload')}
      </button>
      {up.isError && <p role="alert" className="w-full text-red-600">{t('common.error', { msg: up.error.message })}</p>}
    </div>
  )
}

function ProductDialog({ product, onClose }: { product: Product | 'new' | null; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [f, setF] = useState<ProductBody>({ code: '', name: '', description: '', fw_version: '', components: [] })
  useEffect(() => {
    if (!product) return
    const p = product === 'new' ? null : product
    setF({ code: p?.code ?? '', name: p?.name ?? '', description: p?.description ?? '', fw_version: p?.fw_version ?? '', components: p?.components ?? [] })
  }, [product])
  const m = useMutation({
    mutationFn: () => (product && product !== 'new' ? api.updateProduct(product.id, f) : api.createProduct(f)),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['products'] }); onClose() },
  })
  const setComp = (i: number, c: Partial<Component>) => setF({ ...f, components: f.components.map((x, j) => (j === i ? { ...x, ...c } : x)) })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }
  return (
    <Dialog open={!!product} onClose={onClose} title={t(product === 'new' ? 'product.add' : 'product.edit')}>
      <form onSubmit={submit} className="space-y-3">
        <div className="grid grid-cols-2 gap-3">
          <div>
            <label className="label" htmlFor="pc">{t('product.code')}</label>
            <input id="pc" className="input" required maxLength={64} value={f.code} onChange={(e) => setF({ ...f, code: e.target.value })} />
          </div>
          <div>
            <label className="label" htmlFor="pv">{t('product.fwVersion')}</label>
            <input id="pv" className="input" maxLength={64} value={f.fw_version} onChange={(e) => setF({ ...f, fw_version: e.target.value })} />
          </div>
        </div>
        <div>
          <label className="label" htmlFor="pn">{t('product.name')}</label>
          <input id="pn" className="input" required maxLength={120} value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} />
        </div>
        <div>
          <label className="label" htmlFor="pd">{t('product.description')}</label>
          <textarea id="pd" className="input" rows={2} maxLength={2000} value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} />
        </div>
        <fieldset className="space-y-2">
          <legend className="label">{t('product.components')}</legend>
          {f.components.map((c, i) => (
            <div key={i} className="flex gap-2">
              <NumberInput className="input w-20" min={1} max={10000} required aria-label={t('product.qty')} value={c.qty}
                onChange={(e) => setComp(i, { qty: Number(e.target.value) })} />
              <input className="input" required maxLength={120} aria-label={t('product.componentName')} placeholder={t('product.componentName')} value={c.name}
                onChange={(e) => setComp(i, { name: e.target.value })} />
              <button type="button" className="btn-ghost text-red-700" aria-label={t('common.delete')}
                onClick={() => setF({ ...f, components: f.components.filter((_, j) => j !== i) })}>✕</button>
            </div>
          ))}
          <button type="button" className="btn-ghost" onClick={() => setF({ ...f, components: [...f.components, { name: '', qty: 1 }] })}>
            + {t('product.addComponent')}
          </button>
        </fieldset>
        {m.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: m.error.message })}</p>}
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  )
}
