import { NavLink, Outlet, useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import { useLiveConnection } from '../live/ws'
import { useLive } from '../live/store'
import { AlarmNotifier } from './AlarmNotifier'
import { useMe } from './useMe'

const allNav = [
  { to: '/', key: 'overview', icon: '▦' },
  { to: '/schedule', key: 'schedule', icon: '◷' },
  { to: '/recipes', key: 'recipes', icon: '⚗\uFE0E' },
  { to: '/jobs', key: 'jobs', icon: '☰' },
  { to: '/alarms', key: 'alarms', icon: '⚠\uFE0E' },
  { to: '/admin', key: 'admin', icon: '⚙\uFE0E' },
  { to: '/products', key: 'products', icon: '◫' },
  { to: '/devices', key: 'devices', icon: '⌁' },
]
const superOnly = ['products', 'devices']

export function Layout() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const ws = useLive((s) => s.wsStatus)
  const openCount = useLive((s) => Object.keys(s.openAlarms).length)
  const { me, isSuper, canWrite } = useMe()
  const nav = allNav.filter((n) => (n.key !== 'admin' || canWrite) && (!superOnly.includes(n.key) || isSuper))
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
          {me?.farm && <span className="truncate text-sm font-medium text-slate-600">{me.farm.name}</span>}
          <nav className="hidden gap-1 md:flex">
            {nav.map((n) => (
              <NavLink key={n.to} to={n.to} end={n.to === '/'}
                className={({ isActive }) => `rounded-lg px-3 py-1.5 text-sm ${isActive ? 'bg-emerald-50 font-semibold text-emerald-800' : 'text-slate-600 hover:bg-slate-100'}`}>
                {t(`nav.${n.key}`)}{n.key === 'alarms' && openCount > 0 && <Count n={openCount} />}
              </NavLink>
            ))}
          </nav>
          <span className="ml-auto flex items-center gap-1.5 text-xs text-slate-500" role="status">
            <span className={`h-2 w-2 rounded-full ${dot}`} aria-hidden />{t(`ws.${ws}`)}
          </span>
          <button className="btn-ghost py-1" onClick={logout}>{t('nav.logout')}</button>
        </div>
      </header>
      <AlarmNotifier />
      <main className="mx-auto max-w-7xl p-4"><Outlet /></main>
      <nav className="fixed inset-x-0 bottom-0 z-10 grid auto-cols-fr grid-flow-col border-t border-slate-200 bg-white md:hidden">
        {nav.map((n) => (
          <NavLink key={n.to} to={n.to} end={n.to === '/'}
            className={({ isActive }) => `flex flex-col items-center py-2 text-[11px] ${isActive ? 'text-emerald-700 font-semibold' : 'text-slate-500'}`}>
            <span aria-hidden className="relative text-base leading-none">{n.icon}{n.key === 'alarms' && openCount > 0 && <span className="absolute -right-3 -top-1"><Count n={openCount} /></span>}</span>{t(`nav.${n.key}`)}
          </NavLink>
        ))}
      </nav>
    </div>
  )
}

function Count({ n }: { n: number }) {
  return <span className="ml-1 rounded-full bg-red-600 px-1.5 text-[10px] font-bold leading-4 text-white">{n}</span>
}
