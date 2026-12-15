import { useEffect, useRef, type ReactNode } from 'react'

/** Native <dialog> modal (focus trap, Esc, backdrop by the browser): a bottom sheet on phones, centred from sm up. */
export function Dialog({ open, onClose, title, children }: { open: boolean; onClose: () => void; title: string; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const d = ref.current!
    if (open && !d.open) d.showModal()
    if (!open && d.open) d.close()
  }, [open])
  return (
    <dialog ref={ref} onClose={onClose} aria-label={title}
      className="mx-0 mb-0 mt-auto max-h-[90dvh] w-full max-w-none rounded-t-2xl p-0 shadow-xl backdrop:bg-slate-900/40 sm:m-auto sm:max-w-md sm:rounded-2xl">
      <div className="p-5 pb-[calc(1.25rem+env(safe-area-inset-bottom))] sm:pb-5">
        <h2 className="mb-4 text-lg font-semibold">{title}</h2>
        {open && children}
      </div>
    </dialog>
  )
}
