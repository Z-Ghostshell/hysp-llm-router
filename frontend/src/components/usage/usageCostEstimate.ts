/** Cost estimate helpers for usage records + versioned price rates. */

export type CostPriceFields = {
  input_uncached_per_mtok: number | null
  input_cached_per_mtok: number | null
  output_uncached_per_mtok: number | null
  output_cached_per_mtok: number | null
  image_input_uncached_per_mtok?: number | null
  image_input_cached_per_mtok?: number | null
  image_output_per_mtok?: number | null
}

export function modalitySupportsCost(modality: string): boolean {
  return modality === 'lm' || modality === 'image'
}

export type CostRateRow = CostPriceFields & {
  collection_id: string
  upstream_model: string
  effective_from: string
  effective_to?: string | null
}

export type CostEstimateParts = {
  inputUncachedTokens: number
  inputCachedTokens: number
  outputTokens: number
  inputUncachedCost: number | null
  inputCachedCost: number | null
  outputCost: number | null
  imageInputCost: number | null
  imageOutputCost: number | null
}

export function tokensToUsd(
  tokens: number,
  pricePerMtok: number | null | undefined,
): number | null {
  if (pricePerMtok == null || !Number.isFinite(pricePerMtok)) return null
  return (tokens / 1_000_000) * pricePerMtok
}

export function uncachedInputTokens(
  inputTokens: number | null | undefined,
  cacheRead: number | null | undefined,
): number {
  const input = inputTokens ?? 0
  const cached = cacheRead ?? 0
  return Math.max(0, input - cached)
}

/** Find rate for collection+model at ISO timestamp (half-open [from, to)). */
export function findRateAt(
  rates: CostRateRow[],
  collectionId: string,
  upstreamModel: string,
  atIso: string,
): CostRateRow | null {
  const at = Date.parse(atIso)
  if (!Number.isFinite(at)) return null
  let best: CostRateRow | null = null
  let bestFrom = -Infinity
  for (const r of rates) {
    if (r.collection_id !== collectionId || r.upstream_model !== upstreamModel) continue
    const from = Date.parse(r.effective_from)
    if (!Number.isFinite(from) || from > at) continue
    const to = r.effective_to ? Date.parse(r.effective_to) : null
    if (to != null && Number.isFinite(to) && !(at < to)) continue
    if (from >= bestFrom) {
      bestFrom = from
      best = r
    }
  }
  return best
}

function nonNeg(v: number | null | undefined): number {
  return Math.max(0, v ?? 0)
}

function sumNullable(parts: Array<number | null>): number | null {
  if (parts.every((p) => p == null)) return null
  return parts.reduce<number>((acc, p) => acc + (p ?? 0), 0)
}

export function estimateRecordCost(
  record: {
    input_tokens?: number | null
    cache_read_tokens?: number | null
    output_tokens?: number | null
    image_input_tokens?: number | null
    image_cached_tokens?: number | null
    image_output_tokens?: number | null
  },
  rate: CostPriceFields | null,
): CostEstimateParts {
  const imageIn = nonNeg(record.image_input_tokens)
  const imageCached = nonNeg(record.image_cached_tokens)
  const imageOut = nonNeg(record.image_output_tokens)
  const textCached = Math.max(0, nonNeg(record.cache_read_tokens) - imageCached)
  const textUncached = Math.max(0, nonNeg(record.input_tokens) - imageIn - textCached)
  const imageUncached = Math.max(0, imageIn - imageCached)
  const textOut = Math.max(0, nonNeg(record.output_tokens) - imageOut)
  const inputUncachedTokens = textUncached + imageUncached
  const inputCachedTokens = textCached + imageCached
  const outputTokens = textOut + imageOut
  if (!rate) {
    return {
      inputUncachedTokens,
      inputCachedTokens,
      outputTokens,
      inputUncachedCost: null,
      inputCachedCost: null,
      outputCost: null,
      imageInputCost: null,
      imageOutputCost: null,
    }
  }
  const textUncachedCost = tokensToUsd(textUncached, rate.input_uncached_per_mtok)
  const textCachedCost = tokensToUsd(textCached, rate.input_cached_per_mtok)
  const imageUncachedCost = tokensToUsd(imageUncached, rate.image_input_uncached_per_mtok)
  const imageCachedCost = tokensToUsd(imageCached, rate.image_input_cached_per_mtok)
  const textOutCost = tokensToUsd(textOut, rate.output_uncached_per_mtok)
  const imageOutCost = tokensToUsd(imageOut, rate.image_output_per_mtok)
  return {
    inputUncachedTokens,
    inputCachedTokens,
    outputTokens,
    inputUncachedCost: sumNullable([textUncachedCost, imageUncachedCost]),
    inputCachedCost: sumNullable([textCachedCost, imageCachedCost]),
    outputCost: sumNullable([textOutCost, imageOutCost]),
    imageInputCost: sumNullable([imageUncachedCost, imageCachedCost]),
    imageOutputCost: imageOutCost,
  }
}

export function formatUsd(n: number | null | undefined): string {
  if (n == null || !Number.isFinite(n)) return '—'
  if (n === 0) return '$0'
  const abs = Math.abs(n)
  // Always fixed-point (no scientific notation). More decimals for tiny amounts.
  if (abs < 0.01) return `$${n.toFixed(6)}`
  if (abs < 1) return `$${n.toFixed(4)}`
  return `$${n.toFixed(4)}`
}

/** Aggregated USD totals for a query (null per-row costs count as $0). */
export type CostQueryTotals = {
  /** All priced components: input uncached + input cached + output. */
  total: number
  /** Input uncached + input cached. */
  input: number
  inputUncached: number
  inputCached: number
  output: number
  imageInput: number
  imageOutput: number
  rows: number
  pricedRows: number
}

export function emptyCostQueryTotals(): CostQueryTotals {
  return {
    total: 0,
    input: 0,
    inputUncached: 0,
    inputCached: 0,
    output: 0,
    imageInput: 0,
    imageOutput: 0,
    rows: 0,
    pricedRows: 0,
  }
}

export function sumCostEstimates(
  records: Array<{
    provider_id?: string | null
    upstream_model?: string | null
    created_at: string
    input_tokens?: number | null
    cache_read_tokens?: number | null
    output_tokens?: number | null
    image_input_tokens?: number | null
    image_cached_tokens?: number | null
    image_output_tokens?: number | null
  }>,
  bindings: Array<{ provider_id: string; collection_id: string }>,
  rates: CostRateRow[],
): CostQueryTotals {
  const bindingMap = new Map(bindings.map((b) => [b.provider_id, b.collection_id]))
  const out = emptyCostQueryTotals()
  for (const rec of records) {
    out.rows++
    const collectionId = rec.provider_id ? bindingMap.get(rec.provider_id) : undefined
    const rate =
      collectionId && rec.upstream_model
        ? findRateAt(rates, collectionId, rec.upstream_model, rec.created_at)
        : null
    const est = estimateRecordCost(rec, rate)
    const iu = est.inputUncachedCost
    const ic = est.inputCachedCost
    const ou = est.outputCost
    if (iu != null || ic != null || ou != null) out.pricedRows++
    const iuN = iu ?? 0
    const icN = ic ?? 0
    const ouN = ou ?? 0
    out.inputUncached += iuN
    out.inputCached += icN
    out.output += ouN
    out.imageInput += est.imageInputCost ?? 0
    out.imageOutput += est.imageOutputCost ?? 0
    out.input += iuN + icN
    out.total += iuN + icN + ouN
  }
  return out
}
