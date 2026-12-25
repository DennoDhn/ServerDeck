// Checks the public pages: every view works, nothing is loaded from anywhere
// else, nothing overflows. SHOTS=dir also writes the pictures for docs/.
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const playwright = require('playwright');

const root = path.resolve(__dirname, '../../docs');
const types = { '.html': 'text/html', '.css': 'text/css', '.js': 'text/javascript', '.svg': 'image/svg+xml', '.png': 'image/png', '.webp': 'image/webp' };
const srv = http.createServer((q, r) => {
  const u = decodeURIComponent(new URL(q.url, 'http://x').pathname);
  const f = path.join(root, u.endsWith('/') ? `${u}index.html` : u);
  if (!f.startsWith(root) || !fs.existsSync(f)) { r.writeHead(404).end(); return; }
  r.writeHead(200, { 'Content-Type': types[path.extname(f)] || 'text/plain' }).end(fs.readFileSync(f));
});

(async () => {
  await new Promise((r) => srv.listen(0, '127.0.0.1', r));
  const base = `http://127.0.0.1:${srv.address().port}/`;
  const browser = await playwright[process.env.BROWSER || 'chromium'].launch();
  const out = process.env.SHOTS;
  const bad = [];
  for (const [name, viewport, colorScheme] of [['hell', { width: 390, height: 844 }, 'light'], ['dunkel', { width: 390, height: 844 }, 'dark'], ['quer', { width: 844, height: 390 }, 'light'], ['desktop', { width: 1280, height: 860 }, 'dark']]) {
    const ctx = await browser.newContext({ viewport, colorScheme, deviceScaleFactor: 2, locale: 'de-DE' });
    const page = await ctx.newPage();
    page.on('pageerror', (e) => bad.push(e.message));
    page.on('console', (m) => m.type() === 'error' && bad.push(m.text()));
    page.on('response', (r) => r.status() >= 400 && bad.push(`${r.status()} ${r.url()}`));
    page.on('request', (r) => { if (!r.url().startsWith(base) || ['fetch', 'xhr', 'websocket'].includes(r.resourceType())) bad.push(`request to ${r.url()}`); });
    const fits = async (what) => {
      const w = await page.evaluate(() => document.documentElement.scrollWidth);
      assert.ok(w <= viewport.width, `${name}/${what}: ${w}px wide`);
    };
    await page.goto(base);
    await fits('project page');
    if (out) await page.screenshot({ path: path.join(out, `seite-${name}.png`), fullPage: true });
    await page.goto(`${base}demo/`);
    for (const v of ['system', 'services', 'services/prozesse', 'files/spielserver', 'files/spielserver/conf/server.conf?', 'workflows', 'workflows/beispiel', 'diagnostics', 'backup', 'account']) {
      await page.evaluate((x) => { location.hash = `#/${x}`; }, v);
      await page.locator('.view h1').waitFor();
      await page.waitForFunction(() => !document.querySelector('.view .spinner') && document.querySelector('.view').children.length > 1);
      await page.waitForTimeout(120);
      assert.equal(await page.getByText('Das hat nicht geklappt').count(), 0, `${name}/${v}`);
      assert.ok(await page.getByText('Demo mit erfundenen Beispieldaten').isVisible());
      await fits(v);
      if (out) await page.screenshot({ path: path.join(out, `demo-${name}-${v.replace(/[/?.]/g, '-')}.png`) });
    }
    await ctx.close();
  }
  await browser.close();
  srv.close();
  assert.deepEqual([...new Set(bad)].filter((x) => !x.includes('favicon')), []);
  console.log('Projektseite und Demo: alle Prüfungen bestanden');
})().catch((e) => { console.error(e); process.exit(1); });
