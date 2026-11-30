import assert from "node:assert/strict"
import {createRequire} from "node:module"
import {test} from "node:test"
import {build} from "esbuild"

const {JSDOM, VirtualConsole} = createRequire(import.meta.url)("jsdom")

test("a render failure stays inside its pane and retry preserves the owner draft", async () => {
  const output = await build({
    stdin: {
      contents: `import {createRecoverableRoot} from './frontend/shared/ui/feedback/root';
      import {flushSync} from 'react-dom';
      function Content() {if (window.crash) throw new Error('fixture failure'); return <input aria-label="Draft" defaultValue={window.draft} />}
      window.mount = () => {const root = createRecoverableRoot(document.getElementById('pane')); flushSync(() => root.render(<Content />)); return root};`,
      resolveDir: process.cwd(),
      loader: "tsx",
    },
    bundle: true,
    write: false,
    format: "iife",
    jsx: "automatic",
    define: {"process.env.NODE_ENV": '"production"'},
  })
  const dom = new JSDOM('<div id="navigation">Navigation stays available</div><div id="pane"></div>', {
    runScripts: "outside-only",
    virtualConsole: new VirtualConsole(),
  })
  const window = dom.window
  try {
    window.crash = true
    window.draft = "Retained draft"
    window.eval(output.outputFiles[0].text)
    const root = window.mount()
    assert.equal(window.document.querySelectorAll('[role="alert"]').length, 1)
    assert.equal(window.document.querySelector("#navigation").textContent, "Navigation stays available")
    window.crash = false
    window.document.querySelector("button").click()
    await new Promise((resolve) => setTimeout(resolve, 30))
    assert.equal(window.document.querySelector('input[aria-label="Draft"]').value, "Retained draft")
    assert.equal(window.document.querySelectorAll('[role="alert"]').length, 0)
    root.unmount()
  } finally {
    window.close()
  }
})

test("working details dismiss inside an inline conversation dialog while nested modals retain Escape", async () => {
  const output = await build({
    stdin: {
      contents: `import {createRoot} from 'react-dom/client'; import {flushSync} from 'react-dom';
        import {ConversationWorkingContext} from './frontend/shared/ui/conversation-surface';
        window.root = createRoot(document.getElementById('pane'));
        flushSync(() => window.root.render(<ConversationWorkingContext><span>Directory</span></ConversationWorkingContext>));`,
      resolveDir: process.cwd(),
      loader: "tsx",
    },
    bundle: true,
    write: false,
    format: "iife",
    jsx: "automatic",
    define: {"process.env.NODE_ENV": '"production"'},
  })
  const dom = new JSDOM(
    '<dialog open><div id="pane"></div><dialog open id="nested"><button>Nested action</button></dialog></dialog>',
    {runScripts: "outside-only", pretendToBeVisual: true},
  )
  const w = dom.window
  try {
    w.eval(output.outputFiles[0].text)
    await new Promise((resolve) => setTimeout(resolve, 20))
    const details = w.document.querySelector("details")
    const summary = details.querySelector("summary")
    details.open = true
    w.document
      .querySelector("#nested button")
      .dispatchEvent(new w.KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true}))
    assert.equal(details.open, true)
    w.document.addEventListener("keydown", (event: KeyboardEvent) => event.preventDefault(), {
      capture: true,
      once: true,
    })
    summary.dispatchEvent(new w.KeyboardEvent("keydown", {key: "Escape", bubbles: true, cancelable: true}))
    assert.equal(details.open, false)
    assert.equal(w.document.activeElement, summary)
  } finally {
    w.root.unmount()
    w.close()
  }
})
