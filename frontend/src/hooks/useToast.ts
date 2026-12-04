import { useCallback, useEffect, useRef, useState } from 'react'

export function useToast(durationMs = 2000) {
  const [message, setMessage] = useState<string | null>(null)
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  const clearTimer = () => {
    if (timerRef.current) {
      clearTimeout(timerRef.current)
      timerRef.current = null
    }
  }

  const showToast = useCallback(
    (msg: string) => {
      clearTimer()
      setMessage(msg)
      timerRef.current = setTimeout(() => {
        setMessage(null)
        timerRef.current = null
      }, durationMs)
    },
    [durationMs],
  )

  const dismiss = useCallback(() => {
    clearTimer()
    setMessage(null)
  }, [])

  useEffect(() => () => clearTimer(), [])

  return { message, showToast, dismiss }
}
