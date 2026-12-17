const fs = require('node:fs');
const path = require('node:path');
const { readAssetSource } = require('./asset-source.cjs');

const LUCIDE_DIR = path.resolve(__dirname, '../assets/lucide/icons');
const EN_TABLE = JSON.parse(fs.readFileSync(path.resolve(__dirname, '../../wsi18n/tables/en.json'), 'utf8'));

function lucideSpriteHtml() {
  const syms = fs.readdirSync(LUCIDE_DIR).filter(n => n.endsWith('.svg')).sort().map(n => {
    const raw = fs.readFileSync(path.join(LUCIDE_DIR, n), 'utf8');
    const body = raw.match(/<svg\b[^>]*>([\s\S]*)<\/svg>/)[1].replace(/\s*\n\s*/g, '').trim();
    return `<symbol id="l-${n.slice(0, -4)}" viewBox="0 0 24 24">${body}</symbol>`;
  });
  return `<svg width="0" height="0" style="position:absolute" aria-hidden="true">${syms.join('')}</svg>`;
}

const fmtTok = n => n == null ? '?' : n >= 1000000 ? (n / 1000000).toFixed(1) + 'M' : n >= 1000 && n % 1000 === 0 ? (n / 1000) + 'K' : n.toLocaleString('en-US');

function meterMarkup({ cur, soft, hard, native, cache }) {
  const denom = hard > 0 ? hard : native;
  const unknown = cur == null || !denom;
  const m1 = soft > 0 && hard > soft ? Math.round(soft + (hard - soft) / 3) : 0;
  const m2 = soft > 0 && hard > soft ? Math.round(soft + (2 * (hard - soft)) / 3) : 0;
  const exact = unknown ? 0 : (cur / denom) * 100;
  const pct = unknown ? null : Math.round(exact);
  const fillW = unknown ? '0.0' : Math.min(100, Math.max(0, exact)).toFixed(1);
  const pSoft = soft > 0 && denom > 0 ? ((soft / denom) * 100).toFixed(1) : '';
  const pM1 = m1 > 0 && denom > 0 ? ((m1 / denom) * 100).toFixed(1) : '';
  const pM2 = m2 > 0 && denom > 0 ? ((m2 / denom) * 100).toFixed(1) : '';
  let cls = unknown ? 'd-unknown' : '', floatHtml = '';
  if (!unknown && hard > 0) {
    if (cur >= hard) { cls = 'crit'; floatHtml = `<span class="sb-float at-hard" style="--fc:var(--wb-fail)" title="Hard compaction (${fmtTok(hard)})"><svg class="li" aria-hidden="true"><use href="#l-zap"/></svg></span>`; }
    else if (m2 && cur >= m2) { cls = 'd-hot'; floatHtml = `<span class="sb-float" style="left:${pM2}%;--fc:var(--wb-hot)" title="Nudge 2/3 (${fmtTok(m2)})"><svg class="li" aria-hidden="true"><use href="#l-bell-ring"/></svg></span>`; }
    else if (m1 && cur >= m1) { cls = 'warn'; floatHtml = `<span class="sb-float" style="left:${pM1}%;--fc:var(--wb-warn)" title="Nudge 1/3 (${fmtTok(m1)})"><svg class="li" aria-hidden="true"><use href="#l-bell"/></svg></span>`; }
    else if (soft && cur >= soft) { cls = 'warn'; floatHtml = `<span class="sb-float" style="left:${pSoft}%;--fc:var(--wb-warn)" title="Soft advisory (${fmtTok(soft)})"><svg class="li" aria-hidden="true"><use href="#l-info"/></svg></span>`; }
  }
  const natHtml = native && denom && native !== denom ? `<span class="sb-native"> (${fmtTok(native)})</span>` : '';
  const cacheHtml = cache ? `<span class="sb-cache" title="prompt cache hit rate of the last response">CH ${cache}</span>` : '';
  return `<div class="sb sb-top" data-reply-id="fixture" data-pct="${unknown ? '?' : pct + '%'}" data-used="${cur || 0}" data-track="${denom || 0}" data-soft="${soft || 0}" data-hard="${hard || 0}" data-window="${native || 0}" data-fill="${fillW}"><div class="sb-ctx${cls ? ' ' + cls : ''}" tabindex="0" role="meter" aria-label="context usage" aria-describedby="sb-open-hint" aria-valuemin="0" aria-valuemax="100"${unknown ? '' : ` aria-valuenow="${Math.min(100, Math.max(0, pct))}"`}><span class="sb-pct">${unknown ? '?' : pct + '%'}</span><div class="sb-bar-wrap">${floatHtml}<div class="sb-bar" aria-hidden="true"><i class="fill" style="width: ${fillW}%"></i>${pSoft ? `<u class="m-soft" style="left: ${pSoft}%"></u>` : ''}<u class="m-hard"></u><span class="sb-ro"></span></div></div><span class="sb-tok">${unknown ? '? / ' + fmtTok(denom) : cur.toLocaleString('en-US') + ' / ' + fmtTok(denom)}${natHtml}</span>${cacheHtml}</div><span id="sb-open-hint" hidden>Click to open session telemetry</span><div class="sb-reveal" aria-hidden="true"><div class="sb-sheet"><div class="sb-strip"></div></div><div class="sb-lane top"></div><div class="sb-lane bot"></div><i class="sb-lens"></i></div></div>`;
}

function pillsMarkup({ harness = 'claude', model, effort, isChild, canEdit }) {
  const tail = isChild ? 'lock' : 'chevron-down';
  const tip = EN_TABLE[isChild ? 'js.lead.controls.child' : !canEdit ? 'js.lead.controls.host' : 'js.lmenu.hero.model'];
  return '<button type="button" class="harness-trigger" id="composer-harness" aria-haspopup="dialog" aria-expanded="false"' +
    (!canEdit ? ' disabled' : '') + ' title="' + tip + '"><span class="hud-emblem hb" data-h="' + harness + '" aria-hidden="true"></span><span class="harness-value">' + (model || 'default') + ' · ' + (effort || 'default') +
    '</span><svg class="i li ' + (isChild ? 'lock' : 'chev') + '"><use href="#l-' + tail + '"/></svg></button>';
}

// Both isolated composer fixtures use the production catalog generation
// guards, hero and adapter. Only the surrounding dashboard shell is omitted.
function composerScripts(prelude) {
  const asset = name => readAssetSource('wsdashboard', name);
  const leads = asset('dashboard-leads.js');
  const start = leads.indexOf('  var composerTrigger');
  const end = leads.indexOf('  if (typeof onSessionReset', start);
  if (start < 0 || end < 0) throw new Error('composer adapter missing');
  return [
    readAssetSource('wswhiteboard', 'layout-phase.js'),
    'var mode="live", root=document.documentElement, doc=document, rp={};',
    asset('dashboard-tracker-support.js'),
    asset('dashboard-lead-permissions.js'),
    asset('dashboard-harness-switch.js'),
    asset('dashboard-lead-hero.js'),
    asset('dashboard-harness-popover.js'),
    asset('dashboard-lead-menu.js'),
    prelude,
    leads.slice(start, end),
  ].join('\n');
}

function assetBundle() {
  const css = [
    readAssetSource('wswhiteboard', 'page.css'),
    readAssetSource('wsdashboard', 'dashboard.css'),
    readAssetSource('wsdashboard', 'usage.css'),
  ].join('\n');
  return {
    css,
    pickerJs: readAssetSource('wsdashboard', 'generated/model-picker-classic.mjs'),
    sprite: lucideSpriteHtml(),
    en: EN_TABLE,
    railJs: readAssetSource('wsdashboard', 'rail.js'),
    usageJs: readAssetSource('wsdashboard', 'usage.js'),
    dashJs: readAssetSource('wsdashboard', 'dashboard.js'),
  };
}

module.exports = { composerScripts, assetBundle, meterMarkup, pillsMarkup, EN_TABLE };
