//go:build browser

package wsdashboard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsi18n"
)

func TestCompactionSummarySettingsTranslationsAndRoleTitle(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string]map[string]string{}
	keys := []string{"js.settings.key.compaction.summary_mode.label", "js.settings.key.compaction.summary_mode.description", "js.settings.tier_routing.role.compaction_summary"}
	for _, lang := range wsi18n.Languages() {
		table := settingsClientTable(t, a, lang.Code)
		for _, key := range keys {
			value, ok := wsi18n.Lookup(lang.Code, key)
			if !ok || value == "" || value == key || table[key] != value {
				t.Fatalf("%s missing translation %s", lang.Code, key)
			}
		}
		tables[lang.Code] = table
	}
	if len(tables) != 11 {
		t.Fatalf("locales=%d", len(tables))
	}
	raw, err := json.Marshal(tables)
	if err != nil {
		t.Fatal(err)
	}
	// Export the existing private card renderer in the fixture, retaining its
	// production DOM and translation logic verbatim.
	src := mustAsset(t, "dashboard-settings-tiers-model-reach.js") + "\n" + mustAsset(t, "dashboard-settings-tiers-model.js") + "\n" + mustAsset(t, "dashboard-settings-tiers-graph-layout.js") + "\n" + strings.Replace(mustAsset(t, "dashboard-settings-tiers-graph.js"), "window.WsTierGraph = {", "window.WsTierGraph = { nodeCard: nodeCard,", 1)
	runNode(t, "localized summary role title", fmt.Sprintf(`
const assert = require('node:assert/strict'), vm = require('node:vm');
const tables = %s;
class Element {
 constructor(){this.dataset={};this.attrs={};this.children=[];this.classList={add(){}};}
 setAttribute(k,v){this.attrs[k]=v;}
 append(...items){this.children.push(...items);}
}
const window={};
vm.runInNewContext(%q,{window,document:{createElement:()=>new Element(),createElementNS:()=>new Element()}});
for(const [lang,table] of Object.entries(tables)){
 window.wsT=k=>table[k]||k;
 for(const [name,key] of [['compaction-summary','compaction_summary'],['worker-supervisor-alert','worker_supervisor_alert']]){
  const card=window.WsTierGraph.nodeCard({S:{}},{name,kind:'role',size:'medium',edges:[],routes:[]});
  assert.equal(card.attrs['aria-label'],table['js.settings.tier_routing.role.'+key],lang);
  assert.equal(card.children.find(n=>n.className==='nm').textContent,card.attrs['aria-label'],lang);
  assert.equal(card.title,name);
 }
 const user=window.WsTierGraph.nodeCard({S:{}},{name:'compaction-summary',kind:'user',edges:[],routes:[],inbound:[]});
 assert.equal(user.attrs['aria-label'],'compaction-summary');
}
`, raw, src))
}
