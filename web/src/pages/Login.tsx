import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api, ApiError } from '../api/client'
import { Icon } from '../components/Icon'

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
    <div className="flex min-h-dvh flex-col items-center justify-center gap-6 bg-emerald-800 p-4">
      <div className="text-center text-white">
        <h1 className="flex items-center justify-center gap-2 text-4xl font-bold"><Icon name="leaf" className="h-9 w-9 text-emerald-300" />{t('app.name')}</h1>
        <p className="mt-1 text-emerald-100">{t('app.subtitle')}</p>
      </div>
      <form onSubmit={submit} className="card w-full max-w-sm space-y-4 p-6 shadow-xl">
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
