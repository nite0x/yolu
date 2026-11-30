import {before, test} from "node:test"
import assert from "node:assert/strict"
import {build} from "esbuild"
import {JSDOM} from "jsdom"

let bundle = ""
before(async () => {
  const result = await build({entryPoints:["frontend/app/shell/search.tsx"],bundle:true,write:false,format:"iife",globalName:"SearchUI",jsx:"automatic"})
  bundle = result.outputFiles[0].text
})

async function until(check: () => boolean) {
  const deadline = Date.now() + 3000
  while (!check()) {
    assert(Date.now() < deadline, "search did not reach the expected state")
    await new Promise(resolve => setTimeout(resolve, 10))
  }
}

function fixture(read: (path:string, environment:string, options?:RequestInit) => Promise<unknown>) {
  const dom = new JSDOM('<button id="open">Search</button><dialog id="search"></dialog>', {url:"http://localhost",runScripts:"outside-only",pretendToBeVisual:true})
  const w = dom.window
  w.ResizeObserver = class {observe(){} unobserve(){} disconnect(){}} as unknown as typeof ResizeObserver
  w.HTMLElement.prototype.scrollIntoView = () => {}
  w.HTMLDialogElement.prototype.showModal = function() {this.open = true}
  w.HTMLDialogElement.prototype.close = function() {this.open = false; this.dispatchEvent(new w.Event("close"))}
  w.eval(bundle + ";window.createSearch = SearchUI.createGlobalSearch")
  const navigations: unknown[] = []
  const dialog = w.document.querySelector<HTMLDialogElement>("dialog")!
  const api = (w as unknown as {createSearch: (dialog:HTMLDialogElement,options:unknown)=>{open(trigger:HTMLElement):void}}).createSearch(dialog,{read,navigate:(target:unknown)=>navigations.push(target)})
  api.open(w.document.querySelector("button")!)
  const query = (text:string) => {
    const input = dialog.querySelector<HTMLInputElement>("input")!
    Object.getOwnPropertyDescriptor(w.HTMLInputElement.prototype,"value")!.set!.call(input,text)
    input.dispatchEvent(new w.Event("input",{bubbles:true}))
  }
  return {w,dialog,query,navigations,close:async()=>{dialog.close();await new Promise(resolve=>setTimeout(resolve,0));dom.window.close()}}
}

test("global message search ignores late queries and opens the exact message in its environment", async () => {
  let release: (value:unknown)=>void = () => {}
  let staleStarted = false
  const session = {id:"native",name:"Historical conversation",cwd:"/repo",archived:false,provider:"codex"}
  const h = fixture(async (path,environment) => {
    if(path==="/api/environments") return {environments:[{id:"remote",name:"Remote",connected:true}]}
    if(path==="/api/state") return {projects:[]}
    if(path.startsWith("/api/sessions/search/resources")) return {results:[],incomplete:false,truncated:false}
    if(path.startsWith("/api/sessions/search/messages")) {
      const term = new URL(path,"http://localhost").searchParams.get("q")
      if(term==="旧词" && environment==="local") {staleStarted=true; return new Promise(resolve=>{release=resolve})}
      return {matches:term==="权限" && environment==="remote" ? [{session,turn_id:"turn",message_id:"message",snippet:"修复登录权限错误"}] : [],progress:{indexed:1,total:1,failed:0},indexing:false,incomplete:false}
    }
    return {sessions:[]}
  })
  try {
    h.query("旧词")
    await until(()=>staleStarted)
    h.query("权限")
    await until(()=>!!h.dialog.querySelector(".global-search-snippet"))
    release({matches:[{session:{...session,name:"Stale result"},turn_id:"old",message_id:"old",snippet:"旧词"}],progress:{indexed:1,total:1,failed:0},indexing:false,incomplete:false})
    await new Promise(resolve=>setTimeout(resolve,30))
    assert(!h.dialog.textContent?.includes("Stale result"))
    assert.equal(h.dialog.querySelector("mark")?.textContent,"权限")
    h.dialog.querySelector<HTMLElement>('[cmdk-item]')!.click()
    assert.equal(h.dialog.open,false)
    assert.deepEqual(JSON.parse(JSON.stringify(h.navigations[0])),{
      route:"/sessions",environment:"remote",title:session.name,
      conversation:{scope:{kind:"all"},selected:JSON.stringify(["remote","native"]),pane:"detail",archived:false,session,historyAnchor:JSON.stringify(["turn","message"])},
    })
  } finally {await h.close()}
})

for (const resource of [
  {kind:"file",name:"权限.ts",directory:"/repo/worktree",path:"src/权限.ts",project_id:"app",project_name:"App",branch:"feature/login"},
  {kind:"directory",name:"worktree",directory:"/repo/worktree",project_id:"app",branch:"feature/login"},
  {kind:"branch",name:"feature/planned",directory:"/repo",path:"refs/heads/feature/planned",project_id:"app",checked_out:false},
  {kind:"file",name:"notes.txt",directory:"/extra",path:"notes.txt",session_id:"native"},
]) test(`global ${resource.kind} search navigates with its directory and environment`,async()=>{
  const h=fixture(async(path,environment)=>{
    if(path==="/api/environments") return {environments:[{id:"remote",name:"Remote",connected:true}]}
    if(path==="/api/state") return {projects:[]}
    if(path.startsWith("/api/sessions/search/messages")) return {matches:[],progress:{indexed:0,total:0,failed:0},indexing:false,incomplete:false}
    if(path.startsWith("/api/sessions/search/resources")) return {results:environment==="remote"?[resource]:[],incomplete:false,truncated:false}
    return {sessions:resource.kind==="branch" ? [{id:"unrelated",name:"Unrelated conversation",cwd:resource.directory,archived:false}] : []}
  })
  try {
    h.query(resource.name)
    await until(()=>!!h.dialog.querySelector('[cmdk-item]'))
    if(resource.kind==="branch") assert(!h.dialog.textContent?.includes("Unrelated conversation"))
    h.dialog.querySelector<HTMLElement>('[cmdk-item]')!.click()
    const target=JSON.parse(JSON.stringify(h.navigations[0]))
    assert.equal(target.environment,"remote")
    if(resource.kind==="file") {
      assert.equal(target.route,"/files")
      assert.equal(target.file.cwd,resource.directory)
      assert.equal(target.file.path,resource.path)
      assert.equal(target.file.projectId,resource.project_id)
      assert.equal(target.file.sessionId,resource.project_id?undefined:resource.session_id)
    } else if(resource.kind==="branch") {
      assert.equal(target.route,"/projects/app/git?section=branches")
    } else {
      assert.equal(target.route,"/projects/app?directory=%2Frepo%2Fworktree")
    }
  } finally {await h.close()}
})

test("branch search finds related conversations and cancels stale file queries",async()=>{
  let release:(data:unknown)=>void=()=>{}
  let pending=false
  let signal:AbortSignal|undefined
  const session={id:"saved",name:"Saved conversation",cwd:"/repo/worktree",archived:false}
  const h=fixture(async(path,_environment,options)=>{
    if(path==="/api/environments") return {environments:[]}
    if(path==="/api/state") return {projects:[]}
    if(path.startsWith("/api/sessions/search/messages")) return {matches:[],progress:{indexed:0,total:0,failed:0},indexing:false,incomplete:false}
    if(path.startsWith("/api/sessions/search/resources")) {
      if(new URL(path,"http://localhost").searchParams.get("q")==="old") {
        pending=true;signal=options?.signal || undefined
        return new Promise(resolve=>{release=resolve})
      }
      return {results:[{kind:"directory",name:"worktree",directory:session.cwd,project_id:"app",branch:"feature/login"}],incomplete:false,truncated:false}
    }
    return {sessions:[session]}
  })
  try {
    h.query("old");await until(()=>pending)
    h.query("feature/login")
    await until(()=>!!h.dialog.querySelector('[cmdk-item] strong')?.textContent?.includes("Saved conversation"))
    assert.equal(signal?.aborted,true)
    release({results:[{kind:"file",name:"stale.txt",directory:"/repo",path:"stale.txt",project_id:"app"}],incomplete:false,truncated:false})
    await new Promise(resolve=>setTimeout(resolve,20))
    assert(!h.dialog.textContent?.includes("stale.txt"))
    h.dialog.querySelector<HTMLElement>('[cmdk-item]')!.click()
    const target=JSON.parse(JSON.stringify(h.navigations[0]))
    assert.equal(target.route,"/sessions")
    assert.equal(target.conversation.selected,"saved")
  } finally {await h.close()}
})
