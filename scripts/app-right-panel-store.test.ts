import {test} from "node:test"
import assert from "node:assert/strict"
import {createRightPanelStore, sanitizeRightPanelState, serializeRightPanelState} from "../frontend/app/right-panel/store"

const persisted = (state: ReturnType<ReturnType<typeof createRightPanelStore>["getState"]>) =>
  JSON.parse(JSON.stringify(serializeRightPanelState(state)))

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
