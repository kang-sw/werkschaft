//go:build browser

package wswhiteboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Numeric pills retain the approved tonal specimen. Topics and long paired
// labels now follow Option B inline wrapping, checked separately below.
func TestWrefTonalAppearanceBrowser(t *testing.T) {
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE for Chromium appearance acceptance")
	}
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	assets, err := PageAssets()
	if err != nil {
		t.Fatal(err)
	}
	reference, err := os.ReadFile("../../../ai-docs/assets/mockups/261201/wb-wref-chips/styles.css")
	if err != nil {
		t.Fatal(err)
	}
	refs := string(RenderText(`<ws:wref q="123"/> <ws:wref p="3"/> <ws:wref topic="plan"/> <ws:wref e="12"/> <ws:wref q="123">설계와 긴 설명 custom label that wraps beside prose</ws:wref> <ws:wref q="999"/>`, TextTargets{References: NewReferenceLookup(wrefState())}))
	specimen := `<main style="padding:24px;width:430px"><p>Inline prose ` + refs + ` <code>adjacent code</code></p><div class="cbar">Policy ` + refs + `</div><p style="width:220px">Wrapped row ` + refs + ` after.</p></main>`
	dir := t.TempDir()
	for name, css := range map[string]string{"actual": string(assets.CSS), "reference": string(reference)} {
		page := `<!doctype html><html data-chip-style="tonal"><head><meta charset="utf-8"><style>` + css + `</style></head><body>` + specimen + `</body></html>`
		if err := os.WriteFile(filepath.Join(dir, name+".html"), []byte(page), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	script := `const {chromium}=require(process.env.WS_PLAYWRIGHT_MODULE);const {pathToFileURL}=require('node:url');const path=require('node:path');const assert=require('node:assert/strict');
 (async()=>{const browser=await chromium.launch({headless:true});try{const page=await browser.newPage({viewport:{width:620,height:560}});
 async function snapshot(name,theme){await page.mouse.move(600,500);await page.goto(pathToFileURL(path.join(process.argv[2],name+'.html')).href);await page.evaluate(t=>document.documentElement.dataset.theme=t,theme);await page.waitForTimeout(180);return await page.locator('main > p:first-child .wbref:not([data-kind="topic"]):not(.is-inline)').evaluateAll(nodes=>nodes.map(n=>{const c=getComputedStyle(n),i=getComputedStyle(n.querySelector('svg'));return {background:c.backgroundColor,color:c.color,border:c.borderWidth,radius:c.borderRadius,padding:c.padding,font:c.fontFamily,weight:c.fontWeight,height:c.height,gap:c.gap,icon:[i.width,i.height,i.strokeWidth]}}));}
 for(const theme of ['dark','light']){const expected=await snapshot('reference',theme);const actual=await snapshot('actual',theme);assert.deepEqual(actual,expected,theme+' tonal parity');
 const wrapping=await page.locator('main > p:last-child .wbref').evaluateAll(nodes=>new Set(nodes.map(n=>Math.round(n.getBoundingClientRect().top))).size);assert.ok(wrapping>1,'chips wrap onto multiple rows');
 const flowing=await page.locator('main > p:last-child .is-inline').evaluate(n=>{const s=getComputedStyle(n),r=document.createRange();r.selectNodeContents(n.querySelector('.wbref-lbl'));return {display:s.display,clone:s.boxDecorationBreak,lines:r.getClientRects().length}});assert.equal(flowing.display,'inline');assert.equal(flowing.clone,'clone');assert.ok(flowing.lines>1,'long paired label wraps');
 // Inline code may span lines: its union box includes unpainted space.
 const adjacency=await page.locator('main > p:first-child').evaluate(n=>{const rect=r=>({left:r.left,top:r.top,right:r.right,bottom:r.bottom});const chips=[...n.querySelectorAll('.wbref')].flatMap(x=>[...x.getClientRects()].map(rect)),code=[...n.querySelector('code').getClientRects()].map(rect);const overlaps=[];code.forEach((c,i)=>chips.forEach((a,j)=>{if(c.left<a.right&&a.left<c.right&&c.top<a.bottom&&a.top<c.bottom)overlaps.push([i,j])}));return {chips,code,overlaps}});console.log(theme+' adjacency '+JSON.stringify(adjacency));assert.deepEqual(adjacency.overlaps,[],'each code fragment stays clear of every chip');
 const first=page.locator('main > p:first-child a.wbref').first();await first.focus();assert.equal(await first.evaluate(n=>getComputedStyle(n).outlineWidth),'2px');await page.mouse.move(600,500);await first.hover();await page.waitForTimeout(180);assert.equal(await first.evaluate(n=>getComputedStyle(n).transform),'none','hover keeps pill geometry stable');
 const missing=page.locator('main > p:first-child [data-missing]').first();assert.equal(await missing.getAttribute('href'),null);assert.equal(await missing.getAttribute('tabindex'),null);assert.equal(await missing.evaluate(n=>getComputedStyle(n).cursor),'default');
 const cbar=await page.locator('.cbar .wbref').first().evaluate(n=>({background:getComputedStyle(n).backgroundColor,color:getComputedStyle(n).color,shadow:getComputedStyle(n).boxShadow}));
 await snapshot('reference',theme);assert.deepEqual(cbar,await page.locator('.cbar .wbref').first().evaluate(n=>({background:getComputedStyle(n).backgroundColor,color:getComputedStyle(n).color,shadow:getComputedStyle(n).boxShadow})),theme+' policy contrast');
 console.log(theme+': numeric pill parity; topic/long paired inline wrap; missing, focus, hover, code adjacency and cbar parity PASS');
 } }finally{await browser.close()}})().catch(e=>{console.error(e);process.exit(1)});`
	cmd := exec.CommandContext(ctx, "node", nodeTestScript(t, script), dir)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("Chromium appearance: %v", err)
	}
}
