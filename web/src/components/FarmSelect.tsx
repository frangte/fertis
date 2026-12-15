import { useEffect } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import { useLive } from '../live/store'

/** Farms list + the selected farm (kept valid: falls back to the first farm). */
export function useFarm() {
  const farmId = useLive((s) => s.farmId)
  const setFarmId = useLive((s) => s.setFarmId)
  const farms = useQuery({ queryKey: ['farms'], queryFn: api.farms })
  const list = farms.data?.items ?? []
  const farm = list.find((f) => f.id === farmId)
  useEffect(() => {
    if (farms.data && !farm) setFarmId(farms.data.items[0]?.id ?? null)
  }, [farms.data, farm, setFarmId])
  return { farms, list, farm, setFarmId }
}

/** Hidden with a single farm: the header already names it. */
export function FarmSelect() {
  const { t } = useTranslation()
  const { list, farm, setFarmId } = useFarm()
  if (list.length < 2) return null
  return (
    <div className="min-w-48 flex-1 sm:flex-none">
      <label className="label" htmlFor="farm">{t('farm.select')}</label>
      <select id="farm" className="input" value={farm?.id ?? ''} onChange={(e) => setFarmId(Number(e.target.value))}>
        {list.map((f) => <option key={f.id} value={f.id}>{f.name}</option>)}
      </select>
    </div>
  )
}
