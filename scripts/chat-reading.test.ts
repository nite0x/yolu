import assert from "node:assert/strict"
import {before, test} from "node:test"
import {build} from "esbuild"
import {JSDOM, VirtualConsole} from "jsdom"
import type {ConversationReadingController} from "../frontend/features/conversations/runtime/use-chat-reading"

let bundle = ""
before(async () => {
  const result = await build({
    stdin: {contents: `
      import {useChatReading} from "./frontend/features/conversations/runtime/use-chat-reading";
      import {createRoot} from "react-dom/client";
      import {flushSync} from "react-dom";
      const thread = {loadEarlier: async () => {}};
      function Reader({controller, html}) {
        const {container} = useChatReading(controller, thread);
        return <div ref={container} dangerouslySetInnerHTML={{__html:html}} />;
      }
      export function mount(controller, html) {
        const root = createRoot(document.getElementById("root"));
        flushSync(() => root.render(<Reader controller={controller} html={html} />));
        return () => root.unmount();
      }
    `, loader: "tsx", resolveDir: process.cwd()},
    bundle: true, write: false, format: "iife", globalName: "ReadingTest", jsx: "automatic",
    define: {"process.env.NODE_ENV": '"production"'},
  })
  bundle = result.outputFiles[0].text + "\nwindow.ReadingTest = ReadingTest;"
})

const settle = () => new Promise(resolve => setTimeout(resolve, 30))
function mount(t: {after: (callback: () => void) => void}) {
  const errors: unknown[] = []
  const console = new VirtualConsole()
  console.on("jsdomError", error => errors.push(error))
  const dom = new JSDOM('<div id="root"></div>', {url:"http://localhost", runScripts:"outside-only", pretendToBeVisual:true, virtualConsole:console})
  const w = dom.window
  let latestReads = 0, rectReads = 0, heightChange = 0
  const listeners = new Set<() => void>()
  let entries: readonly unknown[] = []
  const controller: ConversationReadingController = {
    reading: {top:0, bottom:true, anchor:"", offset:0}, opening:false,
    subscribe(listener) { listeners.add(listener); return () => { listeners.delete(listener) } },
    latestMessage() { latestReads++; return `latest-${entries.length}` },
    readingChanged() {},
    getReadingSnapshot: () => ({entries, loading:false, historyError:"", cursor:null}),
  }
  const originalRect = w.HTMLElement.prototype.getBoundingClientRect
  w.HTMLElement.prototype.getBoundingClientRect = function() {
    const id = this.dataset.chatMessageId
    if (!id) return originalRect.call(this)
    rectReads++
    const index = Number(this.dataset.messageIndex), top = index * 100 + (index >= 100 ? heightChange : 0) - viewport.scrollTop
    return {top, bottom:top + 100, height:100, left:0, right:800, width:800, x:0, y:top, toJSON() {}}
  }
  w.eval(bundle)
  const bridge = (w as unknown as {ReadingTest: {mount(controller: ConversationReadingController, html: string): () => void}}).ReadingTest
  const unmount = bridge.mount(controller, `<div data-slot="aui_thread-viewport"><div data-slot="aui_message-group">${Array.from({length:256}, (_, index) => `<div data-chat-message-id="m${index}" data-message-index="${index}"><p>Message ${index}</p></div>`).join("")}</div></div>`)
  const viewport = w.document.querySelector<HTMLElement>('[data-slot="aui_thread-viewport"]')!
  Object.defineProperties(viewport, {clientHeight:{value:500}, scrollHeight:{get:()=>25600 + heightChange}})
  let disposed = false
  const dispose = () => {if (!disposed) {disposed = true; unmount()}}
  t.after(() => { dispose(); dom.window.close(); assert.deepEqual(errors, []) })
  return {
    w, viewport, controller, listeners, dispose,
    scroll(top: number) {viewport.scrollTop = top; viewport.dispatchEvent(new w.Event("scroll"))},
    counts: () => ({rectReads, latestReads}),
    grow() {heightChange = 80; w.document.querySelector('[data-chat-message-id="m99"] p')!.firstChild!.textContent = "Expanded message"},
    update() {entries = [{}]; for (const listener of listeners) listener()},
  }
}

test("long-thread scrolling finds the same reading anchor with bounded geometry reads", async t => {
  const h = mount(t)
  await settle()
  const before = h.counts().rectReads
  h.scroll(23115)
  assert.equal(h.controller.reading.anchor, "m231")
  assert.equal(h.controller.reading.offset, -15)
  assert(h.counts().rectReads - before <= 12, "scrolling must not measure hundreds of preceding messages")
  h.grow()
  await settle()
  assert.equal(h.viewport.scrollTop, 23195, "content reflow above the anchor preserves the visible text")
  assert.equal(h.controller.reading.anchor, "m231")
  assert.equal(h.controller.reading.offset, -15)
})

test("unchanged history reuses its read marker while new content refreshes it", async t => {
  const h = mount(t)
  await settle()
  const before = h.counts().latestReads
  for (let index = 0; index < 10; index++) h.scroll(25100 - index)
  assert.equal(h.counts().latestReads, before)
  h.update()
  await settle()
  h.scroll(25100)
  assert.equal(h.counts().latestReads, before + 1)
  assert.equal(h.controller.reading.latest, "latest-1")
})

test("message replacement and ID changes invalidate the anchor index, and teardown releases its subscription", async t => {
  const h = mount(t)
  await settle()
  h.scroll(23115)
  const previous = h.w.document.querySelector<HTMLElement>('[data-chat-message-id="m231"]')!
  const replacement = previous.cloneNode(true) as HTMLElement
  previous.replaceWith(replacement)
  await settle()
  h.viewport.scrollTop = 23200
  h.w.dispatchEvent(new h.w.CustomEvent("workhub:chat-layout", {detail:{visible:true}}))
  await settle()
  assert.equal(h.viewport.scrollTop, 23115)
  replacement.dataset.chatMessageId = "renamed"
  await settle()
  h.scroll(23115)
  assert.equal(h.controller.reading.anchor, "renamed")
  h.viewport.scrollTop = 23200
  h.w.dispatchEvent(new h.w.CustomEvent("workhub:chat-layout", {detail:{visible:true}}))
  await settle()
  assert.equal(h.viewport.scrollTop, 23115)
  h.dispose()
  assert.equal(h.listeners.size, 0)
})
