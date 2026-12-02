import {uiText} from "@/shared/i18n"
import type {SettingsHost} from "../model/contracts"

interface SourceOwner {
  refresh: () => void
  dispose: () => void
}

/** Load provider settings only after the user opens Settings. */
export function mountLazyIssueSourceSettings(host: SettingsHost): SourceOwner {
  let owner: SourceOwner | undefined
  let loading = false
  let disposed = false
  const refresh = () => {
    if (disposed) return
    if (owner) {
      owner.refresh()
      return
    }
    if (loading || host.context().view !== "settings") return
    const container = document.getElementById("issueSourcesMount")
    if (!container) return
    loading = true
    const status = document.createElement("div")
    status.setAttribute("role", "status")
    status.className = "settings-help"
    status.textContent = uiText("正在加载资源…")
    container.replaceChildren(status)
    const path = "/ui/issue-sources.js"
    void import(/* @vite-ignore */ path)
      .then((module: {mountIssueSourceSettings: (host: SettingsHost) => SourceOwner}) => {
        loading = false
        if (disposed) return
        owner = module.mountIssueSourceSettings(host)
        owner.refresh()
      })
      .catch(() => {
        loading = false
        if (disposed) return
        const message = document.createElement("div")
        message.setAttribute("role", "alert")
        message.className = "settings-help"
        message.textContent = uiText("资源加载失败，请重试或关闭此标签页。")
        const retry = document.createElement("button")
        retry.type = "button"
        retry.textContent = uiText("重试")
        retry.onclick = refresh
        message.append(retry)
        container.replaceChildren(message)
      })
  }
  return {
    refresh,
    dispose() {
      disposed = true
      owner?.dispose()
    },
  }
}
