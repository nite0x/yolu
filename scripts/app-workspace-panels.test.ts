import assert from "node:assert/strict"
import {before, test} from "node:test"
import {build} from "esbuild"
import {JSDOM, VirtualConsole} from "jsdom"

let bundle = ""
before(async () => {
  const result = await build({
    entryPoints: ["frontend/app/shell/resizable.tsx"], bundle: true, write: false,
    format: "iife", globalName: "Panels", jsx: "automatic",
    define: {"process.env.NODE_ENV": '"production"'},
  })
  bundle = result.outputFiles[0].text + "\nwindow.Panels = Panels;"
})

test("panel teardown preserves native nodes and reading position for later pagehide handlers", t => {
  const errors: unknown[] = []
  const console = new VirtualConsole()
  console.on("jsdomError", error => errors.push(error))
  const dom = new JSDOM(`<html data-workspace-conversation><body><div class="session-browser-body"><div class="session-browser-list"><div id="sessionBrowserList"></div></div><div id="sessionBrowserResize"></div><div class="session-browser-detail"><textarea></textarea></div></div></body></html>`, {
    url: "http://localhost", runScripts: "outside-only", pretendToBeVisual: true, virtualConsole: console,
  })
  const w = dom.window
  t.after(() => dom.window.close())
  let disconnects = 0
  Object.assign(w, {ResizeObserver: class {observe() {} disconnect() { disconnects++ }}})
  const body = w.document.querySelector<HTMLElement>(".session-browser-body")!
  const original = [...body.children]
  const list = w.document.getElementById("sessionBrowserList")!
  const input = w.document.querySelector("textarea")!
  list.scrollTop = 137
  input.value = "unsaved draft"
  w.eval(bundle)
  ;(w as unknown as {Panels: {setupWorkspacePanels(): void}}).Panels.setupWorkspacePanels()
  assert.ok(body.querySelector(".ui-panels-host"))
  let savedScroll: number | undefined
  w.addEventListener("pagehide", () => { savedScroll = w.document.getElementById("sessionBrowserList")!.scrollTop })
  w.dispatchEvent(new w.Event("pagehide"))
  w.dispatchEvent(new w.Event("pagehide"))
  assert.deepEqual(errors, [])
  assert.equal(savedScroll, 137)
  assert.deepEqual([...body.children], original)
  assert.equal(w.document.querySelector("textarea"), input)
  assert.equal(input.value, "unsaved draft")
  assert.equal(disconnects, 1)
})

test("panels discover incomplete and replaced containers without scanning message updates", async t => {
  const dom = new JSDOM('<html data-workspace-conversation><body><div class="session-browser-body"><div class="session-browser-list"></div></div></body></html>', {
    url:"http://localhost", runScripts:"outside-only", pretendToBeVisual:true,
  })
  const w = dom.window
  t.after(() => {w.dispatchEvent(new w.Event("pagehide")); dom.window.close()})
  let disconnects = 0
  Object.assign(w, {ResizeObserver: class {observe() {} disconnect() {disconnects++}}})
  w.eval(bundle)
  ;(w as unknown as {Panels: {setupWorkspacePanels(): void}}).Panels.setupWorkspacePanels()
  const settle = () => new Promise(resolve => setTimeout(resolve, 25))
  const body = w.document.querySelector<HTMLElement>(".session-browser-body")!
  body.insertAdjacentHTML("beforeend", '<div id="sessionBrowserResize"></div><div class="session-browser-detail"><div id="messages"></div></div>')
  await settle()
  assert.ok(body.querySelector(".ui-panels-host"))
  const query = w.document.querySelectorAll.bind(w.document)
  let scans = 0
  w.document.querySelectorAll = ((selector: string) => {scans++; return query(selector)}) as typeof w.document.querySelectorAll
  const message = w.document.getElementById("messages")!
  for (let index = 0; index < 5; index++) {
    message.innerHTML = `<p>Message ${index}</p>`
    await settle()
  }
  assert.equal(scans, 0)
  const replacement = w.document.createElement("div")
  replacement.className = "session-browser-body"
  replacement.innerHTML = '<div class="session-browser-list"></div><div id="sessionBrowserResize"></div><div class="session-browser-detail"></div>'
  body.replaceWith(replacement)
  await settle()
  assert.equal(disconnects, 1)
  assert.ok(replacement.querySelector(".ui-panels-host"))
})

test("reader width changes within one layout mode do not render the panel group again", async t => {
  const dom = new JSDOM('<html data-workspace-conversation><body><div class="session-browser-body"><div class="session-browser-list"></div><div id="sessionBrowserResize"></div><div class="session-browser-detail"><textarea></textarea></div></div></body></html>', {
    url:"http://localhost", runScripts:"outside-only", pretendToBeVisual:true,
  })
  const w = dom.window
  t.after(() => {w.dispatchEvent(new w.Event("pagehide")); w.close()})
  let notify: (entries: {contentRect:{width:number}}[]) => void = () => {}
  Object.assign(w,{ResizeObserver:class {constructor(fn: typeof notify){notify=fn} observe(){} disconnect(){}}})
  let preferenceReads=0
  const get=w.Storage.prototype.getItem
  w.Storage.prototype.getItem=function(key) {
    if (key==="workhub:conversation-list-width:v1") preferenceReads++
    return get.call(this,key)
  }
  w.eval(bundle)
  ;(w as unknown as {Panels:{setupWorkspacePanels():void}}).Panels.setupWorkspacePanels()
  const mounted=preferenceReads
  assert.ok(mounted>0)
  for(let width=640;width<700;width++)notify([{contentRect:{width}}])
  await new Promise(resolve=>setTimeout(resolve,25))
  assert.equal(preferenceReads,mounted)
})
