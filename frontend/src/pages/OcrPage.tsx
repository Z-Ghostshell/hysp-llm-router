import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { AlertCircle, FileText, Loader2, Play, ScanText, Upload } from 'lucide-react'
import { Link } from 'react-router-dom'
import {
  type DashboardApiEnv,
  type ModelsListResponse,
  fetchRouterModels,
  getStoredRouterApiKey,
} from '../api/client'
import { useRouterApiEnv } from '../api/RouterApiEnvContext'
import DashboardSelect from '../components/DashboardSelect'

type ModelRow = ModelsListResponse['data'][number]

const OCR_FALLBACK_IDS = ['mistral-ocr-4-0'] as const
const INBOUND_MISTRAL_OCR = 'mistral_ocr'
const MAX_FILE_BYTES = 50 * 1024 * 1024
const MAX_PDF_PAGES = 30
const OCR_FILE_ACCEPT = '.pdf,application/pdf,image/*,.png,.jpg,.jpeg,.webp,.gif,.tif,.tiff'

function rowHasInboundApi(row: ModelRow, apiId: string): boolean {
  return (row.inbound_client_apis ?? []).some((a) => a.id === apiId)
}

function authHeaders(apiEnv: DashboardApiEnv): Record<string, string> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  }
  const k = getStoredRouterApiKey(apiEnv).trim()
  if (k) {
    headers.Authorization = `Bearer ${k}`
  }
  return headers
}

function guessMimeFromName(name: string): string {
  const lower = name.toLowerCase()
  if (lower.endsWith('.pdf')) return 'application/pdf'
  if (lower.endsWith('.png')) return 'image/png'
  if (lower.endsWith('.jpg') || lower.endsWith('.jpeg')) return 'image/jpeg'
  if (lower.endsWith('.webp')) return 'image/webp'
  if (lower.endsWith('.gif')) return 'image/gif'
  if (lower.endsWith('.tif') || lower.endsWith('.tiff')) return 'image/tiff'
  return 'application/octet-stream'
}

async function fileToBase64DataUrl(file: File): Promise<string> {
  const buf = await file.arrayBuffer()
  const bytes = new Uint8Array(buf)
  const chunk = 0x8000
  let binary = ''
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode(...bytes.subarray(i, i + chunk))
  }
  const b64 = btoa(binary)
  const mime = file.type || guessMimeFromName(file.name)
  return `data:${mime};base64,${b64}`
}

function buildDocumentField(file: File, dataUrl: string): Record<string, string> {
  const mime = file.type || guessMimeFromName(file.name)
  if (mime === 'application/pdf') {
    return { type: 'document_url', document_url: dataUrl }
  }
  return { type: 'image_url', image_url: dataUrl }
}

function defaultOcrBody(model: string): string {
  return JSON.stringify(
    {
      model,
      document: {
        type: 'document_url',
        document_url: 'data:application/pdf;base64,<upload a file>',
      },
    },
    null,
    2,
  )
}

function setOcrModelInJson(jsonText: string, model: string): string {
  try {
    const o = JSON.parse(jsonText) as Record<string, unknown>
    o.model = model
    return JSON.stringify(o, null, 2)
  } catch {
    return defaultOcrBody(model)
  }
}

type OcrPagePreview = {
  pageCount: number
  markdownBlocks: string[]
}

function parseOcrPreview(text: string): OcrPagePreview | null {
  try {
    const j = JSON.parse(text) as {
      pages?: Array<{ markdown?: string }>
    }
    const pages = j.pages ?? []
    return {
      pageCount: pages.length,
      markdownBlocks: pages.map((p, i) => p.markdown?.trim() || `(page ${i} empty)`),
    }
  } catch {
    return null
  }
}

function pickOcrModel(ids: string[], cur: string): string {
  if (ids.includes(cur)) return cur
  if (ids.length > 0) return ids[0]!
  for (const fb of OCR_FALLBACK_IDS) {
    if (cur === fb) return fb
  }
  return OCR_FALLBACK_IDS[0]!
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(1)} MB`
}

function isAcceptedOcrFile(file: File): boolean {
  const mime = file.type || guessMimeFromName(file.name)
  if (mime === 'application/pdf') return true
  if (mime.startsWith('image/')) return true
  const lower = file.name.toLowerCase()
  return (
    lower.endsWith('.pdf') ||
    lower.endsWith('.png') ||
    lower.endsWith('.jpg') ||
    lower.endsWith('.jpeg') ||
    lower.endsWith('.webp') ||
    lower.endsWith('.gif') ||
    lower.endsWith('.tif') ||
    lower.endsWith('.tiff')
  )
}

async function countPdfPages(file: File): Promise<number> {
  const buf = await file.arrayBuffer()
  const text = new TextDecoder('latin1').decode(buf)
  const counts = [...text.matchAll(/\/Count\s+(\d+)/g)]
    .map((m) => parseInt(m[1]!, 10))
    .filter((n) => Number.isFinite(n) && n > 0)
  if (counts.length > 0) {
    return Math.max(...counts)
  }
  const pageMatches = text.match(/\/Type\s*\/Page(?!s)/g)
  return pageMatches?.length ?? 1
}

export default function OcrPage() {
  const { routerBaseURL, apiEnv } = useRouterApiEnv()
  const [ocrModelIds, setOcrModelIds] = useState<string[]>([])
  const [modelsErr, setModelsErr] = useState<string | null>(null)
  const [ocrModel, setOcrModel] = useState<string>(OCR_FALLBACK_IDS[0]!)
  const [ocrFile, setOcrFile] = useState<File | null>(null)
  const [pdfPageCount, setPdfPageCount] = useState<number | null>(null)
  const [fileValidationErr, setFileValidationErr] = useState<string | null>(null)
  const [dragOver, setDragOver] = useState(false)
  const [checkingFile, setCheckingFile] = useState(false)
  const [ocrBody, setOcrBody] = useState(() => defaultOcrBody(OCR_FALLBACK_IDS[0]!))
  const [editorTab, setEditorTab] = useState<'upload' | 'json'>('upload')
  const [includeBlocks, setIncludeBlocks] = useState(false)
  const [sending, setSending] = useState(false)
  const [httpStatus, setHttpStatus] = useState<number | null>(null)
  const [responseText, setResponseText] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)

  const loadModels = useCallback(async () => {
    setModelsErr(null)
    try {
      const list = await fetchRouterModels(routerBaseURL, { capability: 'ocr', apiEnv })
      const ids = list.data.filter((r) => rowHasInboundApi(r, INBOUND_MISTRAL_OCR)).map((r) => r.id)
      setOcrModelIds(ids)
      setOcrModel((c) => pickOcrModel(ids, c))
    } catch (e) {
      setModelsErr(e instanceof Error ? e.message : String(e))
      setOcrModelIds([])
    }
  }, [routerBaseURL, apiEnv])

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- initial fetch on mount / env change
    void loadModels()
  }, [loadModels])

  const ocrModelOptions = useMemo(() => {
    if (!ocrModelIds.length) {
      return [...OCR_FALLBACK_IDS] as string[]
    }
    return ocrModelIds
  }, [ocrModelIds])

  const preview = useMemo(() => parseOcrPreview(responseText), [responseText])
  const pdfPageWarning = useMemo(() => {
    if (pdfPageCount === null || pdfPageCount <= MAX_PDF_PAGES) return null
    return `PDF has ${pdfPageCount} pages; upstream allows at most ${MAX_PDF_PAGES}. You can still run OCR to see the server response.`
  }, [pdfPageCount])

  function applyOcrModel(m: string) {
    setOcrModel(m)
    setOcrBody((b) => setOcrModelInJson(b, m))
  }

  const selectOcrFile = useCallback(async (file: File | null) => {
    setErr(null)
    setFileValidationErr(null)
    setPdfPageCount(null)
    setOcrFile(null)
    if (!file) return

    if (!isAcceptedOcrFile(file)) {
      setFileValidationErr('Unsupported file type. Use PDF, PNG, JPEG, WebP, GIF, or TIFF.')
      return
    }
    if (file.size > MAX_FILE_BYTES) {
      setFileValidationErr(`File is ${formatBytes(file.size)}; upstream limit is about 50 MB.`)
      return
    }

    const mime = file.type || guessMimeFromName(file.name)
    if (mime === 'application/pdf') {
      setCheckingFile(true)
      try {
        const pages = await countPdfPages(file)
        setPdfPageCount(pages)
      } catch {
        setPdfPageCount(null)
      } finally {
        setCheckingFile(false)
      }
    }

    setOcrFile(file)
  }, [])

  function clearOcrFile() {
    setOcrFile(null)
    setPdfPageCount(null)
    setFileValidationErr(null)
    if (fileInputRef.current) fileInputRef.current.value = ''
  }

  async function sendOcr() {
    setSending(true)
    setErr(null)
    setResponseText('')
    setHttpStatus(null)
    const base = routerBaseURL

    let payload: Record<string, unknown>
    try {
      if (editorTab === 'json') {
        payload = JSON.parse(ocrBody) as Record<string, unknown>
      } else {
        if (!ocrFile) {
          setErr('Choose a PDF or image file to upload.')
          setSending(false)
          return
        }
        if (ocrFile.size > MAX_FILE_BYTES) {
          setErr(`File is ${formatBytes(ocrFile.size)}; upstream limit is about 50 MB.`)
          setSending(false)
          return
        }
        const dataUrl = await fileToBase64DataUrl(ocrFile)
        payload = {
          model: ocrModel,
          document: buildDocumentField(ocrFile, dataUrl),
        }
        if (includeBlocks) {
          payload.include_blocks = true
        }
      }
    } catch (e) {
      setErr(`Invalid request: ${e instanceof Error ? e.message : String(e)}`)
      setSending(false)
      return
    }

    try {
      const res = await fetch(`${base}/v1/ocr`, {
        method: 'POST',
        headers: authHeaders(apiEnv),
        body: JSON.stringify(payload),
      })
      setHttpStatus(res.status)
      const t = await res.text()
      try {
        const j = JSON.parse(t) as object
        setResponseText(JSON.stringify(j, null, 2))
      } catch {
        setResponseText(t)
      }
      if (!res.ok) {
        setErr(`Request failed with HTTP ${res.status}`)
      }
    } catch (e) {
      setErr(e instanceof Error ? e.message : String(e))
    } finally {
      setSending(false)
    }
  }

  const originOrBase =
    routerBaseURL || (typeof window !== 'undefined' ? window.location.origin : '')

  return (
    <div className="animate-fade-in mx-auto max-w-4xl space-y-6">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-100">OCR</h1>
        <p className="mt-1 text-sm text-slate-500">
          Document and image text extraction via{' '}
          <code className="text-lime-400/80">POST /v1/ocr</code> (Azure Mistral Document AI). Upload
          a PDF or image; the router forwards base64-encoded content upstream. API keys:{' '}
          <Link className="text-cyan-400/90 hover:underline" to="../settings">
            Settings
          </Link>
          . Models:{' '}
          <Link className="text-slate-300/90 hover:underline" to="../models">
            Models
          </Link>
          .
        </p>
      </div>

      {modelsErr ? (
        <p className="flex items-start gap-2 text-xs text-amber-300/90">
          <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>
            Could not load OCR models: {modelsErr}. Fallback id may not match your router.
          </span>
        </p>
      ) : null}

      <div
        className="flex flex-wrap gap-1 rounded-lg border border-slate-600/50 bg-slate-950/60 p-1"
        role="tablist"
        aria-label="OCR request mode"
      >
        <button
          type="button"
          role="tab"
          aria-selected={editorTab === 'upload'}
          onClick={() => setEditorTab('upload')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (editorTab === 'upload'
              ? 'border-lime-500/45 bg-lime-950/35 text-lime-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          <FileText className="h-4 w-4 shrink-0" />
          Upload file
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={editorTab === 'json'}
          onClick={() => setEditorTab('json')}
          className={
            'inline-flex min-h-9 grow items-center justify-center gap-1.5 rounded-md border px-2.5 py-2 text-sm font-medium transition sm:grow-0 ' +
            (editorTab === 'json'
              ? 'border-lime-500/45 bg-lime-950/35 text-lime-100'
              : 'border-transparent text-slate-400 hover:text-slate-200')
          }
        >
          JSON body
        </button>
      </div>

      <div className="rounded-xl border border-lime-500/15 bg-slate-900/50 p-4">
        <h2 className="flex items-center gap-2 text-sm font-medium text-slate-300">
          <ScanText className="h-4 w-4 text-lime-400/90" />
          Mistral OCR · POST /v1/ocr
        </h2>
        <p className="mt-2 text-xs leading-snug text-slate-500">
          Supported uploads: PDF, PNG, JPEG, WebP, GIF, TIFF. Files must be base64-encoded in the
          JSON body (the dashboard does this for you). External URLs are not supported upstream.
          Typical limits: ~50 MB file size; PDFs over {MAX_PDF_PAGES} pages may be rejected
          upstream.
        </p>
        <div className="mt-3 max-w-md">
          <label className="text-xs font-medium text-slate-500" htmlFor="ocr-model-sel">
            Model
          </label>
          <div className="mt-1">
            <DashboardSelect
              id="ocr-model-sel"
              value={ocrModel}
              onChange={applyOcrModel}
              options={ocrModelOptions.map((id) => ({ value: id, label: id }))}
              className="focus:border-lime-500/50"
            />
          </div>
        </div>

        {editorTab === 'upload' ? (
          <div className="mt-3">
            <p className="text-xs font-medium text-slate-500">Document or image</p>
            <input
              ref={fileInputRef}
              id="ocr-file"
              type="file"
              accept={OCR_FILE_ACCEPT}
              className="sr-only"
              onChange={(e) => {
                const f = e.target.files?.[0] ?? null
                void selectOcrFile(f)
              }}
            />
            <div
              role="button"
              tabIndex={0}
              aria-label="Upload document or image"
              onClick={() => fileInputRef.current?.click()}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault()
                  fileInputRef.current?.click()
                }
              }}
              onDragEnter={(e) => {
                e.preventDefault()
                e.stopPropagation()
                setDragOver(true)
              }}
              onDragOver={(e) => {
                e.preventDefault()
                e.stopPropagation()
                setDragOver(true)
              }}
              onDragLeave={(e) => {
                e.preventDefault()
                e.stopPropagation()
                if (!e.currentTarget.contains(e.relatedTarget as Node)) {
                  setDragOver(false)
                }
              }}
              onDrop={(e) => {
                e.preventDefault()
                e.stopPropagation()
                setDragOver(false)
                const f = e.dataTransfer.files?.[0] ?? null
                void selectOcrFile(f)
              }}
              className={
                'mt-1 flex max-w-md cursor-pointer flex-col items-center justify-center rounded-lg border border-dashed px-4 py-8 text-center transition ' +
                (dragOver
                  ? 'border-lime-400/70 bg-lime-950/35'
                  : 'border-lime-500/30 bg-slate-950/40 hover:border-lime-500/50 hover:bg-lime-950/20')
              }
            >
              {checkingFile ? (
                <Loader2 className="h-8 w-8 animate-spin text-lime-400/80" />
              ) : (
                <Upload className="h-8 w-8 text-lime-400/70" />
              )}
              <p className="mt-3 text-sm text-slate-200">
                {dragOver ? 'Drop file here' : 'Click or drag a file here'}
              </p>
              <p className="mt-1 text-xs text-slate-500">
                PDF (≤{MAX_PDF_PAGES} pages recommended), PNG, JPEG, WebP, GIF, TIFF · up to ~50 MB
              </p>
            </div>
            {fileValidationErr ? (
              <p className="mt-2 flex items-start gap-2 text-xs text-amber-300/90">
                <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span>{fileValidationErr}</span>
              </p>
            ) : null}
            {pdfPageWarning ? (
              <p className="mt-2 flex items-start gap-2 text-xs text-amber-300/90">
                <AlertCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span>{pdfPageWarning}</span>
              </p>
            ) : null}
            {ocrFile ? (
              <p className="mt-2 text-xs text-slate-400">
                {ocrFile.name} · {formatBytes(ocrFile.size)} ·{' '}
                {ocrFile.type || guessMimeFromName(ocrFile.name)}
                {pdfPageCount !== null
                  ? ` · ${pdfPageCount} page${pdfPageCount === 1 ? '' : 's'}`
                  : ''}
              </p>
            ) : null}
            <label className="mt-3 inline-flex cursor-pointer items-center gap-2 text-sm text-slate-300">
              <input
                type="checkbox"
                checked={includeBlocks}
                onChange={(e) => setIncludeBlocks(e.target.checked)}
                className="h-4 w-4 rounded border-slate-500 bg-slate-900 text-lime-500 accent-lime-500"
              />
              <span>
                <span className="font-mono text-xs text-lime-400/90">include_blocks: true</span>{' '}
                (OCR 4.0 block classification)
              </span>
            </label>
          </div>
        ) : (
          <div className="mt-3">
            <label className="text-xs font-medium text-slate-500" htmlFor="ocr-req-body">
              JSON body (must include base64 <code className="text-slate-400">document</code>)
            </label>
            <textarea
              id="ocr-req-body"
              value={ocrBody}
              onChange={(e) => setOcrBody(e.target.value)}
              rows={14}
              spellCheck={false}
              className="mt-1 w-full rounded-lg border border-slate-600/50 bg-slate-950/80 px-3 py-2 font-mono text-xs text-slate-200 placeholder:text-slate-600 focus:border-lime-500/50 focus:outline-none"
            />
          </div>
        )}

        <p className="mt-2 font-mono text-[11px] text-slate-500">{originOrBase}/v1/ocr</p>

        <div className="mt-3 flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => void sendOcr()}
            disabled={sending || checkingFile || (editorTab === 'upload' && !ocrFile)}
            className="inline-flex items-center gap-2 rounded-md border border-lime-500/40 bg-lime-950/25 px-4 py-2 text-sm font-medium text-lime-100 hover:bg-lime-900/35 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {sending ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}
            Run OCR
          </button>
          {editorTab === 'upload' ? (
            <button
              type="button"
              onClick={clearOcrFile}
              className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
            >
              Clear file
            </button>
          ) : (
            <button
              type="button"
              onClick={() => setOcrBody(defaultOcrBody(ocrModel))}
              className="rounded-md border border-slate-600 px-3 py-2 text-sm text-slate-300 hover:bg-slate-800/80"
            >
              Reset template
            </button>
          )}
        </div>
      </div>

      <div className="rounded-xl border border-lime-500/15 bg-slate-900/50 p-4">
        <h2 className="text-sm font-medium text-slate-300">Response</h2>
        {err ? <p className="mt-2 text-sm text-amber-300/90">{err}</p> : null}
        {httpStatus !== null ? (
          <p className="mt-2 font-mono text-xs text-slate-500">HTTP {httpStatus}</p>
        ) : null}

        {preview && preview.pageCount > 0 ? (
          <div className="mt-3 space-y-3">
            <p className="text-xs font-medium text-lime-200/90">
              Extracted markdown ({preview.pageCount} page
              {preview.pageCount === 1 ? '' : 's'})
            </p>
            {preview.markdownBlocks.map((md, i) => (
              <div key={i} className="rounded-lg border border-lime-500/20 bg-slate-950/60 p-3">
                <p className="mb-2 font-mono text-[10px] uppercase tracking-wider text-slate-500">
                  Page {i}
                </p>
                <pre className="max-h-64 overflow-auto whitespace-pre-wrap font-mono text-xs text-slate-200">
                  {md}
                </pre>
              </div>
            ))}
          </div>
        ) : null}

        <p className="mt-3 text-xs font-medium text-slate-500">Raw JSON</p>
        <pre className="mt-1 max-h-[min(50vh,28rem)] overflow-auto whitespace-pre-wrap rounded-lg border border-slate-700/50 bg-slate-950/90 p-3 font-mono text-xs text-slate-200">
          {responseText || (sending ? '…' : '—')}
        </pre>
      </div>
    </div>
  )
}
