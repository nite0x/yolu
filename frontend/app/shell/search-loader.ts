import {uiText} from "@/shared/i18n"
import type {createGlobalSearch as createSearch, SearchOptions} from "./search"
import {readRecent, rememberSearchResource, type Snapshot} from "./search-resources"

// Search has its own React root. Load its command menu and message-search UI
// independently of the critical pane-layout bundle.
export function createGlobalSearch(dialog: HTMLDialogElement, options: SearchOptions) {
  let recent = readRecent()
  let instance: ReturnType<typeof createSearch> | undefined
  let pending: Promise<ReturnType<typeof createSearch>> | undefined
  function load() {
    const modulePath = "/ui/search/search.js"
    pending ||= import(/* @vite-ignore */ modulePath).then((module: {createGlobalSearch: typeof createSearch}) => {
      instance = module.createGlobalSearch(dialog, options, recent)
      return instance
    }).catch(error => { pending = undefined; throw error })
    return pending
  }
  function open(trigger?: HTMLElement, selection?: Parameters<ReturnType<typeof createSearch>["open"]>[1]) {
    if (instance) { instance.open(trigger, selection); return }
    const status = document.createElement("p")
    status.className = "global-search-status"
    status.setAttribute("role", "status")
    status.textContent = uiText("正在加载…")
    dialog.replaceChildren(status)
    if (!dialog.open) dialog.showModal()
    void load().then(search => {
      // Escape while loading keeps the menu closed.
      if (!dialog.open) return
      dialog.close()
      search.open(trigger, selection)
    }).catch(() => {
      status.textContent = uiText("部分搜索结果暂不可用")
      const retry = document.createElement("button")
      retry.textContent = uiText("重试")
      retry.onclick = () => open(trigger, selection)
      dialog.append(retry)
    })
  }
  return {
    open,
    remember(snapshot: Snapshot) {
      if (instance) instance.remember(snapshot)
      else recent = rememberSearchResource(snapshot, recent)
    },
    recentConversations() { return instance?.recentConversations() || [] },
    preload() { void load().then(search => search.preload()).catch(() => {}) },
  }
}
