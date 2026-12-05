const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require(process.env.WS_PLAYWRIGHT_MODULE);
const { readAssetSource } = require('./asset-source.cjs');

const A = name => fs.readFileSync(path.resolve(__dirname, '../assets', name), 'utf8');
const CSS = [
  readAssetSource('wswhiteboard', 'page.css'),
  readAssetSource('wsdashboard', 'dashboard.css'),
  A('dashboard-companion.css'),
  A('dashboard-companion-messenger.css'),
  A('dashboard-companion-messenger-cards.css'),
  A('dashboard-companion-messenger-themes.css'),
].join('\n');

const rgb = hex => {
  const value = hex.replace('#', '');
  return [0, 2, 4].map(offset => parseInt(value.slice(offset, offset + 2), 16));
};

function parseColor(value) {
  const match = value.match(/rgba?\(\s*([\d.]+)[, ]+\s*([\d.]+)[, ]+\s*([\d.]+)/);
  if (match) return match.slice(1, 4).map(Number);
  const modern = value.match(/color\(srgb\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)/);
  if (modern) return modern.slice(1, 4).map(Number).map(n => n * 255);
  throw new Error(`cannot parse computed color ${value}`);
}

function contrast(a, b) {
  const luminance = color => color.map(v => v / 255).map(v => v <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4)
    .reduce((sum, value, index) => sum + value * [0.2126, 0.7152, 0.0722][index], 0);
  const light = Math.max(luminance(a), luminance(b));
  const dark = Math.min(luminance(a), luminance(b));
  return (light + .05) / (dark + .05);
}

function pageHTML(scheme, theme, bang) {
  const root = theme ? ` data-compact="1" data-cm-theme="${theme}"` : '';
  const bangAttr = bang ? ' data-bang' : '';
  const popup = theme ? `<section class="ws-cm-popup" data-cm-theme="${theme}">
    <div class="ws-cm-cc ccomp"><button class="csend cc-send" id="messenger-send"><span>Send</span></button></div>
  </section>` : '';
  return `<!doctype html><html data-theme="${scheme}"${root}><head><style>${CSS}
    body { margin: 0; padding: 24px; background: var(--wb-bg); color: var(--wb-fg); }
    .composer, .ws-cm-popup { margin: 8px; }
    </style></head><body>
    <div class="composer" id="default-composer"><button class="csend" id="default-send"><span>Send</span></button></div>
    <div class="composer" id="bang-composer"${bangAttr}><button class="csend" id="bang-send"><span>Run</span></button></div>
    <div class="composer ccomp" id="compact-composer"><button class="csend cc-send" id="compact-send"><span>Send</span></button></div>
    ${popup}
  </body></html>`;
}

async function sample(page, selector, expected, label, options = {}) {
  const values = await page.locator(selector).evaluate(el => {
    el.style.transition = 'none';
    const read = () => {
      const style = getComputedStyle(el);
      const probe = document.createElement('span');
      probe.style.color = 'var(--csend-hold-fill)';
      el.append(probe);
      const fill = getComputedStyle(probe).color;
      probe.remove();
      const before = getComputedStyle(el, '::before');
      return {
        fill,
        activeInk: style.color,
        activeSurface: style.backgroundColor,
        before: before.backgroundColor,
        beforeOpacity: before.opacity,
        beforeDisplay: before.display,
        beforeAnimationDuration: before.animationDuration,
        armedBg: style.backgroundColor,
        armedInk: style.color,
        ring: style.boxShadow,
        armedToken: style.getPropertyValue('--csend-hold-armed-bg').trim(),
      };
    };
    el.classList.add('ws-csend-hold-active');
    const active = read();
    el.classList.add('ws-csend-hold-armed');
    const armed = read();
    el.classList.remove('ws-csend-hold-armed', 'ws-csend-hold-active');
    const base = read();
    return { active, armed, base };
  });
  assert.equal(values.active.fill, `rgb(${rgb(expected.fill).join(', ')})`, `${label}: fill token`);
  assert.equal(values.active.before, `rgb(${rgb(expected.fill).join(', ')})`, `${label}: sweep fill`);
  assert.equal(values.active.activeInk, `rgb(${rgb(expected.activeInk).join(', ')})`, `${label}: active ink`);
  assert.equal(values.armed.armedBg, `rgb(${rgb(expected.armedBg).join(', ')})`, `${label}: armed background (${values.armed.armedToken})`);
  assert.equal(values.armed.armedInk, `rgb(${rgb(expected.armedInk).join(', ')})`, `${label}: armed ink`);
  assert.notEqual(values.armed.beforeDisplay, 'none', `${label}: armed layer remains rendered`);
  assert.notEqual(values.armed.beforeOpacity, '0', `${label}: armed layer remains visible`);
  assert.equal(values.armed.before, `rgb(${rgb(expected.armedBg).join(', ')})`, `${label}: armed visible layer`);
  assert.match(values.armed.ring, new RegExp(rgb(expected.ring).join('\\D+')), `${label}: crisp ring`);
  assert.ok(contrast(parseColor(values.active.activeInk), rgb(expected.fill)) >= 1.8, `${label}: active ink contrasts sweep fill`);
  assert.ok(contrast(parseColor(values.active.activeInk), parseColor(values.active.activeSurface)) >= 1.8, `${label}: active ink contrasts base`);
  assert.ok(contrast(parseColor(values.armed.armedInk), rgb(expected.armedBg)) >= 1.8, `${label}: armed ink contrasts visible layer`);
  if (options.reducedMotion) {
    const duration = values.active.beforeAnimationDuration.endsWith('ms')
      ? Number.parseFloat(values.active.beforeAnimationDuration)
      : Number.parseFloat(values.active.beforeAnimationDuration) * 1000;
    assert.ok(duration <= 1.1, `${label}: reduced-motion duration (${values.active.beforeAnimationDuration})`);
  }
}

const expected = {
  default: {
    dark: { fill: '#ea580c', activeInk: '#ffffff', armedBg: '#f59e0b', armedInk: '#111827', ring: '#f59e0b' },
    light: { fill: '#fbbf24', activeInk: '#111827', armedBg: '#d97706', armedInk: '#ffffff', ring: '#d97706' },
  },
  bang: {
    dark: { fill: '#e0a84a', activeInk: '#ffffff', armedBg: '#e0a84a', armedInk: '#ffffff', ring: '#e0a84a' },
    light: { fill: '#b58900', activeInk: '#073642', armedBg: '#b58900', armedInk: '#073642', ring: '#b58900' },
  },
  butter: { fill: '#38bdf8', activeInk: '#191919', armedBg: '#2563eb', armedInk: '#ffffff', ring: '#2563eb' },
  skyline: { fill: '#ea580c', activeInk: '#ffffff', armedBg: '#c2410c', armedInk: '#ffffff', ring: '#c2410c' },
  channel: { fill: '#d9480f', activeInk: '#ffffff', armedBg: '#c2410c', armedInk: '#ffffff', ring: '#c2410c' },
  mint: {
    dark: { fill: '#f59e0b', activeInk: '#111827', armedBg: '#d97706', armedInk: '#ffffff', ring: '#d97706' },
    light: { fill: '#d97706', activeInk: '#111827', armedBg: '#b45309', armedInk: '#ffffff', ring: '#b45309' },
  },
  forest: {
    dark: { fill: '#f59e0b', activeInk: '#111b21', armedBg: '#d97706', armedInk: '#ffffff', ring: '#d97706' },
    light: { fill: '#d9480f', activeInk: '#ffffff', armedBg: '#c2410c', armedInk: '#ffffff', ring: '#c2410c' },
  },
};

async function main() {
  const browser = await chromium.launch();
  try {
    for (const scheme of ['dark', 'light']) {
      for (const [kind, theme] of [['default', null], ['butter', 'butter'], ['skyline', 'skyline'], ['channel', 'channel'], ['mint', 'mint'], ['forest', 'forest']]) {
        const page = await browser.newPage({
          viewport: { width: 900, height: 700 },
          reducedMotion: theme ? 'reduce' : 'no-preference',
        });
        await page.setContent(pageHTML(scheme, theme, false));
        if (!theme) {
          await sample(page, '#default-send', expected.default[scheme], `${scheme} default composer`);
          await page.locator('#bang-composer').evaluate(el => el.setAttribute('data-bang', ''));
          await sample(page, '#bang-send', expected.bang[scheme], `${scheme} data-bang composer`);
        } else {
          const preset = expected[theme][scheme] || expected[theme];
          await sample(page, '#compact-send', preset, `${scheme} ${kind} compact composer`);
          await sample(page, '#messenger-send', preset, `${scheme} ${kind} messenger composer`, { reducedMotion: true });
        }
        await page.close();
      }
    }
  } finally {
    await browser.close();
  }
}

main().catch(error => { console.error(error); process.exitCode = 1; });
