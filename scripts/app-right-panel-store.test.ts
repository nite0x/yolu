import {test} from "node:test"
import assert from "node:assert/strict"
import {createRightPanelStore, sanitizeRightPanelState, serializeRightPanelState} from "../frontend/app/right-panel/store"

const persisted = (state: ReturnType<ReturnType<typeof createRightPanelStore>["getState"]>) =>
  JSON.parse(JSON.stringify(serializeRightPanelState(state)))

test("docking survives closing the last tab and preserves the layout of legacy panels", () => {
  const store = createRightPanelStore()
  assert.equal(store.getState().docked, false)
  store.setDocked(true)
  store.openTab({kind: "project-list", cwd: ""})
  store.closeAllTabs()
  const restored = createRightPanelStore(persisted(store.getState()))
  assert.equal(restored.getState().docked, true)
  assert.equal(restored.getState().open, false)
  restored.setDocked(false)
  assert.equal(createRightPanelStore(persisted(restored.getState())).getState().docked, false)
  assert.equal(sanitizeRightPanelState({tabs: [], width: 600}).docked, true)
})

test("updating a tab to an existing file uses the same identity as opening and restoring", () => {
  const store = createRightPanelStore()
  const base = {kind: "file" as const, environment: "local", cwd: "/repo", projectId: "p", mode: "all" as const}
  const a = store.openTab({...base, path: "a.ts"})!
  const b = store.openTab({...base, path: "b.ts"})!
  store.activateTab(a.id)
  store.updateTab(a.id, {path: "b.ts"})
  assert.equal(store.getState().tabs.length, 1)
  assert.equal(store.getState().activeTabId, b.id)
  assert.deepEqual(persisted(sanitizeRightPanelState(store.getState())), persisted(store.getState()))
  const staged = store.openTab({...base, path: "b.ts", mode: "index"})!
  const remote = store.openTab({...base, path: "b.ts", environment: "remote"})!
  assert.equal(store.getState().tabs.length, 3)
  let updates = 0
  store.subscribe(() => {updates++})
  store.updateTab(remote.id, {path: "b.ts", mode: "all"})
  assert.equal(updates, 0, "unchanged selection must not notify persistence or rerender consumers")
  store.closeTab(b.id)
  assert.deepEqual(store.getState().tabs.map(tab => tab.id), [staged.id, remote.id])
})

test("resource identity survives title changes and conversation switches, with checkout and environment isolation", () => {
  const store = createRightPanelStore()
  const first = store.openTab({cwd:"/repo",sessionId:"one",path:"src/../README.md"})!
  const again = store.openTab({cwd:"/repo/",projectId:"p",path:"/repo/README.md",title:"Renamed"})!
  assert.equal(again.id, first.id)
  assert.equal(again.projectId, "p")
  assert.equal(again.sessionId, undefined, "project readers must not depend on a conversation being retained")
  assert.equal(store.openTab({kind:"project",cwd:"",projectId:"p",title:"A"})?.id,
    store.openTab({kind:"project",cwd:"/ignored",projectId:"p",title:"B"})?.id)
  const other = store.openTab({cwd:"/worktree",projectId:"p",path:"README.md"})!
  const remote = store.openTab({cwd:"/repo",environment:"remote",projectId:"p",path:"README.md"})!
  assert.notEqual(other.id, first.id)
  assert.notEqual(remote.id, first.id)
  assert.equal(store.getState().tabs.length, 4)
})

test("pinned tabs, resource view choices, order and focus geometry survive serialization", () => {
  const store = createRightPanelStore()
  const a = store.openTab({kind:"project-list",cwd:""})!
  const b = store.openTab({kind:"project",projectId:"p",cwd:""})!
  const c = store.openTab({kind:"issue-list",cwd:""})!
  store.togglePinned(a.id)
  store.setViewState(a.id, {search:"example", filter:"dirty", scrollTop:123})
  store.setWidth(725)
  store.setDisplayMode("expanded")
  store.setDisplayMode("focus")
  store.closeOtherTabs(c.id)
  assert.deepEqual(store.getState().tabs.map(tab => tab.id), [a.id,c.id])
  assert(!store.getState().tabs.some(tab => tab.id === b.id))
  const restored = createRightPanelStore(persisted(store.getState()))
  assert.deepEqual(persisted(restored.getState()), persisted(store.getState()))
  assert.equal(restored.getState().focusReturnMode,"expanded")
  restored.openTab({kind:"project",projectId:"new",cwd:""})
  assert.equal(restored.getState().width,725,"opening another resource retains a manual width")
  restored.setOpen(false)
  assert.equal(restored.getState().tabs.length,3)
})

test("invalid restored resources are isolated and opening at capacity never discards tabs", () => {
  const store = createRightPanelStore()
  for(let i=0; i<24; i++) store.openTab({kind:"project",projectId:`p-${i}`,cwd:""})
  const before = store.getState()
  assert.equal(store.openTab({kind:"issue-list",cwd:""}),null)
  assert.equal(store.getState(),before)
  const restored = sanitizeRightPanelState({tabs:[{id:"invalid",kind:"project",projectId:"../escape",cwd:""},...before.tabs],activeTabId:"invalid",width:NaN,open:true})
  assert.equal(restored.tabs.length,24)
  assert.equal(restored.activeTabId,restored.tabs[0].id)
  assert.equal(restored.width,500)
})

test("legacy widths remain user preferences and view metadata cannot fill the layout envelope", () => {
  const store=createRightPanelStore(sanitizeRightPanelState({width:730,tabs:[]}))
  store.openTab({kind:"project-list",cwd:""})
  assert.equal(store.getState().width,730)
  for(let i=0;i<23;i++) {
    const tab=store.openTab({kind:"project",projectId:`project-${i}`,cwd:""})!
    store.setViewState(tab.id,{search:"搜索".repeat(1000),expanded:Array.from({length:40},()=>"/directory/".repeat(400))})
  }
  assert(Buffer.byteLength(JSON.stringify(serializeRightPanelState(store.getState())))<48*1024)
})

test("Task and Issue detail tabs retain independent identity and routes across restoration", () => {
  const store = createRightPanelStore()
  const task = store.openTab({kind: "task", cwd: "", resourceId: "task-1", route: "/tasks/task-1", title: "Original"})!
  const issue = store.openTab({kind: "issue", cwd: "", resourceId: "issue-1", route: "/issues/issue-1"})!
  const again = store.openTab({kind: "task", cwd: "", resourceId: "task-1", route: "/tasks/task-1", title: "Updated"})!
  assert.equal(again.id, task.id)
  assert.notEqual(issue.id, task.id)
  assert.equal(store.getState().tabs.length, 2)
  assert.equal(store.openTab({kind: "task", cwd: "", resourceId: "../bad"}), null)
  const restored = createRightPanelStore(persisted(store.getState()))
  assert.deepEqual(restored.getState().tabs.map(tab => [tab.kind, tab.resourceId, tab.route]), [["task", "task-1", "/tasks/task-1"], ["issue", "issue-1", "/issues/issue-1"]])
  assert.equal(restored.openTab({kind: "task", cwd: "", resourceId: "task-1", environment: "other"})?.environment, "other")
  assert.equal(restored.getState().tabs.length, 3)
})

test("a restored task route cannot substitute another resource identity", () => {
  const restored = sanitizeRightPanelState({open: true, tabs: [{id: "one", kind: "task", cwd: "", resourceId: "t1", route: "/tasks/t2"}, {id: "two", kind: "issue", cwd: "", resourceId: "i1", route: "/tasks/i1"}]})
  assert.equal(restored.tabs.length, 2)
  assert(restored.tabs.every(tab => !tab.route))
})
