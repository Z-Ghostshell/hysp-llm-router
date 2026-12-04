/** Parse comma- or newline-separated allowlist input. */
export function parseAllowlistInput(raw: string): string[] {
  return raw
    .split(/[,\n]/)
    .map((s) => s.trim())
    .filter(Boolean)
}

/** Mirrors Go filepath.Match semantics for model id globs (no path separators). */
function globMatch(pattern: string, model: string): boolean {
  const p = pattern.trim()
  if (p === '' || p === '*') return true

  let re = '^'
  let i = 0
  while (i < p.length) {
    const c = p[i]
    if (c === '*') {
      re += '.*'
      i++
      continue
    }
    if (c === '?') {
      re += '.'
      i++
      continue
    }
    if (c === '[') {
      const close = p.indexOf(']', i + 1)
      if (close === -1) {
        re += '\\['
        i++
        continue
      }
      re += p.slice(i, close + 1)
      i = close + 1
      continue
    }
    re += c.replace(/[\\^$+.|(){}]/g, '\\$&')
    i++
  }
  re += '$'
  try {
    return new RegExp(re).test(model)
  } catch {
    return false
  }
}

/** True when allowlist is empty (all models) or model matches a glob pattern. */
export function modelAllowedByPatterns(allowlist: string[], model: string): boolean {
  if (allowlist.length === 0) return true
  const id = model.trim()
  if (!id) return false
  return allowlist.some((pattern) => globMatch(pattern, id))
}

/** Append a literal model id to a comma-separated allowlist string. */
export function appendAllowlistPattern(current: string, pattern: string): string {
  const patterns = parseAllowlistInput(current)
  if (patterns.includes(pattern)) return current
  const next = [...patterns, pattern]
  return next.join(', ')
}
