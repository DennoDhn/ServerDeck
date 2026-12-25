// Browser tests against the real binary with real files.
// BROWSER=webkit runs them in WebKit, the engine behind Safari.
const { spawn, execFileSync } = require('node:child_process');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const playwright = require('playwright');

const engine = process.env.BROWSER || 'chromium';
const repo = path.resolve(__dirname, '../..');
const out = path.join(__dirname, 'out');
const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'sd-e2e-'));
const port = 18000 + process.pid % 2000;
const base = `http://127.0.0.1:${port}`;
const PW = 'korrekt-Pferd-Batterie';
fs.mkdirSync(out, { recursive: true });

const root = process.getuid() === 0; // the service refuses to run as root
const asUser = root ? { uid: 65534, gid: 65534 } : {};
const bin = (v) => path.join(tmp, `serverdeck-${v}`);
for (const v of ['0.0.1', '0.0.2']) execFileSync('go', ['build', '-ldflags', `-X github.com/DennoDhn/ServerDeck/internal/app.Version=${v}`, '-o', bin(v), './cmd/serverdeck'], { cwd: repo, stdio: 'inherit' });

const proj = path.join(tmp, 'projekt');
for (const d of ['etc', 'data/state', 'log', 'projekt/config', 'projekt/leer']) fs.mkdirSync(path.join(tmp, d), { recursive: true });
fs.writeFileSync(path.join(proj, 'config/server.conf'), '# Spielserver\nport = 13000\nname = "Test"\n');
fs.writeFileSync(path.join(proj, 'liesmich.txt'), 'Hallo\n');
fs.symlinkSync('/etc/passwd', path.join(proj, 'verweis'));
const stamp = (d) => d.toLocaleString('en-US', { month: 'short' }) + ' ' + String(d.getDate()).padStart(2) + ' ' + d.toTimeString().slice(0, 8);
fs.writeFileSync(path.join(proj, 'spiel.log'), Array.from({ length: 60 }, (_, i) => `${stamp(new Date(Date.now() - (60 - i) * 60000))} nas game[42]: ${i % 9 ? `player ${i} joined` : `error: db password=geheim${i} rejected`}`).join('\n') + '\n');
const cfg = { schema: 1, listen: [`127.0.0.1:${port}`], hostnames: ['127.0.0.1'], data_dir: path.join(tmp, 'data'), log_dir: path.join(tmp, 'log'), run_as: 'nobody', ssh: { user: 'admin', host: 'nas.local' },
  roots: [{ id: 'projekt', name: 'Testprojekt', path: proj, writable: true }], services: [{ name: 'nginx', label: 'Webserver', actions: ['start', 'stop', 'restart'] }],
  logs: [{ id: 'spiel', name: 'Spielserver', path: path.join(proj, 'spiel.log') }],
  backup: { keep: 3, max_total_mb: 50, sets: [{ id: 'config', name: 'Spielkonfiguration', root: 'projekt', paths: ['config'] }] },
  limits: { upload_mb: 5, edit_kb: 256, min_free_mb: 10, versions_mb: 20, versions_per_file: 5, memory_mb: 64 } };
const cfgFile = path.join(tmp, 'etc/c.json');
fs.writeFileSync(cfgFile, JSON.stringify(cfg));
if (root) execFileSync('chown', ['-R', '65534:65534', tmp]);
fs.chmodSync(tmp, 0o755);
execFileSync(bin('0.0.1'), ['-config', cfgFile, 'user', 'add', 'anna', '-password-stdin'], { input: PW + '\n', ...asUser });
execFileSync(bin('0.0.1'), ['-config', cfgFile, 'user', 'add', 'vera', '-role', 'viewer', '-password-stdin'], { input: PW + '\n', ...asUser });

let srv;
async function up(v = '0.0.1') {
  srv = spawn(bin(v), ['-config', cfgFile, 'serve'], { stdio: ['ignore', 'inherit', 'inherit'], ...asUser });
  for (let i = 0; i < 100; i++) { try { if ((await fetch(`${base}/api/health`)).ok) return; } catch { /* not yet */ } await sleep(50); }
  throw new Error('server did not start');
}
const down = () => new Promise((r) => { srv.once('exit', r); srv.kill('SIGTERM'); });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const sizes = {
  'iphone-se': { viewport: { width: 375, height: 667 }, hasTouch: true, isMobile: true },
  'iphone-15': { viewport: { width: 393, height: 852 }, hasTouch: true, isMobile: true },
  'iphone-15-quer': { viewport: { width: 852, height: 393 }, hasTouch: true, isMobile: true },
  ipad: { viewport: { width: 820, height: 1180 }, hasTouch: true, isMobile: true },
  desktop: { viewport: { width: 1440, height: 900 } },
};

let browser;
const problems = [];
async function open(opt = {}, user = 'anna') {
  const ctx = await browser.newContext({ locale: 'de-DE', acceptDownloads: true, ...sizes['iphone-15'], ...opt });
  const page = await ctx.newPage();
  page.on('pageerror', (e) => problems.push(`pageerror: ${e.message}`));
  // Playwright injects a style sheet for screenshots, which the CSP rightly blocks in WebKit.
  let shooting = false;
  const shot = page.screenshot.bind(page);
  page.screenshot = async (o) => { shooting = true; try { return await shot(o); } finally { setTimeout(() => { shooting = false; }, 100); } };
  page.on('console', (m) => { if (!shooting && /Content Security Policy|TypeError|ReferenceError/.test(m.text())) problems.push(m.text()); });
  await page.goto(base);
  if (user) await login(page, user);
  return { ctx, page };
}
// One at a time: the server rightly throttles many simultaneous attempts.
let gate = Promise.resolve();
function login(page, user, pw = PW) {
  gate = gate.catch(() => {}).then(async () => {
    const answer = page.waitForResponse('**/api/login');
    await enter(page, user, pw);
    await answer;
  });
  return gate;
}
async function enter(page, user, pw) {
  await page.getByLabel('Benutzername').fill(user);
  await page.getByLabel('Passwort').fill(pw);
  await page.getByRole('button', { name: 'Anmelden' }).click();
}
const btn = (p, name) => p.getByRole('button', { name, exact: true });
const dlg = (p) => p.getByRole('dialog').last();
const goto = (p, h) => p.evaluate((x) => { location.hash = x; }, h);

const tests = {
  async 'Anmeldung und Rollen'() {
    const { ctx, page } = await open({}, null);
    await page.screenshot({ path: `${out}/${engine}-login.png` });
    await login(page, 'anna', 'falsch-falsch');
    await page.getByText('Benutzername, Passwort oder Einmalcode ist falsch.').waitFor();
    await login(page, 'vera');
    await page.getByRole('heading', { name: 'Übersicht' }).waitFor();
    await goto(page, '#/files/projekt');
    await page.getByText('liesmich.txt').waitFor();
    assert.equal(await btn(page, 'Hochladen').count(), 0, 'viewer sees upload');
    await goto(page, '#/account');
    await btn(page, 'Abmelden').click();
    await page.getByLabel('Benutzername').waitFor();
    await ctx.close();
  },
  async 'Dashboard zeigt echte Werte'() {
    const { ctx, page } = await open();
    await page.getByRole('meter', { name: 'CPU', exact: true }).waitFor();
    const total = os.totalmem() / 2 ** 30;
    const t = await page.locator('.view').innerText();
    assert.ok(t.includes(`${(Math.round(total * 10) / 10).toFixed(1).replace('.', ',')} GB`), 'RAM size missing');
    assert.ok(t.includes(os.hostname()) && t.includes('nicht verfügbar') || t.includes('Nicht verfügbar'), 'missing values are not named');
    assert.ok(t.includes('Dieses System ist kein FreeBSD'));
    await ctx.close();
  },
  async 'Ansichten in allen Größen'() {
    await Promise.all(Object.entries(sizes).map(async ([name, s], i) => {
      const { ctx, page } = await open({ ...s, colorScheme: i % 2 ? 'dark' : 'light' });
      await page.getByRole('heading', { name: 'Übersicht' }).waitFor();
      for (const v of ['system', 'services', 'services/prozesse', 'files', 'files/projekt', 'workflows', 'workflows/neu', 'diagnostics', 'backup', 'account', 'more']) {
        await goto(page, `#/${v}`);
        await page.locator('.view h1').waitFor();
        await page.waitForFunction(() => !document.querySelector('.view .spinner'), null, { timeout: 20000 });
        const m = await page.evaluate(() => {
          const small = [...document.querySelectorAll('.view button, .view a.btn, .nav a, .view select, .view input:not([type=file])')].filter((e) => e.offsetParent && !e.closest('.check') && !e.classList.contains('visually-hidden'))
            .map((e) => [e.textContent || e.getAttribute('aria-label'), e.getBoundingClientRect()]).filter(([, r]) => r.height < 39.5 && r.width > 0).map(([t, r]) => `${t}:${r.height}`);
          const noName = [...document.querySelectorAll('button, a, input, select, textarea')].filter((e) => e.offsetParent && !(e.textContent.trim() || e.getAttribute('aria-label') || e.labels?.length)).length;
          return { over: document.documentElement.scrollWidth, small, noName };
        });
        m.over -= s.viewport.width;
        assert.ok(m.over <= 0, `${name}/${v}: horizontal overflow ${m.over}px`);
        assert.deepEqual(m.small, [], `${name}/${v}: small touch targets`);
        assert.equal(m.noName, 0, `${name}/${v}: control without a name`);
        await page.screenshot({ path: `${out}/${engine}-${name}-${v.replace('/', '-')}.png` });
      }
      await ctx.close();
    }));
  },
  async 'Dateien: hochladen, bearbeiten, Konflikt, Verlauf'() {
    const { ctx, page } = await open();
    await goto(page, '#/files/projekt');
    await page.getByText('symbolischer Link, wird nicht geöffnet').waitFor();
    const f = { name: 'neu äöü.txt', mimeType: 'text/plain', buffer: Buffer.from('eins\n') };
    await page.locator('input[type=file]').setInputFiles(f);
    await page.getByText('1 von 1 Dateien übertragen').waitFor();
    assert.equal(fs.readFileSync(path.join(proj, f.name), 'utf8'), 'eins\n');
    await dlg(page).getByRole('button', { name: 'Schließen' }).last().click();
    await page.getByRole('link', { name: /neu äöü/ }).click();
    await btn(page, 'Bearbeiten').click();
    await page.locator('textarea').fill('zwei\n');
    await page.screenshot({ path: `${out}/${engine}-editor.png` });
    await btn(page, 'Speichern').click();
    await dlg(page).getByRole('button', { name: 'Speichern' }).click();
    await page.getByText('Datei gespeichert.').waitFor();
    assert.equal(fs.readFileSync(path.join(proj, f.name), 'utf8'), 'zwei\n');
    await btn(page, 'Wiederherstellen').click();
    await dlg(page).getByRole('button', { name: 'Wiederherstellen' }).click();
    await page.getByText('Version wiederhergestellt.').waitFor();
    assert.equal(fs.readFileSync(path.join(proj, f.name), 'utf8'), 'eins\n');
    // Someone else changes the file while the editor is open.
    await btn(page, 'Bearbeiten').click();
    await page.locator('textarea').fill('drei\n');
    fs.writeFileSync(path.join(proj, f.name), 'von anderer Stelle\n');
    await btn(page, 'Speichern').click();
    await dlg(page).getByRole('button', { name: 'Speichern' }).click();
    await page.getByText('Die Datei wurde zwischenzeitlich geändert').waitFor();
    assert.equal(fs.readFileSync(path.join(proj, f.name), 'utf8'), 'von anderer Stelle\n');
    // Leaving with unsaved text asks first.
    await goto(page, '#/system');
    await page.getByText('Änderungen verwerfen?').first().waitFor();
    await dlg(page).getByRole('button', { name: 'Abbrechen' }).click();
    assert.equal(await page.locator('textarea').inputValue(), 'drei\n');
    await ctx.close();
  },
  async 'Dateiinhalt wird nicht als HTML ausgeführt'() {
    fs.writeFileSync(path.join(proj, '<img src=x onerror=alert(1)>.txt'), '<script>alert(1)</script>"$(id)"');
    const { ctx, page } = await open();
    page.on('dialog', () => problems.push('XSS: alert was shown'));
    await goto(page, '#/files/projekt');
    await page.getByRole('link', { name: /onerror/ }).click();
    await page.getByText('<script>alert(1)</script>').waitFor();
    assert.equal(await page.locator('main img').count(), 0);
    await ctx.close();
  },
  async 'Ablauf anlegen, abarbeiten, exportieren'() {
    const { ctx, page } = await open();
    await goto(page, '#/workflows/neu');
    await page.getByLabel('Titel').fill('MariaDB einrichten');
    await page.getByLabel('Anleitung').fill('1. Paket installieren\n```sh\nsudo pkg install mariadb118-server\n```\n2. Aufräumen\n```sh\nrm -rf /tmp/alt\n```\n- [ ] Neustart geplant\n');
    await btn(page, 'Schritte prüfen').click();
    await page.getByText('3 Schritte erkannt').waitFor();
    await btn(page, 'Speichern').click();
    await page.getByText('0 von 3 Schritten abgeschlossen').waitFor();
    await page.getByText('Löscht Dateien ohne Rückfrage.').waitFor();
    const first = page.locator('.step').first();
    await first.getByRole('button', { name: 'erledigt' }).click();
    await page.getByText('1 von 3 Schritten abgeschlossen').waitFor();
    await page.locator('.step').nth(1).getByRole('button', { name: 'Ausgabe zuordnen' }).click();
    await dlg(page).getByRole('button', { name: 'Fehlermeldung' }).click();
    await dlg(page).getByLabel('Text', { exact: true }).fill('permission denied, password=geheimwort1');
    await dlg(page).getByRole('button', { name: 'Speichern' }).click();
    await page.locator('.step.failed').waitFor();
    await page.screenshot({ path: `${out}/${engine}-ablauf.png`, fullPage: true });
    await page.reload();
    await page.locator('.step.failed').waitFor();
    await btn(page, 'Protokoll exportieren').click();
    const [dl] = await Promise.all([page.waitForEvent('download'), dlg(page).getByRole('button', { name: 'Markdown' }).click()]);
    const txt = fs.readFileSync(await dl.path(), 'utf8');
    assert.ok(txt.includes('permission denied') && !txt.includes('geheimwort1'), txt);
    await ctx.close();
  },
  async 'Diagnose: Filter, Maskierung, Export'() {
    const { ctx, page } = await open();
    await goto(page, '#/diagnostics');
    await page.getByLabel('Protokoll', { exact: true }).selectOption('spiel');
    await btn(page, 'Fehler').click();
    await page.waitForFunction(() => document.querySelectorAll('.log li').length === 7);
    const t = await page.locator('.log').innerText();
    assert.ok(!/geheim\d/.test(t) && t.includes('[ENTFERNT]'));
    await btn(page, 'Bericht erstellen').click();
    const [dl] = await Promise.all([page.waitForEvent('download'), btn(page, 'Bericht laden').click()]);
    const list = execFileSync('unzip', ['-Z1', await dl.path()], { encoding: 'utf8' });
    assert.ok(list.includes('bericht.md') && list.includes('protokolle/spiel.txt'), list);
    const md = execFileSync('unzip', ['-p', await dl.path()], { encoding: 'utf8' });
    assert.ok(!/geheim\d/.test(md));
    await ctx.close();
  },
  async 'Sicherung und Wiederherstellung'() {
    const { ctx, page } = await open();
    await goto(page, '#/backup');
    await page.getByText('Spielkonfiguration').waitFor();
    await btn(page, 'Jetzt sichern').nth(1).click();
    await page.getByText('1 Dateien gesichert und geprüft.').waitFor();
    const f = path.join(proj, 'config/server.conf');
    const before = fs.readFileSync(f, 'utf8');
    fs.writeFileSync(f, 'kaputt');
    if (root) fs.chownSync(f, 65534, 65534);
    await btn(page, 'Wiederherstellen').first().click();
    await page.getByText('1 von 1 Dateien weichen ab').waitFor();
    await dlg(page).getByRole('button', { name: 'Wiederherstellen' }).click();
    await page.getByText('1 Dateien wiederhergestellt.').waitFor();
    assert.equal(fs.readFileSync(f, 'utf8'), before);
    await ctx.close();
  },
  async 'Dienstaktion verlangt Bestätigung (Antworten simuliert)'() {
    const { ctx, page } = await open({ serviceWorkers: 'block' });
    let calls = 0, confirmed = false;
    await page.route('**/api/services/list', (r) => r.fulfill({ json: { helper: true, services: [{ name: 'nginx', label: 'Webserver', state: 'running', enabled: true, configured: true, actions: ['start', 'stop', 'restart'] }, { name: 'sshd', state: 'running', enabled: true, protected: true, actions: [] }] } }));
    await page.route('**/api/confirm', (r) => { confirmed = true; return r.fulfill({ json: { seconds: 300 } }); });
    await page.route('**/api/services/nginx/stop', (r) => { calls++; return confirmed ? r.fulfill({ json: { ok: true, state: 'stopped' } }) : r.fulfill({ status: 403, json: { error: 'confirm_required', message: 'x' } }); });
    await goto(page, '#/services');
    await btn(page, 'Stoppen').click();
    const go = dlg(page).getByRole('button', { name: 'Stoppen' });
    assert.ok(await go.isDisabled(), 'stop without typing the name');
    await dlg(page).getByRole('textbox').fill('nginx');
    await page.screenshot({ path: `${out}/${engine}-dienst-stoppen.png` });
    await go.click();
    await page.getByRole('dialog', { name: 'Mit Passwort bestätigen' }).getByLabel('Passwort').fill(PW);
    await btn(page, 'Bestätigen').click();
    await page.getByText('nginx wurde gestoppt.').waitFor();
    assert.equal(calls, 2);
    await ctx.close();
  },
};

// These restart the server and therefore run alone, at the end.
const serial = {
  async 'Neustart des Servers: Text im Editor bleibt erhalten'() {
    const { ctx, page } = await open();
    await goto(page, '#/files/projekt/liesmich.txt?');
    await btn(page, 'Bearbeiten').click();
    await page.locator('textarea').fill('ungespeichert');
    await down();
    await btn(page, 'Speichern').click();
    await dlg(page).getByRole('button', { name: 'Speichern' }).click();
    await page.getByText('Keine Verbindung zum Server').waitFor();
    await up();
    await page.getByText('Deine Sitzung ist abgelaufen').waitFor({ timeout: 20000 });
    await page.getByRole('dialog', { name: 'Anmeldung' }).getByLabel('Passwort').fill(PW);
    await btn(page, 'Anmelden').click();
    await page.getByRole('dialog', { name: 'Anmeldung' }).waitFor({ state: 'detached' });
    assert.equal(await page.locator('textarea').inputValue(), 'ungespeichert');
    assert.ok(await page.locator('.offline').isHidden());
    await ctx.close();
  },
  async 'PWA: installierbar, offline nur Hülle, keine Serverdaten im Cache, Update'() {
    const { ctx, page } = await open();
    await page.getByRole('heading', { name: 'Übersicht' }).waitFor();
    await page.evaluate(() => navigator.serviceWorker.ready);
    await page.reload();
    await page.getByRole('meter', { name: 'CPU', exact: true }).waitFor();
    if (engine === 'chromium') {
      const cdp = await ctx.newCDPSession(page);
      const { installabilityErrors } = await cdp.send('Page.getInstallabilityErrors');
      assert.deepEqual(installabilityErrors.filter((e) => e.errorId !== 'in-incognito'), []);
    }
    const urls = await page.evaluate(async () => { const o = []; for (const k of await caches.keys()) for (const r of await (await caches.open(k)).keys()) o.push(new URL(r.url).pathname); return o; });
    assert.ok(urls.length > 10 && !urls.some((u) => u.startsWith('/api')), urls.join());
    assert.equal(await page.evaluate(() => localStorage.length + sessionStorage.length), 0);
    await down();
    await page.reload();
    await page.getByText('ServerDeck ist von außen absichtlich nicht erreichbar.').waitFor();
    await page.screenshot({ path: `${out}/${engine}-offline.png` });
    await up('0.0.2');
    await btn(page, 'Erneut versuchen').click();
    await login(page, 'anna');
    await page.getByRole('heading', { name: 'Übersicht' }).waitFor();
    await page.evaluate(async () => (await navigator.serviceWorker.getRegistration()).update());
    await page.getByText('Eine neue Version der Oberfläche ist bereit.').waitFor();
    await Promise.all([page.waitForEvent('load'), btn(page, 'Neu laden').click()]);
    await page.getByRole('heading', { name: 'Übersicht' }).waitFor();
    const keys = await page.evaluate(async () => { await new Promise((r) => setTimeout(r, 300)); return caches.keys(); });
    assert.ok(keys.length === 1 && keys[0].includes('0.0.2'), keys.join());
    await ctx.close();
  },
};

async function one(name, fn) {
  const t = Date.now();
  try { await fn(); console.log(`ok    ${name} (${Date.now() - t} ms)`); return true; } catch (e) { console.log(`FEHLER ${name}\n${e.stack}`); return false; }
}

(async () => {
  let ok = true;
  try {
    await up();
    browser = await playwright[engine].launch();
    // The sign-in test causes a failed attempt, so it stays apart from the others.
    const [first, ...rest] = Object.entries(tests).filter(([n]) => !process.env.ONLY || n.includes(process.env.ONLY));
    if (first) ok = await one(...first);
    for (let i = 0; i < rest.length; i += 3) ok = (await Promise.all(rest.slice(i, i + 3).map((t) => one(...t)))).every(Boolean) && ok;
    for (const t of Object.entries(serial).filter(([n]) => !process.env.ONLY || n.includes(process.env.ONLY))) ok = await one(...t) && ok;
    if (problems.length) { ok = false; console.log('Browserfehler:', [...new Set(problems)]); }
  } finally {
    await browser?.close();
    srv?.kill();
    fs.rmSync(tmp, { recursive: true, force: true });
  }
  console.log(`${engine}: ${ok ? 'alle Tests bestanden' : 'Tests fehlgeschlagen'}`);
  process.exit(ok ? 0 : 1);
})();
