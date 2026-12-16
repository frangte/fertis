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
      {/* Same green as <meta name="theme-color">, so the phone's status bar and the header are one band. */}
      <header className="sticky top-0 z-20 bg-emerald-800 pt-[env(safe-area-inset-top)] text-white">
        <div className="mx-auto flex h-14 max-w-6xl items-center gap-3 px-4">
          <span className="flex items-center gap-1.5 text-lg font-bold"><Icon name="leaf" className="h-5 w-5 text-emerald-300" />{t('app.name')}</span>
          {me?.farm && <span className="truncate text-emerald-100">{me.farm.name}</span>}
          <nav className="hidden gap-1 md:flex">
            {nav.map((n) => (
              <NavLink key={n.to} to={n.to} end={n.to === '/'}
                className={({ isActive }) => `rounded-lg px-3 py-1.5 text-sm ${isActive ? 'bg-emerald-950/30 font-semibold text-white' : 'text-emerald-100 hover:bg-emerald-700'}`}>
                {t(`nav.${n.key}`)}{n.key === 'alarms' && openCount > 0 && <Count n={openCount} />}
              </NavLink>
            ))}
          </nav>
          {/* Green dot alone when live; words only when something is wrong. */}
          <span role="status" className="ml-auto flex items-center gap-1.5 text-sm text-emerald-100">
            <span className={`h-2.5 w-2.5 rounded-full ring-2 ring-emerald-800 ${ws === 'open' ? 'bg-emerald-300' : ws === 'connecting' ? 'bg-amber-300' : 'bg-red-400'}`} aria-hidden />
            <span className={ws === 'open' ? 'sr-only' : ''}>{t(`ws.${ws}`)}</span>
          </span>
          <button className="-mr-2 rounded-lg p-2 text-emerald-100 hover:bg-emerald-700" onClick={logout} aria-label={t('nav.logout')} title={t('nav.logout')}>
            <Icon name="logout" className="h-5 w-5" />
          </button>
        </div>
      </header>
      <AlarmNotifier />
      <main className="mx-auto max-w-6xl p-4"><Outlet /></main>
      <nav className="fixed inset-x-0 bottom-0 z-20 grid auto-cols-fr grid-flow-col border-t border-slate-200 bg-white pb-[env(safe-area-inset-bottom)] md:hidden">
        {nav.map((n) => (
          <NavLink key={n.to} to={n.to} end={n.to === '/'}
            className={({ isActive }) => `group flex min-h-16 flex-col items-center justify-start gap-1 px-0.5 pt-2 text-center text-xs leading-tight ${isActive ? 'active font-semibold text-emerald-800' : 'text-slate-500'}`}>
            <span className="relative rounded-full px-4 py-1 group-[.active]:bg-emerald-100">
              <Icon name={n.icon} />
              {n.key === 'alarms' && openCount > 0 && <span className="absolute -right-1 -top-1.5"><Count n={openCount} /></span>}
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
