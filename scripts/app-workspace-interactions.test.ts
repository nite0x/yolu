import assert from "node:assert/strict"
import {before, test} from "node:test"
import {build} from "esbuild"
import {JSDOM, VirtualConsole} from "jsdom"

let bundle = ""
before(async () => {
  const result = await build({
    entryPoints: ["frontend/app/interactions.tsx"], bundle: true, write: false,
    format: "iife", globalName: "Interactions", jsx: "automatic",
    define: {"process.env.NODE_ENV": '"production"'},
  })
  bundle = result.outputFiles[0].text + "\nwindow.Interactions = Interactions;"
})

const settle = () => new Promise(resolve => setTimeout(resolve, 25))
function mount(t: {after: (callback: () => void) => void}) {
  const errors: unknown[] = []
  const console = new VirtualConsole()
  console.on("jsdomError", error => errors.push(error))
  const dom = new JSDOM(`<body><label for="choice">Model</label><fieldset><select id="choice" data-searchable-select><option value="a">Alpha</option><option value="b">Beta</option></select></fieldset><div id="messages"></div></body>`, {
    url: "http://localhost", runScripts: "outside-only", pretendToBeVisual: true, virtualConsole: console,
  })
  const w = dom.window
  t.after(() => { w.dispatchEvent(new w.Event("pagehide")); dom.window.close(); assert.deepEqual(errors, []) })
  w.eval(bundle)
  ;(w as unknown as {Interactions: {setupWorkspaceInteractions(): void}}).Interactions.setupWorkspaceInteractions()
  const source = w.document.querySelector("select")!
  const trigger = () => w.document.querySelector<HTMLButtonElement>(".ui-select-host button")!
  return {w, source, trigger}
}

test("message updates do not rescan unrelated native controls", async t => {
  const {w, trigger} = mount(t)
  await settle()
  const query = w.document.querySelectorAll.bind(w.document)
  let scans = 0
  w.document.querySelectorAll = ((selector: string) => { scans++; return query(selector) }) as typeof w.document.querySelectorAll
  const message = w.document.getElementById("messages")!
  for (let index = 0; index < 5; index++) {
    message.innerHTML = `<p>Streaming reply ${index}</p><button disabled>Message action</button>`
    await settle()
  }
  assert.equal(scans, 0)
  assert.match(trigger().textContent || "", /Alpha/)
})

test("native option, value, label and inherited disabled changes still update enhancements", async t => {
  const {w, source, trigger} = mount(t)
  source.options[0].textContent = "Updated Alpha"
  await settle()
  assert.match(trigger().textContent || "", /Updated Alpha/)
  source.value = "b"
  await settle()
  assert.match(trigger().textContent || "", /Beta/)
  w.document.querySelector("label")!.textContent = "Agent model"
  w.document.querySelector("fieldset")!.disabled = true
  await settle()
  assert.equal(trigger().getAttribute("aria-label"), "Agent model")
  assert.equal(trigger().disabled, true)
  w.document.querySelector("fieldset")!.disabled = false
  await settle()
  assert.equal(trigger().disabled, false)
})

test("late native controls mount and removed controls release their enhancement roots", async t => {
  const {w} = mount(t)
  const section = w.document.createElement("section")
  section.innerHTML = '<select id="later" data-searchable-select aria-label="Later"><option>Later choice</option></select><details class="workspace-more"><summary>Actions</summary><button>Refresh</button></details>'
  w.document.body.append(section)
  await settle()
  assert.equal(section.querySelectorAll(".ui-select-host").length, 1)
  assert.equal(section.querySelectorAll(".ui-action-host").length, 1)
  section.querySelector("select")!.remove()
  section.querySelector("details")!.remove()
  await settle()
  assert.equal(section.querySelectorAll(".ui-select-host, .ui-action-host").length, 0)
})
