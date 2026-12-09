import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Cluster, LiveState } from '../api/types'
import { Dialog } from './Dialog'
import { ConfirmDialog } from './ConfirmDialog'
import { CmdOutcome } from './CmdOutcome'

type Action = { kind: 'run_now'; gh: number; recipe: number } | { kind: 'stop' } | { kind: 'reset_fault' } | { kind: 'ping' }

/** Run now / Stop / Reset fault / Ping. Never disabled by state: the device decides and its reason is shown. */
export function ClusterControls({ cluster, live }: { cluster: Cluster; live?: LiveState }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [dialog, setDialog] = useState<'run' | 'stop' | 'reset' | null>(null)
  const m = useMutation({
    mutationFn: (a: Action) =>
      a.kind === 'run_now' ? api.runNow(cluster.id, a.gh, a.recipe)
        : a.kind === 'stop' ? api.stop(cluster.id)
          : a.kind === 'reset_fault' ? api.resetFault(cluster.id) : api.ping(cluster.id),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['commands', cluster.id] })
      qc.invalidateQueries({ queryKey: ['jobs'] })
    },
  })

  return (
    <div className="flex flex-wrap items-center gap-2">
      <button className="btn-primary" disabled={m.isPending} onClick={() => setDialog('run')}>▶ {t('control.runNow')}</button>
      <button className="btn-ghost" disabled={m.isPending} onClick={() => setDialog('stop')}>■ {t('control.stop')}</button>
      <button className={live?.fault ? 'btn bg-red-600 text-white hover:bg-red-700' : 'btn-ghost'} disabled={m.isPending}
        onClick={() => setDialog('reset')}>↺ {t('control.reset')}</button>
      <button className="btn-ghost" disabled={m.isPending} onClick={() => m.mutate({ kind: 'ping' })}>{t('cluster.ping')}</button>
      {m.variables && (
        <span className="flex flex-wrap items-center gap-1 text-sm">
          <span className="font-medium">{t(`cmdType.${m.variables.kind}`)}:</span>
          <CmdOutcome pending={m.isPending} error={m.error} result={m.data} />
          {m.data?.job_id && m.data.ack?.ok && <span className="font-mono text-xs text-slate-500">{m.data.job_id}</span>}
        </span>
      )}

      <RunNowDialog open={dialog === 'run'} cluster={cluster} onClose={() => setDialog(null)}
        onRun={(gh, recipe) => m.mutate({ kind: 'run_now', gh, recipe })} />
      <ConfirmDialog open={dialog === 'stop'} title={t('control.stopTitle')} body={t('control.stopBody')}
        onClose={() => setDialog(null)} onConfirm={() => m.mutate({ kind: 'stop' })} />
      <ConfirmDialog open={dialog === 'reset'} danger title={t('control.resetTitle', { name: cluster.name })} body={t('control.resetBody')}
        onClose={() => setDialog(null)} onConfirm={() => m.mutate({ kind: 'reset_fault' })} />
    </div>
  )
}

function RunNowDialog({ open, cluster, onClose, onRun }: { open: boolean; cluster: Cluster; onClose: () => void; onRun: (gh: number, recipe: number) => void }) {
  const { t } = useTranslation()
  const recipes = useQuery({ queryKey: ['recipes', cluster.farm_id], queryFn: () => api.recipes(cluster.farm_id), enabled: open })
  const ghs = cluster.greenhouses.filter((g) => g.enabled)
  const [gh, setGh] = useState(0)
  const [recipe, setRecipe] = useState(0)
  const ghValue = gh || ghs[0]?.no || 0
  const recipeValue = recipe || recipes.data?.items[0]?.id || 0
  const submit = (e: FormEvent) => { e.preventDefault(); onRun(ghValue, recipeValue); onClose() }

  return (
    <Dialog open={open} onClose={onClose} title={`${t('control.runNow')} — ${cluster.name}`}>
      <form onSubmit={submit} className="space-y-3">
        <div>
          <label className="label" htmlFor="rn-gh">{t('control.greenhouse')}</label>
          <select id="rn-gh" className="input" value={ghValue} onChange={(e) => setGh(Number(e.target.value))}>
            {ghs.map((g) => <option key={g.no} value={g.no}>{g.no}. {g.name}</option>)}
          </select>
        </div>
        <div>
          <label className="label" htmlFor="rn-r">{t('control.recipe')}</label>
          {recipes.data?.items.length === 0
            ? <p className="text-sm text-amber-700">{t('control.noRecipe')}</p>
            : <select id="rn-r" className="input" value={recipeValue} onChange={(e) => setRecipe(Number(e.target.value))}>
                {recipes.data?.items.map((r) => (
                  <option key={r.id} value={r.id}>{r.name} · {t('io.pair', { n: r.dosing_pair })} · {r.pre_s}/{r.dose_s}/{r.flush_s}s</option>
                ))}
              </select>}
        </div>
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={!ghValue || !recipeValue}>{t('control.run')}</button>
        </div>
      </form>
    </Dialog>
  )
}
