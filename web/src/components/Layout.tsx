import { NavLink, Outlet, useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import { useLiveConnection } from '../live/ws'
import { useLive } from '../live/store'
import { AlarmNotifier } from './AlarmNotifier'
import { Icon, type IconName } from './Icon'
import { useMe } from './useMe'

const allNav: { to: string; key: string; icon: IconName }[] = [
  { to: '/', key: 'overview', icon: 'home' },
  { to: '/schedule', key: 'schedule', icon: 'calendar' },
  { to: '/recipes', key: 'recipes', icon: 'flask' },
  { to: '/jobs', key: 'jobs', icon: 'history' },
  { to: '/alarms', key: 'alarms', icon: 'bell' },
  { to: '/admin', key: 'admin', icon: 'settings' },
]

export function Layout() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const ws = useLive((s) => s.wsStatus)
  const openCount = useLive((s) => Object.keys(s.openAlarms).length)
  const { me, canWrite } = useMe()
  const nav = allNav.filter((n) => n.key !== 'admin' || canWrite)
  useLiveConnection(qc)

  const logout = async () => {
    await api.logout().catch(() => {})
    qc.clear()
    navigate('/login')
  }

  return (
    <div className="min-h-screen pb-[calc(4.5rem+env(safe-area-inset-bottom))] md:pb-0">
      <header className="sticky top-0 z-20 border-b border-slate-200 bg-white/95 backdrop-blur">
        <div className="mx-auto flex h-14 max-w-6xl items-center gap-3 px-4">
          <span className="text-lg font-bold text-emerald-800">{t('app.name')}</span>
          {me?.farm && <span className="truncate font-medium text-slate-600">{me.farm.name}</span>}
          <nav className="hidden gap-1 md:flex">
            {nav.map((n) => (
              <NavLink key={n.to} to={n.to} end={n.to === '/'}
                className={({ isActive }) => `rounded-lg px-3 py-1.5 text-sm ${isActive ? 'bg-emerald-50 font-semibold text-emerald-800' : 'text-slate-600 hover:bg-slate-100'}`}>
                {t(`nav.${n.key}`)}{n.key === 'alarms' && openCount > 0 && <Count n={openCount} />}
              </NavLink>
            ))}
          </nav>
          {/* Green dot alone when live; words only when something is wrong. */}
          <span role="status" className="ml-auto flex items-center gap-1.5 text-sm text-slate-500">
            <span className={`h-2.5 w-2.5 rounded-full ${ws === 'open' ? 'bg-emerald-500' : ws === 'connecting' ? 'bg-amber-400' : 'bg-red-500'}`} aria-hidden />
            <span className={ws === 'open' ? 'sr-only' : ''}>{t(`ws.${ws}`)}</span>
          </span>
          <button className="-mr-2 rounded-lg p-2 text-slate-500 hover:bg-slate-100" onClick={logout} aria-label={t('nav.logout')} title={t('nav.logout')}>
            <Icon name="logout" className="h-5 w-5" />
          </button>
        </div>
      </header>
      <AlarmNotifier />
      <main className="mx-auto max-w-6xl p-4"><Outlet /></main>
      <nav className="fixed inset-x-0 bottom-0 z-20 grid auto-cols-fr grid-flow-col border-t border-slate-200 bg-white pb-[env(safe-area-inset-bottom)] md:hidden">
        {nav.map((n) => (
          <NavLink key={n.to} to={n.to} end={n.to === '/'}
            className={({ isActive }) => `flex min-h-16 flex-col items-center justify-center gap-1 text-xs ${isActive ? 'font-semibold text-emerald-700' : 'text-slate-500'}`}>
            <span className="relative">
              <Icon name={n.icon} />
              {n.key === 'alarms' && openCount > 0 && <span className="absolute -right-3 -top-1.5"><Count n={openCount} /></span>}
            </span>
            {t(`nav.${n.key}`)}
          </NavLink>
        ))}
      </nav>
    </div>
  )
}

function Count({ n }: { n: number }) {
  return <span className="ml-1 rounded-full bg-red-600 px-1.5 text-[11px] font-bold leading-4 text-white">{n > 99 ? '99+' : n}</span>
}
