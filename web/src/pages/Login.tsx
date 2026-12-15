import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api, ApiError } from '../api/client'

export function Login() {
  const { t } = useTranslation()
  const nav = useNavigate()
  const qc = useQueryClient()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [err, setErr] = useState('')
  const [busy, setBusy] = useState(false)

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setErr('')
    try {
      qc.setQueryData(['me'], await api.login(username, password))
      nav('/', { replace: true })
    } catch (e) {
      setErr(e instanceof ApiError && e.status === 401 ? t('login.failed') : t('common.error', { msg: (e as Error).message }))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center p-4">
      <form onSubmit={submit} className="card w-full max-w-sm space-y-4 p-6">
        <div className="pb-2 text-center">
          <h1 className="text-3xl font-bold text-emerald-800">{t('app.name')}</h1>
          <p className="text-slate-500">{t('app.subtitle')}</p>
        </div>
        <div>
          <label className="label" htmlFor="u">{t('login.username')}</label>
          <input id="u" className="input" autoComplete="username" autoCapitalize="none" required value={username} onChange={(e) => setUsername(e.target.value)} />
        </div>
        <div>
          <label className="label" htmlFor="p">{t('login.password')}</label>
          <input id="p" className="input" type="password" autoComplete="current-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
        </div>
        {err && <p role="alert" className="text-sm text-red-600">{err}</p>}
        <button className="btn-primary w-full" disabled={busy}>{t('login.submit')}</button>
      </form>
    </div>
  )
}
