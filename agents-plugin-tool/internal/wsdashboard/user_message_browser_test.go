//go:build browser

package wsdashboard

import (
	"testing"
)

func TestUserMessageClockAndMinuteRefresh(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := mustAsset(t, "dashboard.js")
	fns := composerFunc(t, src, "tickTrack") + composerFunc(t, src, "fmtTime") + composerFunc(t, src, "tickTimes")
	runNode(t, "user message time", `
var bad=[]; function check(name,got,want){if(got!==want)bad.push(name+": "+got+" != "+want);}
var wsI18n={lang:"ko"}; function wsT(k,n){return n+"분 전";}
var clock=Date.parse("2026-11-15T11:42:00+09:00"), doc={hidden:false},shHidden=false,window={MutationObserver:function(){}},tickSets=null,tickLast=0;
function docHidden(){return !!doc.hidden;}
var attrs={"data-ms":clock,"data-f":"user","datetime":"2026-11-15T11:42+09:00"};
var t={getAttribute:function(k){return attrs[k];},textContent:""};
function q(sel){ if(sel.indexOf("time")===0 && sel.indexOf('data-f="user"')<0)bad.push("tick does not select user clocks"); return sel.indexOf("time")===0?[t]:[]; }
function pace(){}
`+fns+`
fmtTime(t,clock+59*60000);check("59 minutes",t.textContent,"59분 전");check("hover",t.title,"2026-11-15T11:42+09:00");
fmtTime(t,clock+60*60000);check("60 minutes",t.textContent,"11:42");
fmtTime(t,Date.parse("2026-11-16T00:00:00+09:00"));check("other day",t.textContent,"11/15 11:42");
tickSets.times.set(t,0); Date.now=function(){return clock+2*60000;};tickTimes();check("tick",t.textContent,"2분 전");
Date.now=function(){return clock+3*60000;};tickTimes();check("minute advances",t.textContent,"3분 전");
attrs.datetime="2026-11-15T23:50-03:30";attrs["data-ms"]=Date.parse(attrs.datetime);fmtTime(t,Date.parse("2026-11-16T01:00-03:30"));check("negative offset midnight",t.textContent,"11/15 23:50");
process.stdout.write(bad.join("\n"));`)
}

func TestUserMessageComposerSendsBrowserOffset(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	src := mustAsset(t, "dashboard.js")
	runNode(t, "browser offset", selectionCodecSource(t)+composerToastPrelude+composerSendSource(t, src)+`
var sending=false, captured=null;
Date.prototype.getTimezoneOffset=function(){return -345;};
post=function(route,body,done){captured=body;done(true,{id:"20261122T000000.000000000Z-00000001"});};
ctext.value="hello";sendMessage();check("offset east of UTC",captured.utcOffsetMinutes,345);
process.stdout.write(bad.join("\n"));`)
}
