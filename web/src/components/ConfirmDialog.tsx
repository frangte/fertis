import { useTranslation } from 'react-i18next'
import { Dialog } from './Dialog'

export function ConfirmDialog({ open, title, body, onConfirm, onClose, danger }: {
  open: boolean; title: string; body?: string; onConfirm: () => void; onClose: () => void; danger?: boolean
}) {
  const { t } = useTranslation()
  return (
    <Dialog open={open} onClose={onClose} title={title}>
      {body && <p className="mb-4 text-slate-600">{body}</p>}
      <div className="grid grid-cols-2 gap-2 sm:flex sm:justify-end">
        <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
        <button type="button" className={danger ? 'btn-danger' : 'btn-primary'}
          onClick={() => { onConfirm(); onClose() }}>{t('common.confirm')}</button>
      </div>
    </Dialog>
  )
}
