import assert from "node:assert/strict"
import {createRequire} from "node:module"
import {test} from "node:test"
import {build} from "esbuild"

const {JSDOM, VirtualConsole} = createRequire(import.meta.url)("jsdom")
const output = build({
  stdin: {
    contents: `import {createRoot} from 'react-dom/client'; import {flushSync} from 'react-dom';
  import {ConversationTaskReference} from './frontend/features/conversations/ui/task-reference';
  window.root = createRoot(document.getElementById('pane'));
  window.mount = () => flushSync(() => window.root.render(<ConversationTaskReference controller={window.controller} />));`,
    resolveDir: process.cwd(),
    loader: "tsx",
  },
  bundle: true,
  write: false,
  format: "iife",
  jsx: "automatic",
  define: {"process.env.NODE_ENV": '"production"'},
})
const settle = () => new Promise((resolve) => setTimeout(resolve, 25))
async function fixture(navigation = true) {
  const dom = new JSDOM('<div id="pane"></div>', {
    runScripts: "outside-only",
    pretendToBeVisual: true,
    virtualConsole: new VirtualConsole(),
    url: "http://localhost/",
  })
  const w = dom.window
  const requests: {path: string; signal: AbortSignal}[] = []
  const opened: string[] = []
  const listeners = new Set<() => void>()
  const visibilityListeners = new Set<EventListener>()
  const add = w.addEventListener.bind(w)
  const remove = w.removeEventListener.bind(w)
  w.addEventListener = (type: string, listener: EventListener, options: unknown) => {
    if (type === "workhub:page-visibility") visibilityListeners.add(listener)
    add(type, listener, options)
  }
  w.removeEventListener = (type: string, listener: EventListener, options: unknown) => {
    if (type === "workhub:page-visibility") visibilityListeners.delete(listener)
    remove(type, listener, options)
  }
  w.sessionID = "session/one"
  w.tasks = [{id: "task-one", title: "First linked task", status: "pending"}]
  w.controller = {
    getSnapshot: () => ({session: {id: w.sessionID}}),
    subscribe: (listener: () => void) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    options: {
      ...(navigation ? {openTask: (id: string) => opened.push(id)} : {}),
      request: (path: string, options: {signal: AbortSignal}) => {
        requests.push({path, signal: options.signal})
        if (w.defer)
          return new Promise((resolve) => {
            w.release = resolve
          })
        return Promise.resolve({tasks: w.tasks})
      },
    },
  }
  w.eval((await output).outputFiles[0].text)
  w.mount()
  await settle()
  let mounted = true
  const unmount = () => {
    if (mounted) {
      w.root.unmount()
      mounted = false
    }
  }
  return {
    w,
    requests,
    opened,
    listeners,
    visibilityListeners,
    unmount,
    close: () => {
      unmount()
      w.close()
    },
  }
}

test("conversation task navigation reads the tasks envelope and refreshes on visibility without remounting", async () => {
  const {w, requests, opened, close} = await fixture()
  try {
    assert.equal(requests[0].path, "/api/sessions/session%2Fone/tasks")
    const nav = w.document.querySelector('nav[aria-label="关联任务"]')
    assert(nav)
    nav.querySelector("button").click()
    assert.deepEqual(opened, ["task-one"])
    w.tasks = [{id: "task-two", title: "Newly linked task", status: "running"}]
    w.dispatchEvent(new w.Event("workhub:page-visibility"))
    await settle()
    assert.equal(requests.length, 2)
    assert.equal(w.document.querySelector('nav[aria-label="关联任务"]'), nav)
    assert(nav.textContent.includes("Newly linked task"))
    nav.querySelector("button").click()
    assert.deepEqual(opened, ["task-one", "task-two"])
  } finally {
    close()
  }
})

test("inactive task references cancel reads and clean up pending work on unmount", async () => {
  const {w, requests, listeners, visibilityListeners, unmount, close} = await fixture()
  try {
    assert.equal(visibilityListeners.size, 1)
    w.document.documentElement.setAttribute("data-workspace-inactive", "")
    w.dispatchEvent(new w.Event("workhub:page-visibility"))
    assert.equal(requests[0].signal.aborted, true)
    assert.equal(requests.length, 1)
    w.defer = true
    w.document.documentElement.removeAttribute("data-workspace-inactive")
    w.dispatchEvent(new w.Event("workhub:page-visibility"))
    await settle()
    assert.equal(requests.length, 2)
    const pending = requests[1].signal
    unmount()
    assert.equal(pending.aborted, true)
    assert.equal(listeners.size, 0)
    assert.equal(visibilityListeners.size, 0)
    w.release({tasks: [{id: "late", title: "Stale task", status: "completed"}]})
    await settle()
    w.dispatchEvent(new w.Event("workhub:page-visibility"))
    await settle()
    assert.equal(requests.length, 2)
    assert.equal(w.document.querySelector(".chat-task-references"), null)
  } finally {
    close()
  }
})

test("ordinary conversation hosts without task navigation do not fetch optional references", async () => {
  const {w, requests, close} = await fixture(false)
  try {
    assert.equal(requests.length, 0)
    assert.equal(w.document.querySelector(".chat-task-references"), null)
  } finally {
    close()
  }
})
