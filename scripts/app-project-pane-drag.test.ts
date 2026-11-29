import {test} from "node:test"
import assert from "node:assert/strict"
import {JSDOM} from "jsdom"
import {createConversationProjectOrdering} from "../frontend/features/conversations/list/project-order"
import type {ConversationGroup} from "../frontend/features/conversations/list/tree"

test("one project can drag to the canvas, cancel safely, and respect disabled creation", () => {
  const dom=new JSDOM('<div id="list"><section data-collection="project" data-conversation-group="p"><button data-project-drag data-conversation-group-toggle="p">Project</button></section></div><div id="status"></div>',{pretendToBeVisual:true})
  const w=dom.window
  try {
    const list=w.document.getElementById("list")!
    const title=list.querySelector("button")!
    list.getBoundingClientRect=()=>({left:0,right:280,top:0,bottom:800,width:280,height:800,x:0,y:0,toJSON(){}})
    const project:ConversationGroup={key:"p",name:"Project",projectID:"id",projectPath:"/repo",environment:"remote",collection:"project",collapsed:false,total:0,shown:0,showContext:false}
    const events: {phase:string;project?:{id:string;environment:string}}[]=[]
    w.addEventListener("workhub:project-drag",event=>events.push((event as CustomEvent).detail))
    let saves=0
    createConversationProjectOrdering({list,status:w.document.getElementById("status")!,initialOrder:null,groups:()=>({order:["p"],visible:[project]}),refresh(){},save:async()=>{saves++},saveFailed(){throw new Error("unexpected")}})
    const pointer=(target:EventTarget,type:string,x:number)=>{
      const event=new w.MouseEvent(type,{bubbles:true,button:0,clientX:x,clientY:50})
      Object.defineProperty(event,"pointerId",{value:1})
      target.dispatchEvent(event)
    }
    pointer(title,"pointerdown",30)
    pointer(w,"pointermove",600)
    pointer(w,"pointerup",600)
    assert.deepEqual(events.map(event=>event.phase),["start","move","end"])
    assert.equal(events[0].project?.environment,"remote")
    assert.equal(saves,0)
    events.length=0
    pointer(title,"pointerdown",30);pointer(w,"pointermove",600)
    w.dispatchEvent(new w.KeyboardEvent("keydown",{key:"Escape"}))
    pointer(w,"pointerup",600)
    assert.deepEqual(events.map(event=>event.phase),["start","move","cancel"])
    events.length=0
    title.removeAttribute("data-project-drag")
    title.setAttribute("data-project-reorder","")
    pointer(title,"pointerdown",30);pointer(w,"pointermove",600);pointer(w,"pointerup",600)
    assert.deepEqual(events,[])
  } finally {w.close()}
})
