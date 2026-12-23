const test=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),path=require('node:path'),vm=require('node:vm');
const {readAssetSource}=require('./asset-source.cjs');
test('phase4 classic assets keep valid syntax, LF bytes and ticket size budgets',()=>{
  const assets={
    wsdashboard:['dashboard-conv-navigation.js','dashboard-conv-rich-render.js','dashboard-conv-closed.js','dashboard-board.js','dashboard-session-reset.js',
      'dashboard-lifecycle.js','cards-mount.js','md-editor.js','ws-input.js','dashboard-composer-keyboard.js',
      'dashboard-jank-core.js','dashboard-jank-ingest.js','dashboard-jank.js','capsules.js','dashboard-composer-exec.js'],
    wswhiteboard:['stream.js','stream-lazy.js','stream-hydrate.js','stream-navigation.js','board-popup-composer.js','board-popup-composer-ui.js','board-popup-composer-lifecycle.js','board-popup-composer-position.js']
  };
  const grandfathered=new Set(['dashboard-jank.js','capsules.js','dashboard-composer-exec.js','board-popup-composer.js']);
  // Retain the raised stream.js cap after splitting its lazy-history tail;
  // stream-lazy.js uses the default 40960 B cap. stream-navigation.js keeps
  // its raised cap pending a separate follow-up split.
  const budget={'stream.js':59392,'stream-navigation.js':49152};
  for(const [pkg,files]of Object.entries(assets))for(const file of files){
    const bytes=fs.readFileSync(path.join(__dirname,'../..',pkg,'assets',file));
    assert.ok(!bytes.includes(13),file+' has CR bytes');
    if(!grandfathered.has(file)){const max=budget[file]||40960;assert.ok(bytes.length<max,file+' exceeds'+max+': '+bytes.length);}
    if(!['stream.js','dashboard-lifecycle.js','cards-mount.js','dashboard-jank-core.js','dashboard-jank-ingest.js','dashboard-jank.js','board-popup-composer.js','board-popup-composer-ui.js','board-popup-composer-lifecycle.js','board-popup-composer-position.js'].includes(file))new vm.Script(bytes.toString(),{filename:file});
  }
  new vm.Script(readAssetSource('wswhiteboard','board-popup-composer.js'),{filename:'board-popup-composer assembled'});
  new vm.Script(readAssetSource('wsdashboard','cards.js'),{filename:'cards assembled'});
  for(const pkg of ['wswhiteboard','wsdashboard'])
    new vm.Script(readAssetSource(pkg,pkg==='wswhiteboard'?'stream.js':'dashboard.js'),{filename:pkg+' assembled'});
});
