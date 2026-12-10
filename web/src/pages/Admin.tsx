import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Role, Tenant, User } from '../api/types'
import { Dialog } from '../components/Dialog'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { useMe } from '../components/useMe'

/** Superadmin: tenants (nhà vườn) + every account. Tenant admin: the accounts of its own tenant. */
export function Admin() {
  const { t } = useTranslation()
  const { me, isSuper, canWrite } = useMe()
  const tenants = useQuery({ queryKey: ['tenants'], queryFn: api.tenants, enabled: isSuper })
  if (!canWrite) return <p className="card text-slate-500">{t('apiError.forbidden')}</p>
  const tenantName = (id: number | null) => (id == null ? '—' : tenants.data?.items.find((x) => x.id === id)?.name ?? me?.tenant?.name ?? `#${id}`)
  return (
    <div className="space-y-6">
      {isSuper && <Tenants tenants={tenants.data?.items ?? []} />}
      <Users isSuper={isSuper} myId={me?.id} tenants={tenants.data?.items ?? []} tenantName={tenantName} />
    </div>
  )
}

function Tenants({ tenants }: { tenants: Tenant[] }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const farms = useQuery({ queryKey: ['farms'], queryFn: api.farms })
  const [name, setName] = useState('')
  const m = useMutation({
    mutationFn: () => api.createTenant(name.trim()),
    onSuccess: () => { setName(''); qc.invalidateQueries({ queryKey: ['tenants'] }) },
  })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }
  return (
    <section className="space-y-3">
      <h2 className="text-lg font-semibold">{t('admin.tenants')}</h2>
      <p className="text-sm text-slate-500">{t('admin.tenantsHint')}</p>
      <ul className="card divide-y divide-slate-100 p-0">
        {tenants.map((x) => (
          <li key={x.id} className="px-4 py-3">
            <p className="font-medium">{x.name}</p>
            <p className="text-sm text-slate-500">
              {farms.data?.items.filter((f) => f.tenant_id === x.id).map((f) => f.name).join(', ') || t('admin.noFarms')}
            </p>
          </li>
        ))}
        {tenants.length === 0 && <li className="px-4 py-3 text-slate-500">{t('admin.noTenants')}</li>}
      </ul>
      <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
        <div className="min-w-48 flex-1 sm:flex-none">
          <label className="label" htmlFor="tn">{t('admin.tenantName')}</label>
          <input id="tn" className="input" required value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <button className="btn-primary" disabled={m.isPending}>+ {t('admin.addTenant')}</button>
        {m.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: m.error.message })}</p>}
      </form>
    </section>
  )
}

function Users({ isSuper, myId, tenants, tenantName }: {
  isSuper: boolean; myId?: number; tenants: Tenant[]; tenantName: (id: number | null) => string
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
      {del.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: del.error.message })}</p>}
      <div className="card overflow-x-auto p-0">
        <table className="w-full text-left text-sm">
          <thead className="bg-slate-50 text-xs text-slate-500">
            <tr>
              <th className="px-3 py-2">{t('login.username')}</th><th className="px-3">{t('admin.role')}</th>
              {isSuper && <th className="px-3">{t('admin.tenant')}</th>}<th className="px-3" />
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100">
            {users.data?.items.map((u) => (
              <tr key={u.id}>
                <td className="px-3 py-2 font-medium">{u.username}</td>
                <td className="px-3">{t(`admin.roles.${u.role}`)}</td>
                {isSuper && <td className="px-3">{tenantName(u.tenant_id)}</td>}
                <td className="px-3 text-right">
                  <button className="btn-ghost py-1" onClick={() => setResetting(u)}>{t('admin.setPassword')}</button>
                  {u.id !== myId && <button className="btn-ghost py-1 text-red-700" onClick={() => setDeleting(u)}>{t('common.delete')}</button>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <UserDialog open={adding} isSuper={isSuper} tenants={tenants} onClose={() => setAdding(false)} />
      <PasswordDialog user={resetting} onClose={() => setResetting(null)} />
      <ConfirmDialog open={!!deleting} danger title={t('admin.deleteConfirm', { name: deleting?.username })}
        onClose={() => setDeleting(null)} onConfirm={() => deleting && del.mutate(deleting.id)} />
    </section>
  )
}

function UserDialog({ open, isSuper, tenants, onClose }: { open: boolean; isSuper: boolean; tenants: Tenant[]; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [role, setRole] = useState<Role>('member')
  const [tenantId, setTenantId] = useState('')
  const roles: Role[] = isSuper ? ['member', 'admin', 'superadmin'] : ['member', 'admin']
  // Tenant admins: the server puts the user in their own tenant.
  const needTenant = isSuper && role !== 'superadmin'
  const m = useMutation({
    mutationFn: () => api.createUser({ username: username.trim(), password, role, tenant_id: needTenant ? Number(tenantId) : null }),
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
        {needTenant && (
          <div>
            <label className="label" htmlFor="ut">{t('admin.tenant')}</label>
            <select id="ut" className="input" required value={tenantId} onChange={(e) => setTenantId(e.target.value)}>
              <option value="" disabled>{t('admin.pickTenant')}</option>
              {tenants.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
            </select>
          </div>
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
        {m.isError && <p role="alert" className="text-sm text-red-600">{t('common.error', { msg: m.error.message })}</p>}
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending}>{t('common.save')}</button>
        </div>
      </form>
    </Dialog>
  )
}
