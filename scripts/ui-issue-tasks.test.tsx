import assert from "node:assert/strict"
import {createRequire} from "node:module"
import {test} from "node:test"
import {build} from "esbuild"

const {JSDOM, VirtualConsole} = createRequire(import.meta.url)("jsdom")
const output = build({
  stdin: {
    contents: `import {createRoot} from 'react-dom/client'; import {flushSync} from 'react-dom';
      import {IssuesPage} from './frontend/features/issues/ui/page';
      window.root = createRoot(document.getElementById('pane'));
      window.mount = () => flushSync(() => window.root.render(<IssuesPage context={{request:window.request,environment:'local',route:'/issues/issue-one',active:true,projects:[],navigate:window.navigate,openConversation() {}}} />));`,
    resolveDir: process.cwd(),
    loader: "tsx",
  },
  bundle: true,
  write: false,
  format: "iife",
  jsx: "automatic",
  define: {"process.env.NODE_ENV": '"production"'},
})
async function waitFor(predicate: () => boolean, description: string) {
  const deadline = Date.now() + 5000
  while (!predicate()) {
    assert(Date.now() < deadline, `Timed out waiting for ${description}`)
    await new Promise<void>((resolve) => setImmediate(resolve))
  }
}

test("retained Issue creation reuses uncertain receipts and gives successive tasks distinct identities", async () => {
  const dom = new JSDOM('<div id="pane"></div>', {
    runScripts: "outside-only",
    pretendToBeVisual: true,
    virtualConsole: new VirtualConsole(),
    url: "http://localhost/",
  })
  const w = dom.window
  let sequence = 0
  Object.defineProperty(w.crypto, "randomUUID", {value: () => `creation-${++sequence}`})
  const attempts: {request_id: string; issue_ids: string[]}[] = []
  const receipts = new Map<string, {id: string; title: string}>()
  const navigated: string[] = []
  let loseFirstResponse = true
  w.navigate = (route: string) => navigated.push(route)
  w.request = async (path: string, options: RequestInit = {}) => {
    if (path === "/api/tasks" && options.method === "POST") {
      const input = JSON.parse(String(options.body))
      attempts.push(input)
      let task = receipts.get(input.request_id)
      if (!task) {
        task = {id: `task-${receipts.size + 1}`, title: input.title}
        receipts.set(input.request_id, task)
      }
      if (loseFirstResponse) {
        loseFirstResponse = false
        throw new Error("The task was saved but the response was lost")
      }
      return task
    }
    if (path === "/api/issues/issue-one")
      return {
        id: "issue-one",
        connection_id: "source-one",
        identifier: "EXAMPLE-1",
        title: "Review the same Issue",
        description: "Create independently scoped tasks from this requirement.",
        status: "open",
        remote_status: "Open",
        assignees: [],
        labels: [],
        available: true,
        url: "https://example.invalid/issues/1",
        updated_at: "2026-12-01T00:00:00Z",
        synced_at: "2026-12-01T00:00:00Z",
      }
    if (path.startsWith("/api/issues/issue-one/comments")) return {comments: [], cached: true}
    if (path === "/api/issue-connections") return {connections: [{id: "source-one", provider_id: "fixture"}]}
    if (path.startsWith("/api/tasks")) return {tasks: [...receipts.values()]}
    throw new Error(`Unexpected fixture request: ${path}`)
  }
  try {
    w.eval((await output).outputFiles[0].text)
    w.mount()
    await waitFor(
      () => w.document.querySelector("#issuesHeading")?.textContent === "Review the same Issue",
      "the cached Issue detail",
    )
    const openCreate = async () => {
      const button = [...w.document.querySelectorAll("button")].find(
        (item: HTMLButtonElement) => item.textContent === "从 Issue 创建任务",
      )
      assert(button)
      button.click()
      await waitFor(
        () => w.document.querySelector("#issueTaskTitle")?.value === "Review the same Issue",
        "the creation form to mount with its requirement",
      )
    }
    const submit = async () => {
      const form = w.document.querySelector("#issueTaskTitle")?.closest("form")
      assert(form)
      const before = attempts.length
      form.dispatchEvent(new w.Event("submit", {bubbles: true, cancelable: true}))
      await waitFor(() => attempts.length === before + 1, "the creation request to reach the service")
    }
    await openCreate()
    await submit()
    await waitFor(
      () => /response was lost/.test(w.document.body.textContent),
      "the uncertain response to be displayed",
    )
    assert.match(w.document.body.textContent, /response was lost/)
    assert.equal(navigated.length, 0, "an uncertain response does not navigate or rotate the receipt")
    await submit()
    await waitFor(
      () => navigated.length === 1 && !w.document.querySelector("#issueTaskTitle"),
      "the successful retry to navigate and close its form",
    )
    assert.equal(attempts.length, 2)
    assert.equal(attempts[0].request_id, attempts[1].request_id)
    assert.deepEqual(navigated, ["/tasks/task-1"])
    assert.equal(w.document.querySelector("#issueTaskTitle"), null)

    await openCreate()
    await submit()
    await waitFor(
      () => navigated.length === 2 && !w.document.querySelector("#issueTaskTitle"),
      "the second successful task to navigate and close its form",
    )
    assert.equal(attempts.length, 3)
    assert.notEqual(attempts[1].request_id, attempts[2].request_id)
    assert.equal(receipts.size, 2, "the same Issue can intentionally create a second independent task")
    assert(attempts.every((input) => input.issue_ids.length === 1 && input.issue_ids[0] === "issue-one"))
    assert.deepEqual(navigated, ["/tasks/task-1", "/tasks/task-2"])
  } finally {
    w.root?.unmount()
    w.close()
  }
})
