import { useEffect, useState } from 'react'

/** What is being typed, once it has stayed the same for a moment: a search asks once, not at every key. */
export function useSettled(value: string, ms = 250): string {
  const [settled, setSettled] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), ms)
    return () => clearTimeout(timer)
  }, [value, ms])
  return settled
}
