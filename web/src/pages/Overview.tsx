import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { OverviewCluster } from '../api/types'
import { useLive } from '../live/store'
import { useSubscription } from '../live/ws'
import { useClusterSeries, useSeedLive } from '../live/hooks'
import { Sparkline } from '../components/Sparkline'
import { FarmSelect, useFarm } from '../components/FarmSelect'
import { useMe } from '../components/useMe'
import { Icon } from '../components/Icon'
import { accent, StatusLine, StatusPill, tone } from '../components/ClusterStatus'
import { errorText, num } from '../format'

export function Overview() {
  const { t } = useTranslation()
  const { farms, list, farm } = useFarm()
  const { isSuper } = useMe()

  useSubscription(farm ? { farm_id: farm.id } : null)

  return (
    <div className="space-y-6">
      <FarmSelect />

      {farms.isSuccess && list.length === 0 && <p className="card text-slate-500">{t(isSuper ? 'farm.empty' : 'farm.emptyMember')}</p>}
      {farm && <ClusterGrid farmId={farm.id} />}
    </div>
  )
}

/** The farm's clusters. */
function ClusterGrid({ farmId }: { farmId: number }) {
  const { t } = useTranslation()
  const ov = useQuery({ queryKey: ['overview', farmId], queryFn: () => api.overview(farmId) })
  if (ov.isPending) return <p className="text-slate-500">{t('common.loading')}</p>
  if (ov.isError) return <p className="text-red-600">{errorText(t, ov.error)}</p>
  const { clusters } = ov.data
  return (
    <section className="space-y-4">
      <h1 className="text-xl font-bold">{t('overview.clusters')}</h1>
      {clusters.length === 0 && <p className="card text-slate-500">{t('overview.noClusters')}</p>}
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {clusters.map((c) => <ClusterCard key={c.cluster.id} item={c} />)}
      </div>
    </section>
  )
}

function ClusterCard({ item }: { item: OverviewCluster }) {
  const { t } = useTranslation()
  const { cluster } = item
  useSeedLive(cluster.id, item.live)
  const live = useLive((s) => s.live[cluster.id]) ?? item.live
  const points = useClusterSeries(cluster.id)
  const tel = live.telemetry
  const spark = tone(live) === 'run' ? '#059669' : '#94a3b8'

  return (
    <Link to={`/clusters/${cluster.id}`} className={`card block space-y-3 border-l-4 transition hover:shadow-md active:bg-slate-50 ${accent[tone(live)]}`}>
      <div className="flex items-start justify-between gap-3">
        <h3 className="text-lg font-semibold leading-snug">{cluster.name}</h3>
        <StatusPill live={live} />
      </div>
      <StatusLine live={live} cluster={cluster} />
      <div className={`grid grid-cols-3 divide-x divide-slate-100 ${live.online ? '' : 'opacity-50'}`}>
        <Metric label="EC" unit="mS/cm" value={num(tel?.ec)} points={points} field="ec" color={spark} />
        <Metric label="pH" value={num(tel?.ph)} points={points} field="ph" color={spark} />
        <Metric label={t('cluster.pressureShort')} unit="bar" value={num(tel?.pressure_bar)} points={points} field="pressure_bar" color={spark} />
      </div>
      {item.open_alarms > 0 && (
        <p className="flex items-center gap-1.5 text-sm font-semibold text-red-700"><Icon name="bell" className="h-4 w-4" />{t('cluster.alarmCount', { n: item.open_alarms })}</p>
      )}
    </Link>
  )
}

function Metric(props: { label: string; unit?: string; value: string; points: ReturnType<typeof useClusterSeries>; field: 'pressure_bar' | 'ec' | 'ph'; color: string }) {
  return (
    <div className="px-3 first:pl-0 last:pr-0">
      <div className="text-xs font-medium text-slate-500">{props.label}</div>
      <div className="text-2xl font-semibold tabular-nums">{props.value}<span className="ml-1 text-xs font-normal text-slate-400">{props.unit}</span></div>
      <Sparkline points={props.points} field={props.field} color={props.color} />
    </div>
  )
}
