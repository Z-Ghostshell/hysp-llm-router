import { useSearchParams } from 'react-router-dom'
import type { UsageModality } from '../../api/client'

function isUsageModality(v: string | null): v is UsageModality {
  return v === 'lm' || v === 'tts' || v === 'image' || v === 'video'
}

export function useUsageModality(): [UsageModality, (m: UsageModality) => void] {
  const [searchParams, setSearchParams] = useSearchParams()
  const raw = searchParams.get('modality')
  const modality: UsageModality = isUsageModality(raw) ? raw : 'lm'

  const setModality = (m: UsageModality) => {
    const next = new URLSearchParams(searchParams)
    if (m === 'lm') {
      next.delete('modality')
    } else {
      next.set('modality', m)
    }
    setSearchParams(next, { replace: true })
  }

  return [modality, setModality]
}
