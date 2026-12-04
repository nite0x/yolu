import {test} from 'node:test'
import assert from 'node:assert/strict'
import {JSDOM} from 'jsdom'
import {setupConversationResize} from '../frontend/features/conversations/list/resize'

test('conversation resizing shares pointer bounds, finishes on narrow layout and releases all listeners', () => {
  const dom = new JSDOM('<div id="host"><div class="session-browser-body"><aside id="sessionBrowserListPane"></aside><div id="sessionBrowserResize" tabindex="0"></div></div></div>', {url:'http://localhost'})
  try {
    const document = dom.window.document
    const host = document.getElementById('host')!
    const body = host.querySelector<HTMLElement>('.session-browser-body')!
    const list = document.getElementById('sessionBrowserListPane')!
    const handle = document.getElementById('sessionBrowserResize')!
    let available = 1000
    body.getBoundingClientRect = () => ({width:available}) as DOMRect
    list.getBoundingClientRect = () => ({width:parseFloat(host.style.getPropertyValue('--conversation-list-width')) || 280}) as DOMRect
    const dispose = setupConversationResize(host, dom.window as unknown as Window)
    const pointer = (target: EventTarget, type: string, x: number, id = 1) => {
      const event = new dom.window.MouseEvent(type, {clientX:x,button:0,bubbles:true,cancelable:true})
      Object.defineProperty(event, 'pointerId', {value:id})
      target.dispatchEvent(event)
    }
    pointer(handle, 'pointerdown', 280); pointer(document, 'pointerup', 280)
    assert.equal(dom.window.localStorage.getItem('workhub:conversation-list-width:v1'), null, 'a click must not persist an untouched width')
    pointer(handle, 'pointerdown', 280); pointer(document, 'pointermove', 400, 2)
    assert.equal(host.style.getPropertyValue('--conversation-list-width'), '')
    pointer(document, 'pointermove', 400)
    assert.equal(handle.getAttribute('aria-valuenow'), '400')
    assert.equal(host.style.getPropertyValue('--conversation-list-width'), '400px')
    assert.equal(dom.window.localStorage.getItem('workhub:conversation-list-width:v1'), null)
    available = 600; dom.window.dispatchEvent(new dom.window.Event('resize'))
    assert.equal(host.hasAttribute('data-resizing'), false)
    assert.equal(host.querySelector('.session-browser-body')?.hasAttribute('data-split-resizing'),false)
    assert.equal(dom.window.localStorage.getItem('workhub:conversation-list-width:v1'),null)
    available = 1000
    pointer(handle,'pointerdown',280); pointer(document,'pointermove',400); pointer(document,'pointerup',400)
    assert.equal(handle.getAttribute('aria-valuenow'),'400')
    assert.equal(dom.window.localStorage.getItem('workhub:conversation-list-width:v1'),'400')
    dispose(); dispose()
    pointer(handle, 'pointerdown', 400); pointer(document, 'pointermove', 500); pointer(document, 'pointerup', 500)
    handle.dispatchEvent(new dom.window.KeyboardEvent('keydown', {key:'End'}))
    assert.equal(host.style.getPropertyValue('--conversation-list-width'), '400px')
    assert.equal(host.hasAttribute('data-resizing'), false)
  } finally {dom.window.close()}
})

test('a captured divider survives a WebView focus transfer and cleans up on capture loss', async () => {
  const dom = new JSDOM('<div id="host"><div class="session-browser-body"><aside id="sessionBrowserListPane"></aside><div id="sessionBrowserResize"></div></div></div>',{url:'http://localhost'})
  try {
    const {document} = dom.window
    const host = document.getElementById('host')!
    host.querySelector('.session-browser-body')!.getBoundingClientRect = () => ({width:1000}) as DOMRect
    const handle = document.getElementById('sessionBrowserResize')!
    handle.hasPointerCapture = () => true
    handle.releasePointerCapture = () => {}
    const dispose=setupConversationResize(host,dom.window as unknown as Window)
    const event=(type:string)=>{
      const ev = new dom.window.MouseEvent(type,{clientX:250,button:0,bubbles:true})
      Object.defineProperty(ev,'pointerId',{value:1})
      handle.dispatchEvent(ev)
    }
    event('pointerdown')
    document.hasFocus=()=>false
    dom.window.dispatchEvent(new dom.window.Event('blur'))
    await new Promise(resolve=>setTimeout(resolve,10))
    assert.equal(host.querySelector('.session-browser-body')?.getAttribute('data-split-resizing'),'x')
    event('lostpointercapture')
    assert.equal(host.querySelector('.session-browser-body')?.hasAttribute('data-split-resizing'),false)
    assert.equal(dom.window.localStorage.getItem('workhub:conversation-list-width:v1'),null)
    dispose()
  } finally {dom.window.close()}
})

test('pointer bursts paint only the latest width in a frame and release flushes the last width', () => {
  const dom = new JSDOM('<main><div class="session-browser-body"><aside id="sessionBrowserListPane"></aside><div id="sessionBrowserResize"></div></div></main>',{url:'http://localhost'})
  try {
    const win=dom.window
    const host=win.document.querySelector('main')!
    const handle=host.querySelector<HTMLElement>('#sessionBrowserResize')!
    host.querySelector('.session-browser-body')!.getBoundingClientRect=()=>({width:1000}) as DOMRect
    host.querySelector('aside')!.getBoundingClientRect=()=>({width:280}) as DOMRect
    const callbacks=new Map<number,FrameRequestCallback>()
    let id=0
    win.requestAnimationFrame=fn=>{callbacks.set(++id,fn);return id}
    win.cancelAnimationFrame=n=>{callbacks.delete(n)}
    const dispose=setupConversationResize(host,win as unknown as Window)
    const send=(name:string,x:number)=>{
      const e=new win.MouseEvent(name,{clientX:x,button:0,bubbles:true})
      Object.defineProperty(e,'pointerId',{value:1});handle.dispatchEvent(e)
    }
    send('pointerdown',280)
    for(let x=281;x<=320;x++) send('pointermove',x)
    assert.equal(callbacks.size,1)
    assert.equal(host.style.getPropertyValue('--conversation-list-width'),'')
    for(const fn of [...callbacks.values()])fn(0)
    assert.equal(host.style.getPropertyValue('--conversation-list-width'),'320px')
    assert.equal(win.localStorage.length,0)
    send('pointermove',330);send('pointerup',341)
    assert.equal(callbacks.size,0)
    assert.equal(host.style.getPropertyValue('--conversation-list-width'),'341px')
    assert.equal(win.localStorage.getItem('workhub:conversation-list-width:v1'),'341')
    dispose()
  } finally {dom.window.close()}
})
