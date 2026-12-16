import { useEffect, useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Farm, Role, User } from '../api/types'
import { Dialog } from '../components/Dialog'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { useMe } from '../components/useMe'
import { errorText } from '../format'
import { useLive } from '../live/store'
import { Devices } from './Devices'

/** Accounts: superadmins see every farm's, a farm admin only its own farm's; superadmins also the devices. Farms are created on the overview page. */
export function Admin() {
  const { t } = useTranslation()
  const { me, isSuper, canWrite } = useMe()
  const farms = useQuery({ queryKey: ['farms'], queryFn: api.farms, enabled: isSuper })
  if (!canWrite) return <p className="card text-slate-500">{t('apiError.forbidden')}</p>
  const farmName = (id: number | null) => (id == null ? '—' : farms.data?.items.find((x) => x.id === id)?.name ?? me?.farm?.name ?? `#${id}`)
  return (
    <div className="space-y-8">
      <h1 className="text-xl font-bold">{t('nav.admin')}</h1>
      {isSuper && <Farms farms={farms.data?.items ?? []} />}
      <Telegram />
      <Users isSuper={isSuper} myId={me?.id} farms={farms.data?.items ?? []} farmName={farmName} />
      {isSuper && <Devices />}
      {isSuper && <Link to="/products" className="card flex items-center justify-between font-semibold hover:border-emerald-400">{t('nav.products')}<span aria-hidden>→</span></Link>}
    </div>
  )
}

function Farms({ farms }: { farms: Farm[] }) {
  const { t } = useTranslation()
  const setFarmId = useLive((s) => s.setFarmId)
  const [dialog, setDialog] = useState<Farm | 'new' | null>(null)
  return (
    <section className="space-y-3">
      <div className="flex items-center gap-2">
        <h2 className="text-lg font-semibold">{t('farm.title')}</h2>
        <button className="btn-primary ml-auto" onClick={() => setDialog('new')}>+ {t('farm.create')}</button>
      </div>
      {farms.length === 0 && <p className="card text-slate-500">{t('farm.empty')}</p>}
      <ul className="card divide-y divide-slate-100 p-0 empty:hidden">
        {farms.map((f) => (
          <li key={f.id} className="flex items-center gap-3 p-4">
            <div className="min-w-0 flex-1">
              <p className="font-semibold">{f.name}</p>
              {f.address && <p className="text-sm text-slate-500">{f.address}</p>}
            </div>
            <button className="btn-ghost" onClick={() => setDialog(f)}>{t('common.edit')}</button>
          </li>
        ))}
      </ul>
      <FarmDialog mode={dialog === null ? null : dialog === 'new' ? 'create' : 'edit'} farm={dialog && dialog !== 'new' ? dialog : undefined}
        onClose={() => setDialog(null)} onSaved={(f) => setFarmId(f.id)} />
    </section>
  )
}

/** Each user links their own Telegram once (Start in the bot); the bot then messages them their farm's new alarms. */
function Telegram() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { me, isSuper } = useMe()
  const bot = me?.telegram_bot ?? ''
  const linked = !!me?.telegram_linked
  // Fetched ahead so the button is a plain link: a window opened after an await is popup-blocked on phones.
  const link = useQuery({ queryKey: ['telegramLink'], queryFn: api.telegramLink, enabled: !!bot && !linked, staleTime: 5 * 60_000 })
  const [waiting, setWaiting] = useState(false)
  useEffect(() => { // linking happens in Telegram: poll /me until it shows up
    if (!waiting || linked) return
    const poll = setInterval(() => qc.invalidateQueries({ queryKey: ['me'] }), 3000)
    const stop = setTimeout(() => setWaiting(false), 3 * 60_000)
    return () => { clearInterval(poll); clearTimeout(stop) }
  }, [waiting, linked, qc])
  const test = useMutation({ mutationFn: api.telegramTest })
  const unlink = useMutation({
    mutationFn: api.telegramUnlink,
    onSuccess: () => { setWaiting(false); qc.removeQueries({ queryKey: ['telegramLink'] }); qc.invalidateQueries({ queryKey: ['me'] }) },
  })
  if (!bot) return null
  const err = link.error ?? test.error ?? unlink.error
  return (
    <section className="space-y-3">
      <h2 className="text-lg font-semibold">{t('telegram.title')}</h2>
      <div className="card space-y-3">
        {linked ? (
          <>
            <p role="status" className="text-emerald-800">{t(isSuper ? 'telegram.linkedSuper' : 'telegram.linked', { bot })}</p>
            <div className="flex flex-wrap items-center gap-2">
              <button className="btn-ghost" disabled={test.isPending} onClick={() => test.mutate()}>{t('telegram.test')}</button>
              <button className="btn-ghost text-red-700" disabled={unlink.isPending} onClick={() => { test.reset(); unlink.mutate() }}>{t('telegram.unlink')}</button>
              {test.isSuccess && <span role="status" className="text-sm text-emerald-700">{t('telegram.sent')}</span>}
            </div>
          </>
        ) : (
          <>
            <p>{t('telegram.intro', { bot })}</p>
            <a className={`btn-primary inline-flex ${link.data ? '' : 'pointer-events-none opacity-50'}`} href={link.data?.url} target="_blank" rel="noopener noreferrer"
              aria-disabled={!link.data} onClick={() => setWaiting(true)}>{t('telegram.connect')}</a>
            <p className="text-sm text-slate-500">{waiting ? t('telegram.waiting') : t('telegram.connectHint')}</p>
          </>
        )}
        {err && <p role="alert" className="text-sm text-red-600">{errorText(t, err)}</p>}
      </div>
    </section>
  )
}

function Users({ isSuper, myId, farms, farmName }: {
  isSuper: boolean; myId?: number; farms: Farm[]; farmName: (id: number | null) => string
}) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const users = useQuery({ queryKey: ['users'], queryFn: api.users })
  const [adding, setAdding] = useState(false)
  const [resetting, setResetting] = useState<User | null>(null)
  const [deleting, setDeleting] = useState<User | null>(null)
  const del = useMutation({
    mutationFn: (id: number) => api.deleteUser(id),
    onSettled: () => qc.invalidateQueries({ queryKey: ['users'] }),
  })
  return (
    <section className="space-y-3">
      <div className="flex items-end">
        <h2 className="text-lg font-semibold">{t('admin.users')}</h2>
        <button className="btn-primary ml-auto" onClick={() => setAdding(true)}>+ {t('admin.addUser')}</button>
      </div>
      {del.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, del.error)}</p>}
      <ul className="card divide-y divide-slate-100 p-0">
        {users.data?.items.map((u) => (
          <li key={u.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 p-4">
            <div className="min-w-0 flex-1">
              <p className="font-semibold">{u.username}</p>
              <p className="text-sm text-slate-500">{t(`admin.roles.${u.role}`)}{isSuper && u.farm_id != null ? ` · ${farmName(u.farm_id)}` : ''}</p>
            </div>
            <div className="flex gap-2">
              <button className="btn-ghost" onClick={() => setResetting(u)}>{t('admin.setPassword')}</button>
              {u.id !== myId && <button className="btn-ghost text-red-700" onClick={() => setDeleting(u)}>{t('common.delete')}</button>}
            </div>
          </li>
        ))}
      </ul>
      <UserDialog open={adding} isSuper={isSuper} farms={farms} onClose={() => setAdding(false)} />
      <PasswordDialog user={resetting} onClose={() => setResetting(null)} />
      <ConfirmDialog open={!!deleting} danger title={t('admin.deleteConfirm', { name: deleting?.username })}
        onClose={() => setDeleting(null)} onConfirm={() => deleting && del.mutate(deleting.id)} />
    </section>
  )
}

function UserDialog({ open, isSuper, farms, onClose }: { open: boolean; isSuper: boolean; farms: Farm[]; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [role, setRole] = useState<Role>('member')
  const [farmId, setFarmId] = useState('')
  const roles: Role[] = isSuper ? ['member', 'admin', 'superadmin'] : ['member', 'admin']
  // Farm admins: the server puts the user in their own farm.
  const needFarm = isSuper && role !== 'superadmin'
  const m = useMutation({
    mutationFn: () => api.createUser({ username: username.trim(), password, role, farm_id: needFarm ? Number(farmId) : null }),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['users'] })
      setUsername(''); setPassword('')
      onClose()
    },
  })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }
  return (
    <Dialog open={open} onClose={onClose} title={t('admin.addUser')}>
      <form onSubmit={submit} className="space-y-3">
        <div>
          <label className="label" htmlFor="uu">{t('login.username')}</label>
          <input id="uu" className="input" required minLength={3} maxLength={64} autoComplete="off" value={username} onChange={(e) => setUsername(e.target.value)} />
        </div>
        <div>
          <label className="label" htmlFor="up">{t('login.password')}</label>
          <input id="up" className="input" type="password" required minLength={8} maxLength={72} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </div>
        <div>
          <label className="label" htmlFor="ur">{t('admin.role')}</label>
          <select id="ur" className="input" value={role} onChange={(e) => setRole(e.target.value as Role)}>
            {roles.map((r) => <option key={r} value={r}>{t(`admin.roles.${r}`)}</option>)}
          </select>
        </div>
        {needFarm && (
          <div>
            <label className="label" htmlFor="ut">{t('admin.farm')}</label>
            <select id="ut" className="input" required value={farmId} onChange={(e) => setFarmId(e.target.value)}>
              <option value="" disabled>{t('admin.pickFarm')}</option>
              {farms.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
            </select>
          </div>
        )}
        {m.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, m.error)}</p>}
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  )
}

function PasswordDialog({ user, onClose }: { user: User | null; onClose: () => void }) {
  const { t } = useTranslation()
  const [password, setPassword] = useState('')
  const m = useMutation({
    mutationFn: () => api.setPassword(user!.id, password),
    onSuccess: () => { setPassword(''); onClose() },
  })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }
  return (
    <Dialog open={!!user} onClose={onClose} title={t('admin.setPasswordFor', { name: user?.username })}>
      <form onSubmit={submit} className="space-y-3">
        <div>
          <label className="label" htmlFor="np">{t('admin.newPassword')}</label>
          <input id="np" className="input" type="password" required minLength={8} maxLength={72} autoComplete="new-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </div>
        {m.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, m.error)}</p>}
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending}>{t('common.save')}</button>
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
        {m.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, m.error)}</p>}
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  )
}
