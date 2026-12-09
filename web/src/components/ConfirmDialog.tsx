import { useTranslation } from 'react-i18next'
import { Dialog } from './Dialog'

export function ConfirmDialog({ open, title, body, onConfirm, onClose, danger }: {
  open: boolean; title: string; body?: string; onConfirm: () => void; onClose: () => void; danger?: boolean
}) {
  const { t } = useTranslation()
  return (
    <Dialog open={open} onClose={onClose} title={title}>
      {body && <p className="mb-4 text-sm text-slate-600">{body}</p>}
      <div className="flex justify-end gap-2">
        <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
        <button type="button" className={danger ? 'btn bg-red-600 text-white hover:bg-red-700' : 'btn-primary'}
          onClick={() => { onConfirm(); onClose() }}>{t('common.confirm')}</button>
      </div>
    </Dialog>
  )
}
