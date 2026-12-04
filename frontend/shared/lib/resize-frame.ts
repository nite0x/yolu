// Coalesce pointer samples, including the last sample before pointerup.
export function createResizeFrame(win: Window, apply: (value: number) => void) {
  let frame: number | undefined
  let pending: number | undefined
  const flush = () => {
    if (frame !== undefined) win.cancelAnimationFrame(frame)
    frame = undefined
    const value = pending
    pending = undefined
    if (value !== undefined) apply(value)
  }
  return {
    set(value: number) {
      pending = value
      if (typeof win.requestAnimationFrame !== "function") flush()
      else if (frame === undefined) frame = win.requestAnimationFrame(flush)
    },
    flush,
    cancel() {
      pending = undefined
      flush()
    },
  }
}

// Some WebViews report an unfocused document during a focus transfer into a
// reader even while native pointer capture continues delivering drag events.
export function onResizeWindowBlur(doc: Document, captured: () => boolean, cancel: () => void) {
  const win = doc.defaultView
  let timer: number | undefined
  const blur = () => {
    win?.clearTimeout(timer)
    timer = win?.setTimeout(() => { if (!doc.hasFocus() && !captured()) cancel() }, 0)
  }
  const visibility = () => { if (doc.hidden) cancel() }
  win?.addEventListener("blur", blur)
  win?.addEventListener("pagehide", cancel)
  doc.addEventListener("visibilitychange", visibility)
  return () => {
    win?.clearTimeout(timer)
    win?.removeEventListener("blur", blur)
    win?.removeEventListener("pagehide", cancel)
    doc.removeEventListener("visibilitychange", visibility)
  }
}
