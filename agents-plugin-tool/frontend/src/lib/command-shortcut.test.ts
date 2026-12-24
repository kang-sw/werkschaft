import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import { hasTerminalFocus, matchShortcut, commandMessage, createCommandOwner, installCommandShortcut, type ShortcutEvent } from "./command-shortcut.ts";
const doc = { activeElement: null };
function event(extra: Partial<ShortcutEvent> = {}): ShortcutEvent {
 return { key: "k", code: "KeyK", ctrlKey: true, metaKey: false, altKey: false, shiftKey: false, isComposing: false, keyCode: 0, defaultPrevented: false, repeat: false, target: null, ...extra };
}
test("approved chords in editors, slash layout variants and all exclusions", () => {
 for (const value of [event(), event({ctrlKey:false,metaKey:true}), event({key:" ",code:"Space"})]) assert.equal(matchShortcut(value,doc)?.mode,"toggle");
 assert.equal(matchShortcut(event({ctrlKey:false,key:"/",code:"Slash",shiftKey:true}),doc)?.mode,"open");
 assert.equal(matchShortcut(event({ctrlKey:false,key:"Unidentified",code:"Slash"}),doc)?.key,"slash");
 const editable = { closest: (s: string) => s.includes("input") ? {} : null } as unknown as Element;
 const terminal = { closest: (s: string) => s.includes(".tm-host") ? {} : null } as unknown as Element;
 for (const node of [editable]) {
  assert.equal(matchShortcut(event(), {activeElement:node})?.mode, "toggle");
  assert.equal(matchShortcut(event({ctrlKey:false,key:"/",code:"Slash"}), {activeElement:node}), null);
 }
 for (const target of [".xterm", ".tm-host"]) {
  const node = { closest: (s: string) => s.includes(target) ? {} : null } as unknown as Element;
  assert.equal(matchShortcut(event({target:node}),doc),null);
  assert.equal(matchShortcut(event(),{activeElement:node}),null);
 }
 assert.equal(matchShortcut(event({ctrlKey:false,key:"/",code:"Slash",target:terminal}),doc),null);
 for (const extra of [{shiftKey:true},{altKey:true},{isComposing:true},{keyCode:229},{defaultPrevented:true},{repeat:true},
  {ctrlKey:false,metaKey:true,key:" ",code:"Space"}]) assert.equal(matchShortcut(event(extra),doc),null);
 assert.equal(matchShortcut(event({ctrlKey:true,metaKey:true}),doc)?.mode,"toggle");
});
test("one pending open, exact toggles and unregister ownership", () => {
 const owner = createCommandOwner(); let opens=0,toggles=0;
 owner.trigger("early","toggle"); owner.trigger("early","toggle"); owner.trigger("slash","open");
 const handler={open(){opens++;},toggle(){toggles++;},close(){},isOpen(){return false;}};
 const release=owner.registerHandler(handler); assert.equal(opens,1); assert.equal(toggles,0);
 owner.trigger("key","toggle"); owner.trigger("slash","open"); assert.equal(toggles,1); assert.equal(opens,2);
 const releaseNew=owner.registerHandler({...handler}); release(); owner.trigger("key","toggle"); assert.equal(toggles,2);
 releaseNew(); owner.trigger("key","toggle"); owner.registerHandler(handler); assert.equal(opens,3);
});
test("single capture binding replaces cleanly and consumes one chord", () => {
 const target=new EventTarget(); const page=Object.assign(target,{activeElement:null}) as unknown as Document;
 const owner=installCommandShortcut({document:page} as Window); let toggles=0;
 owner.registerHandler({open(){},toggle(){toggles++;},close(){},isOpen(){return false;}});
 owner.bind(page); const unbind=owner.bind(page);
 const key=new Event("keydown",{cancelable:true});
 for (const [name,value] of Object.entries(event())) if (!["target","defaultPrevented"].includes(name)) Object.defineProperty(key,name,{value});
 target.dispatchEvent(key); assert.equal(toggles,1);
 unbind(); assert.equal(owner.isBound(page),false);
});
test("bounded legacy aliases and command packet schema", () => {
 assert.deepEqual(commandMessage({key:"ctrl-space"}),{key:"ctrl-space",mode:"toggle"});
 assert.equal(commandMessage({key:"command-modal",mode:"toggle",shortcut:"slash"}),null);
 assert.equal(commandMessage({key:"command-modal",mode:"open",shortcut:"cmd-k"}),null);
 assert.equal(commandMessage({key:"command-modal",mode:"open",shortcut:"slash"})?.mode,"open");
});

test("legacy readiness refresh never displaces a mounted modal", () => {
 const owner=createCommandOwner(); let modal=0,legacy=0;
 const handler={open(){legacy++;},toggle(){legacy++;},close(){},isOpen:()=>false};
 owner.registerFallback(handler); owner.registerHandler({...handler,toggle(){modal++;}});
 owner.registerFallback({...handler}); owner.trigger("key","toggle");
 assert.equal(modal,1); assert.equal(legacy,0);
});

test("ticket-map capture preserves delivery to terminal target and activeElement", () => {
 const source=readFileSync(new URL("../../../internal/wsdashboard/assets/dashboard-ticketmap-lifecycle.js",import.meta.url),"utf8");
 const start=source.indexOf("    function onKey(e) {");
 const end=source.indexOf("    // onDockKey",start);
 assert.ok(start>=0 && end>start);
 const page={activeElement:null as Element|null};
 const onKey=vm.runInNewContext(source.slice(start,end)+"\nonKey;",{isOpen:()=>true,doc:page,window:{WsCommandShortcut:{hasTerminalFocus}}}) as (e:unknown)=>void;
 for(const selector of [".xterm",".tm-host"]) {
  const terminal={closest:(s:string)=>s.includes(selector)?{}:null} as unknown as Element;
  for(const useActive of [false,true]) {
   page.activeElement=useActive?terminal:null;
   for(const key of ["k"," ","/"]) {
    const e={...event({key,ctrlKey:key!=="/",target:useActive?null:terminal}),preventDefault(){assert.fail("terminal default prevented");},stopImmediatePropagation(){assert.fail("terminal handler starved");}};
    onKey(e);
   }
  }
 }
});
