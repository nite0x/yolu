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
