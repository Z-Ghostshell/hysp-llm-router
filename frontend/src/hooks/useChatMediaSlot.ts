import { useCallback, useEffect, useRef, useState } from 'react'

/** Preview + loading state for one chat media upload slot (image/audio/video). */
export function useChatMediaSlot() {
  const previewRef = useRef<string | null>(null)
  const [previewUrl, setPreviewUrl] = useState<string | null>(null)
  const [fileName, setFileName] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const replacePreview = useCallback((next: string | null) => {
    if (previewRef.current) {
      URL.revokeObjectURL(previewRef.current)
      previewRef.current = null
    }
    if (next) {
      previewRef.current = next
    }
    setPreviewUrl(next)
  }, [])

  useEffect(() => {
    return () => {
      if (previewRef.current) {
        URL.revokeObjectURL(previewRef.current)
      }
    }
  }, [])

  const clear = useCallback(() => {
    replacePreview(null)
    setFileName(null)
    setError(null)
  }, [replacePreview])

  return {
    previewUrl,
    fileName,
    loading,
    error,
    setLoading,
    setError,
    setFileName,
    replacePreview,
    clear,
  }
}
