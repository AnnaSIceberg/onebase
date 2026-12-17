'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');
const read = file => fs.readFileSync(path.join(__dirname, '../static', file), 'utf8');
const managed = read('managed.js');
const ui = read('ui.js');
const token = '87ab218d-9669-42f3-a70e-d23b1832c850';
const url = '/ui/processor/Completion?_ob_result_context=' + token;

function setup() {
  const calls = [];
  const child = {obFrameCloseDocumentToken:'doc', location:{href:url}};
  const location = {origin:'https://example.test', href:'/ui/document/Orders/1', replace:u=>calls.push(u)};
  const ctx = vm.createContext({
    URL, location, formEditState:{revision:1}, document:{querySelector:()=>null},
    addEventListener(name, fn) { this.receive = fn; },
    removeEventListener() {},
    obRequestFrameClose:()=>({allowed:true}), obFinalizeFrameClose:()=>true,
    obRequestFormClose:()=>({allowed:true}), obFinalizeFormClose:()=>calls.push('closed')
  });
  ctx.window = ctx;
  vm.runInContext(ui.slice(ui.indexOf('window.obResultDialog = (function()')), ctx);
  vm.runInContext(managed.slice(managed.indexOf('var pageResult = null;'), managed.indexOf('var pendingResultSnapshot = null;')), ctx);
  ctx.obResultDialog.release = id=>calls.push(id);
  ctx.obResultDialog.show = (payload, target, close, modal)=>{
    assert.equal(target, url);
    assert.equal(modal, true);
    calls.push('shown');
    ctx.cross = close;
    return {token, frame:{contentWindow:child}, panel:{close(){},remove(){}}};
  };
  return {ctx, calls, child};
}

const tick = () => new Promise(resolve=>setImmediate(resolve));

test('standalone receipt validates the context and closes exactly once', async ()=>{
  const {ctx,calls} = setup();
  ctx.showPageResult({token,url:'https://elsewhere.test'+url});
  ctx.showPageResult({token,url:url+'&extra=1'});
  ctx.showPageResult({token,url:url.replace(token,'wrong')});
  assert.deepEqual(calls, []);
  ctx.showPageResult({token,url});
  ctx.showPageResult({token,url});
  ctx.cross({});
  ctx.cross({});
  await tick();
  assert.deepEqual(calls, ['shown',token,'closed','/ui/']);
});

test('wrong window, stale token and refused close cannot dismiss a receipt', async ()=>{
  const {ctx,calls,child} = setup();
  ctx.showPageResult({token,url,keepSource:true});
  const data = {source:'obCloseTab',documentToken:'doc',sourceURL:url};
  const event = {origin:ctx.location.origin,source:child,data};
  ctx.receive({...event,source:{}});
  ctx.receive({...event,data:{...data,documentToken:'old'}});
  await tick();
  assert.deepEqual(calls,['shown']);
  ctx.obRequestFrameClose = ()=>({allowed:false});
  ctx.receive(event);
  await tick();
  assert.deepEqual(calls,['shown']);
  ctx.obRequestFrameClose = ()=>({allowed:true});
  ctx.receive(event);
  await tick();
  assert.deepEqual(calls,['shown',token]);
});

test('a late source edit vetoes navigation even after dismissal', async ()=>{
  const {ctx,calls} = setup();
  ctx.showPageResult({token,url});
  ctx.cross();
  ctx.formEditState.revision++;
  await tick();
  assert.deepEqual(calls,['shown',token]);
});
