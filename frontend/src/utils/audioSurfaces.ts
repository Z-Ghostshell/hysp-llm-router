/**
 * TTS dashboard helpers — badges / feature gates for speech models
 * (mirrors Vision badges from chatSurfaces for instruct-capable TTS).
 */

type AudioModelLike = {
  id?: string
  accounts?: string[]
  inbound_client_apis?: Array<{ id: string }>
}

const VOLCENGINE_ACCOUNT_HINTS = new Set(['volcengine-ark', 'volcengine'])

/** Models known to honour OpenAI-style `instructions` on POST /v1/audio/speech. */
export function modelSupportsTtsInstructions(
  row: AudioModelLike | undefined,
  modelId?: string,
): boolean {
  const id = (modelId ?? row?.id ?? '').trim()
  const accounts = row?.accounts ?? []
  if (accounts.some((a) => VOLCENGINE_ACCOUNT_HINTS.has(a))) {
    return true
  }
  // Doubao Seed TTS / ICL 2.0 (Ark) — instruct maps to context_texts.
  if (/^doubao-seed-(tts|icl)-2(\.|$)/i.test(id)) {
    return true
  }
  // OpenAI instruct TTS (gpt-4o-mini-tts and kin).
  if (/gpt-4o(-mini)?-tts/i.test(id)) {
    return true
  }
  return false
}

/** Badge chips for the TTS model picker (same visual role as Vision on chat). */
export function ttsModelBadges(row: AudioModelLike | undefined, modelId?: string): string[] {
  const badges: string[] = []
  if (modelSupportsTtsInstructions(row, modelId)) {
    badges.push('Instruct')
  }
  return badges
}

/** Known Doubao seed-tts-2.0 catalog partitions (YAML `group`). */
export const TTS_VOICE_GROUP_LABELS: Record<string, string> = {
  base: 'Base',
  icl: 'ICL roles',
  multilingual: 'Multilingual',
}

export function ttsVoiceGroupLabel(group: string): string {
  const g = group.trim()
  if (!g) return ''
  return TTS_VOICE_GROUP_LABELS[g] ?? g
}

/** Distinct non-empty groups from a voice catalog, stable order for known keys then alpha. */
export function uniqueTtsVoiceGroups(rows: Array<{ group?: string }>): string[] {
  const seen = new Set<string>()
  for (const r of rows) {
    const g = (r.group ?? '').trim()
    if (g) seen.add(g)
  }
  if (seen.size === 0) return []
  const preferred = ['base', 'icl', 'multilingual']
  const out: string[] = []
  for (const p of preferred) {
    if (seen.has(p)) {
      out.push(p)
      seen.delete(p)
    }
  }
  out.push(...[...seen].sort((a, b) => a.localeCompare(b)))
  return out
}
