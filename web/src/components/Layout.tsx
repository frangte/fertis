import { NavLink, Outlet, useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import { useLiveConnection } from '../live/ws'
import { useLive } from '../live/store'

const nav = [
  { to: '/', key: 'overview', icon: '▦' },
  { to: '/schedule', key: 'schedule', icon: '◷' },
  { to: '/recipes', key: 'recipes', icon: '⚗\uFE0E' },
  { to: '/jobs', key: 'jobs', icon: '☰' },
  { to: '/alarms', key: 'alarms', icon: '⚠\uFE0E' },
]

export function Layout() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const ws = useLive((s) => s.wsStatus)
  useLiveConnection(qc)

  const logout = async () => {
    await api.logout().catch(() => {})
    qc.clear()
    navigate('/login')
  }
  const dot = ws === 'open' ? 'bg-emerald-500' : ws === 'connecting' ? 'bg-amber-400' : 'bg-red-500'

  return (
    <div className="min-h-screen pb-16 md:pb-0">
      <header className="sticky top-0 z-10 border-b border-slate-200 bg-white/90 backdrop-blur">
        <div className="mx-auto flex max-w-7xl items-center gap-4 px-4 py-3">
          <span className="text-lg font-bold text-emerald-800">{t('app.name')}</span>
          <nav className="hidden gap-1 md:flex">
            {nav.map((n) => (
              <NavLink key={n.to} to={n.to} end={n.to === '/'}
                className={({ isActive }) => `rounded-lg px-3 py-1.5 text-sm ${isActive ? 'bg-emerald-50 font-semibold text-emerald-800' : 'text-slate-600 hover:bg-slate-100'}`}>
                {t(`nav.${n.key}`)}
              </NavLink>
            ))}
          </nav>
          <span className="ml-auto flex items-center gap-1.5 text-xs text-slate-500" role="status">
            <span className={`h-2 w-2 rounded-full ${dot}`} aria-hidden />{t(`ws.${ws}`)}
          </span>
          <button className="btn-ghost py-1" onClick={logout}>{t('nav.logout')}</button>
        </div>
      </header>
      <main className="mx-auto max-w-7xl p-4"><Outlet /></main>
      <nav className="fixed inset-x-0 bottom-0 z-10 grid grid-cols-5 border-t border-slate-200 bg-white md:hidden">
        {nav.map((n) => (
          <NavLink key={n.to} to={n.to} end={n.to === '/'}
            className={({ isActive }) => `flex flex-col items-center py-2 text-[11px] ${isActive ? 'text-emerald-700 font-semibold' : 'text-slate-500'}`}>
            <span aria-hidden className="text-base leading-none">{n.icon}</span>{t(`nav.${n.key}`)}
          </NavLink>
        ))}
      </nav>
    </div>
  )
}
