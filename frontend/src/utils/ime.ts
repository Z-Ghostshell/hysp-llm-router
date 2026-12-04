/**
 * True while an IME (e.g. Chinese / Japanese / Korean) is composing.
 * Enter during composition confirms a candidate — it must not submit forms,
 * send chat, or pick autocomplete.
 *
 * Checks both the React synthetic event and `nativeEvent`, plus `keyCode === 229`
 * for browsers that omit `isComposing` on the confirming keydown.
 *
 * Keep in sync with fe-projects/_shared/ime.ts (this project's Docker context is
 * fe-projects/llm-router-gw only, so it cannot import ../_shared).
 */
export function isImeComposing(e: {
  isComposing?: boolean
  keyCode?: number
  nativeEvent?: { isComposing?: boolean; keyCode?: number }
}): boolean {
  if (e.isComposing || e.keyCode === 229) return true
  const native = e.nativeEvent
  return !!native && (native.isComposing === true || native.keyCode === 229)
}
