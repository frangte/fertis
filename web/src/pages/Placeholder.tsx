import { useTranslation } from 'react-i18next'

export function Placeholder({ titleKey }: { titleKey: string }) {
  const { t } = useTranslation()
  return (
    <div className="card">
      <h1 className="mb-2 text-xl font-semibold">{t(titleKey)}</h1>
      <p className="text-slate-500">{t('common.comingSoon')}</p>
    </div>
  )
}
