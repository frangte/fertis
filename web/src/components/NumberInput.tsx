import type { InputHTMLAttributes } from 'react'
import { noLeadingZeros } from '../format'

/** A number input that shows "40", not "040": React keeps leading zeros on screen because 040 == 40. */
export function NumberInput({ onChange, ...rest }: Omit<InputHTMLAttributes<HTMLInputElement>, 'type'>) {
  return (
    <input {...rest} type="number" onChange={(e) => {
      const v = noLeadingZeros(e.target.value)
      if (v !== e.target.value) e.target.value = v
      onChange?.(e)
    }} />
  )
}
