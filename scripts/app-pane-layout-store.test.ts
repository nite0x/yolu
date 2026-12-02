import assert from "node:assert/strict"
import { test } from "node:test"
import { createInitialLayout } from "../frontend/app/pane-layout/model/operations"
import { countPanes, findPane } from "../frontend/app/pane-layout/model/tree"
import type { SplitNode } from "../frontend/app/pane-layout/model/types"
import {
  createPaneLayoutPersistence,
  deserializePaneLayout,
  layoutStorageKey,
  serializePaneLayout,
} from "../frontend/app/pane-layout/persistence/serializer"
import { createPaneLayoutStore } from "../frontend/app/pane-layout/state/layout-store"
import {
  computeLayoutView,
  getPaneCapabilities,
} from "../frontend/app/pane-layout/state/selectors"

test("store separates durable LayoutState from transient InteractionState", () => {
  const store = createPaneLayoutStore(
    createInitialLayout({ type: "conversation", conversationId: "c1" }, "p1"),
  )
  let layoutEvents = 0
  let totalEvents = 0
  store.subscribe(() => {
    totalEvents += 1
  })
  store.subscribeLayout(() => {
    layoutEvents += 1
  })

  const p2 = store.split("p1", "right", { newPaneId: "p2", splitId: "s1", ratio: 0.35 })
  assert.equal(p2, "p2")
  assert.equal(layoutEvents, 1)

  // Toggle maximize on p2 -> layout tree & ratio remain completely unchanged
  const beforeRoot = store.getLayout().root
  store.toggleMaximize("p2")
  assert.equal(store.getInteraction().maximizedPaneId, "p2")
  assert.equal(store.getLayout().root, beforeRoot)
  assert.equal((store.getLayout().root as SplitNode).ratio, 0.35)
  assert.equal(layoutEvents, 1, "maximizing already-active pane must not trigger durable layout save")

  const maximizedView = computeLayoutView(store.getLayout(), store.getInteraction(), {
    width: 1400,
    height: 900,
  })
  assert.deepEqual(
    maximizedView.visiblePanes.map(p => p.id),
    ["p2"],
  )
  assert.deepEqual(maximizedView.paneRects.get("p2"), { x: 0, y: 0, width: 1, height: 1 })
  assert.equal(maximizedView.dividers.length, 0)

  // Restore -> original tree, ratio, and both panes reappear intact
  store.toggleMaximize("p2")
  assert.equal(store.getInteraction().maximizedPaneId, null)
  const restoredView = computeLayoutView(store.getLayout(), store.getInteraction(), {
    width: 1400,
    height: 900,
  })
  assert.equal(restoredView.visiblePanes.length, 2)
  assert.ok(Math.abs(restoredView.paneRects.get("p1")!.width - 0.35) < 1e-6)
  assert.ok(totalEvents > layoutEvents)
})

test("canceling a drag leaves the layout tree untouched and committing executes the move", () => {
  const store = createPaneLayoutStore(
    createInitialLayout({ type: "conversation", conversationId: "c1" }, "p1"),
  )
  store.split("p1", "right", {
    newPaneId: "p2",
    splitId: "s1",
    content: { type: "conversation", conversationId: "c2" },
  })
  const before = store.getLayout()

  store.startDrag("p1")
  store.updateDropTarget({
    targetPaneId: "p2",
    zone: "bottom",
    previewRect: { x: 0.5, y: 0.5, width: 0.5, height: 0.5 },
  })
  store.cancelDrag()
  assert.equal(store.getLayout(), before)
  assert.equal(store.getInteraction().draggingPaneId, null)
  assert.equal(store.getInteraction().dropTarget, null)

  // Commit drag -> p1 moves below p2
  store.startDrag("p1")
  store.updateDropTarget({
    targetPaneId: "p2",
    zone: "bottom",
    previewRect: { x: 0.5, y: 0.5, width: 0.5, height: 0.5 },
  })
  assert.equal(store.commitDrag(), true)
  assert.equal((store.getLayout().root as SplitNode).direction, "vertical")
  assert.equal((store.getLayout().root as SplitNode).children[0].id, "p2")
  assert.equal((store.getLayout().root as SplitNode).children[1].id, "p1")
  assert.equal(store.getLayout().activePaneId, "p1")
})

test("compact viewport switches to focus mode without losing underlying layout tree", () => {
  const store = createPaneLayoutStore(
    createInitialLayout({ type: "conversation", conversationId: "c1" }, "p1"),
  )
  store.split("p1", "right", { newPaneId: "p2", splitId: "s1", ratio: 0.4 })

  const narrow = computeLayoutView(store.getLayout(), store.getInteraction(), {
    width: 600,
    height: 800,
  })
  assert.equal(narrow.isCompactFocusMode, true)
  assert.equal(narrow.allPanes.length, 2)
  assert.deepEqual(
    narrow.visiblePanes.map(p => p.id),
    ["p2"],
  )
  const narrowCaps = getPaneCapabilities(
    store.getLayout(),
    store.getInteraction(),
    "p2",
    { width: 600, height: 800 },
  )
  assert.equal(narrowCaps.canSplit, false)
  assert.equal(narrowCaps.canZoom, false)

  // Widening window restores original split and ratio untouched
  const wide = computeLayoutView(store.getLayout(), store.getInteraction(), {
    width: 1400,
    height: 800,
  })
  assert.equal(wide.isCompactFocusMode, false)
  assert.equal(wide.visiblePanes.length, 2)
  assert.ok(Math.abs(wide.paneRects.get("p1")!.width - 0.4) < 1e-6)
  assert.equal(countPanes(store.getLayout().root), 2)
  assert.ok(findPane(store.getLayout().root, "p1"))
})

test("persistence debounces rapid updates, retries remote failures, and prefers fresher timestamp", async () => {
  const storage = new Map<string, string>()
  const remoteWrites: { payload: string; keepalive?: boolean }[] = []
  let shouldFail = true
  let clock = 1000
  const persistence = createPaneLayoutPersistence({
    context: "workspace-main",
    debounceMs: 15,
    now: () => {
      clock += 10
      return clock
    },
    readLocal: key => storage.get(key) ?? null,
    writeLocal: (key, value) => {
      storage.set(key, value)
    },
    saveRemote: async (_ctx, payload, opts) => {
      if (shouldFail) throw new Error("network error")
      remoteWrites.push({ payload: JSON.stringify(payload), keepalive: opts?.keepalive })
    },
  })

  const store = createPaneLayoutStore(createInitialLayout({ type: "empty" }, "p1"))
  store.split("p1", "right", { newPaneId: "p2", splitId: "s1" })

  // Timer-driven debounce coalesces rapid updates into one save attempt
  for (const r of [0.42, 0.44, 0.46, 0.48, 0.62]) {
    store.resize("s1", r)
    persistence.scheduleSave(store.getLayout())
  }
  await new Promise(resolve => setTimeout(resolve, 35))
  assert.equal(remoteWrites.length, 0, "failed remote write does not mark remote synced")

  // Next flush retries with keepalive: true once network recovers
  shouldFail = false
  persistence.scheduleSave(store.getLayout())
  persistence.flush()
  await new Promise(resolve => setTimeout(resolve, 10))
  assert.equal(remoteWrites.length, 1)
  assert.equal(remoteWrites[0].keepalive, true)

  // Stale bootstrap with older updatedAt loses to fresher localStorage, and corrupt bootstrap falls back to localStorage
  const staleBootstrap = JSON.stringify({
    version: 1,
    context: "workspace-main",
    updatedAt: 500,
    layout: createInitialLayout({ type: "empty" }, "old"),
  })
  const reloaded = persistence.load(staleBootstrap)
  assert.equal(reloaded.restored, true)
  assert.ok(Math.abs((reloaded.layout.root as SplitNode).ratio - 0.62) < 1e-6)

  const corruptFallback = persistence.load("{bad-json")
  assert.equal(corruptFallback.restored, true)
  assert.ok(Math.abs((corruptFallback.layout.root as SplitNode).ratio - 0.62) < 1e-6)
  persistence.dispose()
})

test("closing a pane mid-drag or mid-resize clears stale transient interaction IDs", () => {
  const store = createPaneLayoutStore(createInitialLayout({ type: "empty" }, "p1"))
  store.split("p1", "right", { newPaneId: "p2", splitId: "s1" })
  store.startDrag("p2")
  store.setResizingSplit("s1")
  store.close("p2")
  assert.equal(store.getInteraction().draggingPaneId, null)
  assert.equal(store.getInteraction().dropTarget, null)
  assert.equal(store.getInteraction().resizingSplitId, null)
})

test("persistence normalizes context in storage keys, records, restore and remote saves", async t => {
  const layout = createInitialLayout({ type: "empty" }, "saved-pane")
  for (const [input, expected] of [["", "default"], [" \t ", "default"], [" workspace-main ", "workspace-main"]]) {
    assert.equal(layoutStorageKey(input), layoutStorageKey(expected))
    assert.equal(JSON.parse(serializePaneLayout(layout, input)).context, expected)
    const restored = deserializePaneLayout({ version: 1, context: input, layout }, expected)
    assert.equal(restored.degraded, false)
    assert.equal(restored.layout.activePaneId, "saved-pane")
    assert.equal(deserializePaneLayout({ version: 1, context: "other", layout }, input).degraded, true)
    const writes: string[] = []
    const persistence = createPaneLayoutPersistence({
      context: input, debounceMs: 0, readLocal: () => null, writeLocal: () => {},
      saveRemote: async (context, payload) => { writes.push(context, payload.context) },
    })
    t.after(() => persistence.dispose())
    persistence.scheduleSave(layout)
    await new Promise(resolve => setImmediate(resolve))
    assert.deepEqual(writes, [expected, expected])
  }
})

test("keepalive supersedes queued saves and late completions cannot regress remote synchronization", async t => {
  t.mock.timers.enable({ apis: ["setTimeout"] })
  const first = Promise.withResolvers<void>()
  const writes: { id: string; keepalive?: boolean }[] = []
  const persistence = createPaneLayoutPersistence({
    debounceMs: 250, now: () => 100, readLocal: () => null, writeLocal: () => {},
    saveRemote: async (_context, payload, options) => {
      writes.push({ id: payload.layout.activePaneId, keepalive: options?.keepalive })
      if (payload.layout.activePaneId === "old") await first.promise
    },
  })
  t.after(() => persistence.dispose())
  const old = createInitialLayout({ type: "empty" }, "old")
  const queued = createInitialLayout({ type: "empty" }, "queued")
  const latest = createInitialLayout({ type: "empty" }, "latest")
  persistence.scheduleSave(old)
  t.mock.timers.tick(250)
  await new Promise(resolve => setImmediate(resolve))
  persistence.scheduleSave(queued)
  t.mock.timers.tick(250)
  persistence.scheduleSave(latest)
  persistence.flush()
  assert.deepEqual(writes, [{ id: "old", keepalive: false }, { id: "latest", keepalive: true }])
  await new Promise(resolve => setImmediate(resolve))
  first.resolve()
  await new Promise(resolve => setImmediate(resolve))
  persistence.scheduleSave(latest)
  t.mock.timers.tick(250)
  await new Promise(resolve => setImmediate(resolve))
  assert.equal(writes.length, 2, "superseded queued saves and stale completions must not trigger old writes or retries")
})

test("returning to the last acknowledged layout still saves over an in-flight change", async t => {
  const changed = Promise.withResolvers<void>()
  const writes: string[] = []
  const persistence = createPaneLayoutPersistence({
    debounceMs: 0, readLocal: () => null, writeLocal: () => {},
    saveRemote: async (_context, payload) => {
      writes.push(payload.layout.activePaneId)
      if (payload.layout.activePaneId === "changed") await changed.promise
    },
  })
  t.after(() => persistence.dispose())
  const original = createInitialLayout({ type: "empty" }, "original")
  persistence.scheduleSave(original)
  await new Promise(resolve => setImmediate(resolve))
  persistence.scheduleSave(createInitialLayout({ type: "empty" }, "changed"))
  await new Promise(resolve => setImmediate(resolve))
  persistence.scheduleSave(original)
  changed.resolve()
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(writes, ["original", "changed", "original"])
})

test("implicit multi-pane groups preserve layouts across standalone switches and enforce 1:1 membership", async () => {
  const { createRightPanelStore } = await import("../frontend/app/right-panel/store")
  const store = createPaneLayoutStore(
    createInitialLayout({ type: "conversation", conversationId: "c1" }, "p1"),
  )
  // Splitting c1 + c2 automatically creates an implicit group.
  store.split("p1", "right", {
    newPaneId: "p2",
    splitId: "s1",
    ratio: 0.35,
    content: { type: "conversation", conversationId: "c2" },
  })
  const group1Id = store.getActiveGroupId()
  assert.ok(group1Id)
  assert.equal(Object.keys(store.getGroups()).length, 1)

  // Opening standalone c3 preserves group1 intact.
  const p3 = store.activateStandalone({ type: "conversation", conversationId: "c3" }, "p3")
  assert.equal(p3, "p3")
  assert.equal(store.getActiveGroupId(), null)
  assert.equal(countPanes(store.getLayout().root), 1)
  assert.ok(store.findGroupForConversation("c1"))
  assert.ok(store.findGroupForConversation("c2"))
  assert.equal(store.findGroupForConversation("c3"), null)

  // Switching back to group1 via c1 restores the exact layout and ratio.
  const match = store.findGroupForConversation("c1")!
  assert.equal(store.activateGroup(match.groupId, match.paneId), true)
  assert.equal(store.getLayout().activePaneId, "p1")
  assert.ok(Math.abs((store.getLayout().root as SplitNode).ratio - 0.35) < 1e-6)

  // Open standalone c3 again, then split c1 onto c3 -> c1 leaves group1, dissolving group1!
  store.activateStandalone({ type: "conversation", conversationId: "c3" }, "p3")
  store.split("p3", "right", {
    newPaneId: "p1-moved",
    splitId: "s2",
    content: { type: "conversation", conversationId: "c1" },
  })
  const group2Id = store.getActiveGroupId()
  assert.ok(group2Id && group2Id !== group1Id)
  assert.equal(store.findGroupForConversation("c2"), null, "group1 dissolved when only c2 remained")
  assert.equal(store.findGroupForConversation("c1")?.groupId, group2Id)
  assert.equal(store.findGroupForConversation("c3")?.groupId, group2Id)
  assert.equal(Object.keys(store.getGroups()).length, 1)

  // Persistence round-trip keeps groups and independent right panel tabs.
  const rightStore = createRightPanelStore()
  const tab1 = rightStore.openTab({ cwd: "/repo/a", projectId: "a", path: "src/index.ts", line: 10 })
  const tab2 = rightStore.openTab({ cwd: "/repo/b", projectId: "b", path: "src/index.ts", mode: "working" })
  assert.ok(tab1 && tab2 && tab1.id !== tab2.id)
  // Reopening same file focuses existing tab and bumps version.
  const reopened = rightStore.openTab({ cwd: "/repo/a", projectId: "a", path: "src/index.ts", line: 42 })
  assert.equal(reopened?.id, tab1.id)
  assert.equal(reopened?.line, 42)
  assert.equal(rightStore.getState().tabs.length, 2)

  const serialized = serializePaneLayout(store.getLayout(), "default", undefined, 1000, {
    groups: store.getGroups(),
    activeGroupId: store.getActiveGroupId(),
    rightPanel: rightStore.getState(),
  })
  const restored = deserializePaneLayout(serialized, "default")
  assert.equal(restored.degraded, false)
  assert.equal(restored.activeGroupId, group2Id)
  assert.equal(Object.keys(restored.groups).length, 1)
  assert.equal(restored.rightPanel.open, true)
  assert.equal(restored.rightPanel.tabs.length, 2)
  assert.equal(restored.rightPanel.activeTabId, tab1.id)
})


test("compact mode honors every nested leaf and saved ratio without mutating layout", () => {
  const store = createPaneLayoutStore(createInitialLayout({type:"conversation",conversationId:"one"},"p1"))
  store.split("p1","right",{newPaneId:"p2",splitId:"s1"})
  store.split("p2","right",{newPaneId:"p3",splitId:"s2"})
  const before=store.getLayout()
  assert.equal(computeLayoutView(before,store.getInteraction(),{width:900,height:800}).isCompactFocusMode,true)
  assert.equal(computeLayoutView(before,store.getInteraction(),{width:1440,height:800}).visiblePanes.length,3)
  assert.equal(store.getLayout(),before)
})

test("failed layout saves retry the latest state without another edit and stop after disposal", {timeout:3000}, async () => {
  let calls=0
  let finish=()=>{}
  const saved=new Promise<void>(resolve=>{finish=resolve})
  const states:string[]=[]
  const persistence=createPaneLayoutPersistence({debounceMs:0,retryDelaysMs:[5,5],writeLocal:()=>{},saveRemote:async()=>{if(++calls<3) throw new Error("offline")},onSaveStateChange:state=>{states.push(state);if(state==="saved")finish()}})
  persistence.scheduleSave(createInitialLayout())
  await saved
  assert.equal(calls,3)
  assert.equal(states.at(-1),"saved")
  persistence.dispose()
  const failures=createPaneLayoutPersistence({debounceMs:0,retryDelaysMs:[5],writeLocal:()=>{},saveRemote:async()=>{calls++;throw new Error("offline")}})
  failures.scheduleSave(createInitialLayout())
  await Promise.resolve()
  failures.dispose()
  const atDispose=calls
  await new Promise(resolve=>setTimeout(resolve,20))
  assert.equal(calls,atDispose)
})


test("moving a grouped conversation into a standalone pane evicts membership atomically", () => {
  const store=createPaneLayoutStore(createInitialLayout({type:"conversation",conversationId:"one"},"p1"))
  store.split("p1","right",{newPaneId:"p2",content:{type:"conversation",conversationId:"two"}})
  store.activateStandalone({type:"empty"},"target")
  const observed: boolean[]=[]
  store.subscribe(()=>observed.push(store.findGroupForConversation("one")===null))
  store.bindContent("target",{type:"conversation",conversationId:"one"})
  assert.deepEqual(observed,[true])
  assert.equal(store.findGroupForConversation("two"),null)
})

test("bounded save failures can be retried after network recovery without editing", async () => {
  let calls=0, offline=true
  const states:string[]=[]
  const persistence=createPaneLayoutPersistence({debounceMs:0,retryDelaysMs:[],writeLocal:()=>{},saveRemote:async()=>{calls++;if(offline) throw new Error("offline")},onSaveStateChange:state=>states.push(state)})
  const layout=createInitialLayout()
  persistence.scheduleSave(layout)
  await new Promise(resolve=>setTimeout(resolve,5))
  assert.equal(states.at(-1),"failed")
  offline=false
  persistence.retry()
  await new Promise(resolve=>setTimeout(resolve,5))
  assert.equal(calls,2)
  assert.equal(states.at(-1),"saved")
  persistence.dispose()
})

test("quota failures report actual copies and retry local writes after remote recovery", async t => {
  const storage = new Map<string, string>()
  let quotaExceeded = true, offline = true, localAttempts = 0, remoteAttempts = 0
  const original = Object.getOwnPropertyDescriptor(globalThis, "localStorage")
  Object.defineProperty(globalThis, "localStorage", {configurable:true, value:{
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => {
      localAttempts++
      if (quotaExceeded) throw new DOMException("Quota exceeded", "QuotaExceededError")
      storage.set(key, value)
    },
  }})
  t.after(() => {
    if (original) Object.defineProperty(globalThis, "localStorage", original)
    else Reflect.deleteProperty(globalThis, "localStorage")
  })
  const states: {state:string; localSaved:boolean; remoteSaved:boolean}[] = []
  const persistence = createPaneLayoutPersistence({
    debounceMs:0, retryDelaysMs:[],
    saveRemote:async () => {remoteAttempts++; if (offline) throw new Error("offline")},
    onSaveStateChange:(state, copies) => states.push({state, ...copies}),
  })
  t.after(() => persistence.dispose())
  persistence.scheduleSave(createInitialLayout({type:"empty"}, "quota"))
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(states.at(-1), {state:"failed", localSaved:false, remoteSaved:false})
  offline = false
  persistence.retry()
  await new Promise(resolve => setImmediate(resolve))
  assert.deepEqual(states.at(-1), {state:"failed", localSaved:false, remoteSaved:true})
  quotaExceeded = false
  persistence.retry()
  assert.deepEqual(states.at(-1), {state:"saved", localSaved:true, remoteSaved:true})
  assert.equal(localAttempts, 3)
  assert.equal(remoteAttempts, 2, "retrying the local copy must not resend an acknowledged remote copy")
  assert.equal(JSON.parse(storage.get(layoutStorageKey("default"))!).layout.activePaneId, "quota")
})

test("local-only failures retry automatically and bootstrap restores do not imply local saves", async t => {
  t.mock.timers.enable({apis:["setTimeout"]})
  let attempts = 0
  const local: string[] = []
  const states: string[] = []
  const layout = createInitialLayout({type:"empty"}, "bootstrap")
  const persistence = createPaneLayoutPersistence({
    debounceMs:0, retryDelaysMs:[10], readLocal:() => null,
    writeLocal:(_key, value) => {if (++attempts === 1) throw new Error("quota"); local.push(value)},
    onSaveStateChange:state => states.push(state),
  })
  t.after(() => persistence.dispose())
  persistence.load(serializePaneLayout(layout))
  persistence.scheduleSave(layout)
  assert.equal(states.at(-1), "retrying")
  t.mock.timers.tick(10)
  assert.equal(states.at(-1), "saved")
  assert.equal(local.length, 1)
})
