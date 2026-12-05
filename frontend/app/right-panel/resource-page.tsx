import {useEffect, useRef, useState} from "react"
import {postPageMessage, readPageMessage, type PageMessage, type PageSnapshot} from "@/core/page-protocol"
import {Button} from "@/shared/ui/primitives/button"
import {uiText} from "@/shared/i18n"
import {resourceSnapshot} from "./registry"
import type {RightPanelTab} from "./types"

export interface ResourcePageProps {
  tab: RightPanelTab
  active: boolean
  onPageOpen: (message: Extract<PageMessage, {type: "workhub:page-open"}>) => void
  onConversationsOpen?: (message: Extract<PageMessage, {type: "workhub:conversations-open"}>) => void
  onShortcut: (event: KeyboardEvent) => void
  onGlobalSearch: () => void
  onPageState: (tabId: string, snapshot: PageSnapshot) => void
}

/** Reuse the retained project/Issue page and its existing feature controllers. */
export function ResourcePage(props: ResourcePageProps) {
  const frame = useRef<HTMLIFrameElement>(null)
  const latest = useRef(props)
  latest.current = props
  const [attempt, setAttempt] = useState(0)
  const [status, setStatus] = useState<"loading" | "ready" | "failed">("loading")
  const {tab, active} = props
  const route = resourceSnapshot(tab).route
  const url = new URL("/", location.href)
  url.searchParams.set("app-page", `resource-${tab.id}`)
  url.searchParams.set("app-resource", "1")
  url.searchParams.set("environment", tab.environment)
  if (document.documentElement.hasAttribute("data-workhub-desktop")) url.searchParams.set("app-desktop", "1")
  url.hash = route

  // biome-ignore lint/correctness/useExhaustiveDependencies: Retrying remounts the iframe and must renew its handshake and timeout.
  useEffect(() => {
    setStatus("loading")
    const element = frame.current
    let pageDocument: Document | null = null
    const shortcut = (event: KeyboardEvent) => {if (latest.current.active) latest.current.onShortcut(event)}
    const timeout = window.setTimeout(() => setStatus("failed"), 20000)
    const receive = (event: MessageEvent) => {
      if (event.origin !== location.origin || event.source !== frame.current?.contentWindow) return
      const message = readPageMessage(event.data)
      if (!message) return
      const current = latest.current
      if (message.type === "workhub:page-ready") {
        pageDocument?.removeEventListener("keydown", shortcut)
        pageDocument = element?.contentDocument || null
        pageDocument?.addEventListener("keydown", shortcut)
        const target = element?.contentWindow
        if (target) postPageMessage(target, location.origin, "workhub:page-restore", {snapshot: resourceSnapshot(current.tab), active: current.active})
      } else if (message.type === "workhub:page-restored") {
        clearTimeout(timeout)
        setStatus("ready")
      } else if (message.type === "workhub:page-open") current.onPageOpen(message)
      else if (message.type === "workhub:conversations-open") current.onConversationsOpen?.(message)
      else if (message.type === "workhub:global-search" && current.active) current.onGlobalSearch()
      else if (message.type === "workhub:page-state") current.onPageState(current.tab.id, message.snapshot)
    }
    window.addEventListener("message", receive)
    return () => {
      clearTimeout(timeout)
      window.removeEventListener("message", receive)
      pageDocument?.removeEventListener("keydown", shortcut)
      const target = element?.contentWindow
      if (target) postPageMessage(target, location.origin, "workhub:page-closing", {})
    }
  }, [attempt])

  useEffect(() => {
    const target = frame.current?.contentWindow
    if (target && status === "ready") postPageMessage(target, location.origin, "workhub:page-active", {active})
  }, [active, status])

  return <div className="resource-page-host">
    {status !== "ready" && <div className="resource-page-status" role={status === "failed" ? "alert" : "status"}>
      {status === "loading" ? uiText("正在加载资源…") : <>{uiText("资源加载失败，请重试或关闭此标签页。")}<Button size="sm" onClick={() => setAttempt(value => value + 1)}>{uiText("重试")}</Button></>}
    </div>}
    <iframe ref={frame} key={attempt} className="resource-page-frame" title={tab.title} src={url.href} />
  </div>
}
