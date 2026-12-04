import {uiText} from "@/shared/i18n"
import type {Root} from "react-dom/client"
import {createRecoverableRoot as createRoot} from "@/shared/ui/feedback/root"
import {flushSync} from "react-dom"
import {ListTodo, FolderGit2, PanelLeftClose, PanelLeftOpen, Settings, SquarePen, Ticket} from "lucide-react"
import {Tooltip, TooltipContent, TooltipProvider, TooltipTrigger} from "@/shared/ui/primitives/tooltip"
import {setupSplitResize} from "@/shared/lib/split-resize"
import {LayoutRoot, type LayoutRootProps} from "@/app/pane-layout/components/layout-root"
import {resolveDropTarget} from "@/app/pane-layout/interactions/drag-and-drop"
import {matchPaneShortcut} from "@/app/pane-layout/interactions/shortcuts"
import {findGroupForConversation, isMultiPaneLayout} from "@/app/pane-layout/model/groups"
import {createInitialLayout, movePane, resizeSplit} from "@/app/pane-layout/model/operations"
import {canSplitPaneInDirection, countPanes, findNode, findPane, findPaneByConversationId, listPanes, layoutFitsViewport} from "@/app/pane-layout/model/tree"
import {resourceContent, resourceSnapshot, resourceIdentity} from "@/app/pane-layout/model/content"
import {DEFAULT_LAYOUT_CONSTRAINTS} from "@/app/pane-layout/model/types"
import {createPaneLayoutPersistence} from "@/app/pane-layout/persistence/serializer"
import {createPaneLayoutStore} from "@/app/pane-layout/state/layout-store"
import {computeLayoutView, getPaneCapabilities} from "@/app/pane-layout/state/selectors"
import {RightPanel, type RightPanelProps} from "@/app/right-panel/right-panel"
import {resourceFromSnapshot, resourceSnapshot as rightResourceSnapshot} from "@/app/right-panel/registry"
import {createInitialRightPanelState, createRightPanelStore} from "@/app/right-panel/store"
import {DEFAULT_RIGHT_PANEL_WIDTH, MAX_RIGHT_PANEL_WIDTH, MIN_RIGHT_PANEL_WIDTH} from "@/app/right-panel/types"

export { setupSplitResize }
export { createGlobalSearch } from "./search-loader"

const roots = new WeakMap<HTMLElement, Root>()
const destinations = [
  { view: "projects", label: "项目", Icon: FolderGit2 },
  { view: "issues", label: "Issues", Icon: Ticket },
  { view: "tasks", label: "任务", Icon: ListTodo },
] as const
type Destination = typeof destinations[number]["view"] | "sessions" | "settings"
type RefreshResult = "updated" | "pending" | "failed" | "cancelled"
interface WindowChromeProps {
  ready: boolean
  sidebarExpanded?: boolean
  toggleSidebar?: () => void
  activeView?: string
  canGoBack?: boolean
  canGoForward?: boolean
  back?: () => void
  forward?: () => void
  navigate: (view: Destination) => void
  createConversation?: (placement: "current" | "split") => void
  canCreateConversation?: boolean
  canSplitConversation?: boolean
  search?: (trigger: HTMLButtonElement) => void
  appMenu?: (trigger: HTMLButtonElement) => void
  refresh?: () => Promise<RefreshResult>
  rightPanelOpen?: boolean
  rightPanelTabCount?: number
  toggleRightPanel?: () => void
}
function WindowChrome(props: WindowChromeProps) {
  const sidebarLabel = props.sidebarExpanded ? uiText("收起侧栏") : uiText("展开侧栏")
  const settingsActive = props.activeView === "settings"
  const settingsLabel = uiText("设置")
  const settingsButton = <button type="button" className="window-utility-button window-sidebar-settings"
    data-view="settings" aria-label={settingsLabel} aria-current={settingsActive ? "page" : undefined}
    disabled={!props.ready} onClick={() => props.navigate(settingsActive ? "sessions" : "settings")}>
    <Settings aria-hidden="true" /><span className="window-sidebar-footer-label">{settingsLabel}</span>
  </button>
  return <TooltipProvider delayDuration={450}><div className="window-header-row">
    <div className="window-header-leading">
      {props.toggleSidebar && <Tooltip>
        <TooltipTrigger asChild><button type="button" className="window-utility-button window-sidebar-toggle"
          aria-label={sidebarLabel} aria-expanded={!!props.sidebarExpanded} aria-controls="workspaceSharedList"
          onClick={props.toggleSidebar}>
          {props.sidebarExpanded ? <PanelLeftClose aria-hidden="true" /> : <PanelLeftOpen aria-hidden="true" />}
        </button></TooltipTrigger>
        <TooltipContent side="right" className="window-header-tooltip">{sidebarLabel}</TooltipContent>
      </Tooltip>}
      {props.toggleSidebar && <span className="window-header-divider" aria-hidden="true" />}
      <nav className="window-destinations" aria-label={uiText("主导航")}>
        {destinations.map(({view, label, Icon}) => <Tooltip key={view}>
          <TooltipTrigger asChild><button type="button" className="window-utility-button"
            data-view={view} aria-label={uiText(label)} aria-current={props.activeView === view ? "page" : undefined}
            disabled={!props.ready} onClick={() => props.navigate(view)}><Icon aria-hidden="true" /></button></TooltipTrigger>
          <TooltipContent side={props.sidebarExpanded ? "bottom" : "right"} className="window-header-tooltip">{uiText(label)}</TooltipContent>
        </Tooltip>)}
      </nav>
      {props.createConversation && <div className="window-conversation-actions" role="group" aria-label={uiText("对话创建")}>
        <Tooltip>
          <TooltipTrigger asChild><button type="button" className="window-utility-button" aria-label={uiText("新建对话")}
            disabled={!props.canCreateConversation} onClick={() => props.createConversation?.("current")}>
            <SquarePen aria-hidden="true" />
          </button></TooltipTrigger>
          <TooltipContent side={props.sidebarExpanded ? "bottom" : "right"} className="window-header-tooltip">{uiText("新建对话")}</TooltipContent>
        </Tooltip>
      </div>}
    </div>
    <div className="window-sidebar-footer">
      {props.sidebarExpanded ? settingsButton : <Tooltip>
        <TooltipTrigger asChild>{settingsButton}</TooltipTrigger>
        <TooltipContent side="right" className="window-header-tooltip">{settingsLabel}</TooltipContent>
      </Tooltip>}
    </div>
  </div></TooltipProvider>
}
export function renderChrome(container: HTMLElement, props: WindowChromeProps) {
  let root = roots.get(container)
  if (!root) { root = createRoot(container); roots.set(container, root) }
  flushSync(() => root.render(<WindowChrome {...props} />))
}

export function renderPaneLayout(container: HTMLElement, props: LayoutRootProps | null) {
  let root = roots.get(container)
  if (!root) { root = createRoot(container); roots.set(container, root) }
  flushSync(() => root.render(props ? <LayoutRoot {...props} /> : null))
}

export function renderRightPanel(container: HTMLElement, props: RightPanelProps | null) {
  let root = roots.get(container)
  if (!root) { root = createRoot(container); roots.set(container, root) }
  flushSync(() => root.render(props ? <RightPanel {...props} /> : null))
}

export const paneLayout = {
  constraints: DEFAULT_LAYOUT_CONSTRAINTS,
  resourceContent,
  resourceSnapshot,
  resourceIdentity,
  createInitialLayout,
  movePane,
  resizeSplit,
  layoutFitsViewport,
  createStore: createPaneLayoutStore,
  createPersistence: createPaneLayoutPersistence,
  computeLayoutView,
  getPaneCapabilities,
  canSplitPaneInDirection,
  findGroupForConversation,
  isMultiPaneLayout,
  findNode,
  findPane,
  findPaneByConversationId,
  listPanes,
  countPanes,
  resolveDropTarget,
  matchPaneShortcut,
  render: renderPaneLayout,
}

export const rightPanel = {
  fromSnapshot: resourceFromSnapshot,
  snapshot: rightResourceSnapshot,
  defaultWidth: DEFAULT_RIGHT_PANEL_WIDTH,
  minWidth: MIN_RIGHT_PANEL_WIDTH,
  maxWidth: MAX_RIGHT_PANEL_WIDTH,
  createInitialState: createInitialRightPanelState,
  createStore: createRightPanelStore,
  render: renderRightPanel,
}

export { conversationDefaults } from "@/shared/lib/preferences"
