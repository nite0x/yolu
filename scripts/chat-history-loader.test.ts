import {test} from 'node:test';
import assert from 'node:assert/strict';
import {ChatController} from '../frontend/features/conversations/runtime/controller';
import {createHistoryLoader} from '../frontend/features/conversations/runtime/history-loader';
import type {Snapshot, ChatOptions} from '../frontend/features/conversations/runtime/contracts';

const session = {id:'saved',name:'Saved conversation',cwd:'/workspace'};
const entry = {id:'saved-message',turn_id:'turn',kind:'assistant',text:'Keep saved output'};
function fixture(request: ChatOptions['request'], anchor?: string) {
  const controller = new ChatController({session,environment:'local',request,stream:async()=>{throw new Error('unused');},created(){},close(){}});
  let state: Snapshot = {...controller.getSnapshot(),entries:[entry],draft:'Unsent task',cursor:'older'};
  const lifecycle = {connected:true,visible:true,generation:1,revision:0,sessionRevision:0};
  let missing = 0;
  const loader = createHistoryLoader({request,base:()=>'/api/sessions/saved',snapshot:()=>state,lifecycle:()=>({...lifecycle}),readOnly:()=>false,anchor:()=>anchor,
    update:patch=>{state={...state,...patch};},loaded(){},missing(){missing++;},synchronized(){}});
  return {loader,lifecycle,state:()=>state,missing:()=>missing};
}

test('failed pagination retries its original cursor, retains messages and clears errors only on success', async () => {
  const paths: string[] = [];
  let finish!: (value: unknown) => void;
  const h = fixture(async path => {
    paths.push(path);
    if (paths.length === 1) throw Object.assign(new Error('deadline'), {status:503,code:'history_timeout'});
    return new Promise(resolve=>{finish=resolve;}) as any;
  });
  await h.loader.load(true);
  assert.equal(h.state().historyErrorCode,'history_timeout');
  assert.equal(h.state().historyErrorOlder,true);
  assert.equal(h.state().cursor,'older');
  const pending = h.loader.load(h.state().historyErrorOlder);
  await h.loader.load(true); // Duplicate clicks do not issue another request.
  assert.equal(paths.length,2);
  assert.equal(paths[0],paths[1]);
  assert.equal(h.state().historyError,'deadline');
  assert.deepEqual(h.state().entries,[entry]);
  assert.equal(h.state().draft,'Unsent task');
  finish({session,entries:[{...entry,id:'earlier',turn_id:'earlier'}]});
  await pending;
  assert.equal(h.state().historyError,'');
  assert.equal(h.state().historyErrorCode,undefined);
  assert.equal(h.state().entries.length,2);
  assert.equal(h.state().cursor,null);
});

test('search navigation loads older pages until the matching message is available', async () => {
  const paths: string[] = [];
  const target = {id:'old-message',turn_id:'old-turn',kind:'user',text:'权限设计'};
  const h = fixture(async path => {
    paths.push(path);
    return (paths.length === 1
      ? {session,entries:[entry],next_cursor:'search-page',has_user_message:true}
      : {session,entries:[target],next_cursor:'even-older',has_user_message:true}) as any;
  }, JSON.stringify([target.turn_id,target.id]));
  await h.loader.load();
  assert.equal(paths.length,2);
  assert(paths[1].endsWith('?cursor=search-page'));
  assert(h.state().entries.some(message=>message.id===target.id));
  assert.equal(h.state().draft,'Unsent task');
});

test('provider lookup failures do not remove a conversation or allow stale errors after disconnect', async () => {
  let fail!: (reason: unknown) => void;
  let calls=0;
  const h = fixture(async () => {
    if (++calls===1) throw Object.assign(new Error('Session not found'),{status:503,code:'history_session_unavailable'});
    return new Promise((_resolve,reject)=>{fail=reject;}) as any;
  });
  await h.loader.load();
  assert.equal(h.missing(),0);
  assert.equal(h.state().session?.id,session.id);
  const pending=h.loader.load();
  h.lifecycle.generation++;
  fail(new Error('late error'));
  await pending;
  assert.equal(h.state().historyError,'Session not found');
  assert.deepEqual(h.state().entries,[entry]);
});
