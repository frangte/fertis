export const num = (v: number | null | undefined, digits = 2) => (v == null ? '—' : v.toFixed(digits))

export const ms = (v: number | null | undefined) =>
  v == null ? '—' : v < 1000 ? `${Math.max(0, Math.round(v))} ms` : `${(v / 1000).toFixed(1)} s`
