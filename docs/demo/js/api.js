// Replaces js/api.js in the public demo. It holds invented sample data in
// memory and never opens a connection; the page's CSP forbids one as well.
export const DEMO = true;

export class ApiError extends Error {
  constructor(status, code, message) { super(message); this.status = status; this.code = code; }
}
export const onConnection = () => () => {};
export const isOnline = () => true;
export const setCSRF = () => {};
const handlers = {};
export const setHandlers = (h) => Object.assign(handlers, h);

const GB = 2 ** 30, MB = 2 ** 20;
const t0 = Date.now();
const ago = (min) => new Date(t0 - min * 60000).toISOString();
const wave = (base, span, speed) => base + span * Math.sin(Date.now() / speed) * Math.cos(Date.now() / (speed * 2.7));

const session = { user: 'demo', role: 'admin', totp: false, csrf: '', version: 'Demo', idle_minutes: 30, host: 'server.example',
  ssh: { user: 'admin', host: 'server.example', port: 22 }, cert_expires: new Date(t0 + 300 * 864e5).toISOString(),
  modules: [['system', 'Übersicht'], ['services', 'Dienste'], ['files', 'Dateien'], ['workflows', 'Abläufe'], ['diagnostics', 'Diagnose'], ['backup', 'Sicherungen']].map(([id, name]) => ({ id, name })) };

const live = () => {
  const cores = [0, 1, 2, 3].map((i) => Math.max(1, wave(14 + i * 4, 9, 6000 + i * 1700)));
  return { time: new Date().toISOString(), uptime_s: 1036800 + (Date.now() - t0) / 1000, cpu_percent: cores.reduce((a, b) => a + b) / 4, cores, load: [0.62, 0.48, 0.41],
    memory: { total: 3.8 * GB, used: wave(1.9, 0.1, 9000) * GB, free: 1.7 * GB, swap_total: 2 * GB, swap_used: 0 },
    temps: [0, 1, 2, 3].map((i) => ({ name: `CPU ${i}`, celsius: Math.round(wave(51 + i, 2, 8000)) })),
    net: [{ name: 're0', up: true, link_bps: 1e9, addrs: ['192.0.2.20/24'], rx_rate: wave(42000, 30000, 5000), tx_rate: wave(88000, 50000, 4000), rx_bytes: 48.2 * GB, tx_bytes: 91.7 * GB, rx_errors: 0, tx_errors: 0 }],
    filesystems: [{ mount: '/', device: '/dev/mmcsd0p2', type: 'ufs', total: 26 * GB, used: 13.1 * GB, avail: 10.8 * GB }, { mount: '/var/tmp', device: 'tmpfs', type: 'tmpfs', total: 0.5 * GB, used: 0.02 * GB, avail: 0.48 * GB }], missing: {} };
};
const fixed = { os: 'FreeBSD', os_version: '14.5-RELEASE', userland: '14.5-RELEASE', kernel: 'FreeBSD 14.5-RELEASE GENERIC', hostname: 'server.example', arch: 'amd64', cpu_model: 'Intel(R) Pentium(R) CPU N4200 @ 1.10GHz', cpus: 4,
  boot: ago(17280), packages: 84, missing: {}, disks: [{ name: 'mmcsd0', model: 'eMMC 32 GB', size: 29 * GB, partitions: [{ name: 'mmcsd0p1', size: 260 * MB, type: 'efi', label: 'efiboot0' }, { name: 'mmcsd0p2', size: 26.7 * GB, type: 'freebsd-ufs', label: 'rootfs' }, { name: 'mmcsd0p3', size: 2 * GB, type: 'freebsd-swap', label: 'swap0' }] }] };

const services = [
  { name: 'sshd', label: 'SSH-Zugang', state: 'running', enabled: true, configured: true, protected: true, actions: [] },
  { name: 'mysql-server', label: 'Datenbank', state: 'running', enabled: true, configured: true, actions: ['restart'] },
  { name: 'nginx', label: 'Webserver', state: 'running', enabled: true, configured: true, actions: ['start', 'stop', 'restart'] },
  { name: 'spielserver', label: 'Spielserver', state: 'stopped', enabled: false, configured: true, actions: ['start', 'stop', 'restart'] },
  { name: 'ntpd', state: 'running', enabled: true, protected: true, actions: [] }, { name: 'cron', state: 'running', enabled: true, actions: [] }];
const processes = [[912, 'mysql', 3.1, 412, 'mariadbd'], [1044, 'www', 0.4, 18, 'nginx: worker process'], [1040, 'root', 0, 9, 'nginx: master process'], [871, 'root', 0, 8, 'sshd: /usr/sbin/sshd [listener]'], [1101, 'serverdeck', 0.2, 24, 'serverdeck'], [1096, 'root', 0, 13, 'serverdeck'], [640, 'ntpd', 0, 6, 'ntpd'], [702, 'root', 0, 3, 'cron']]
  .map(([pid, user, cpu, mb, name]) => ({ pid, user, cpu, rss: mb * MB, name, elapsed_s: 1036000 - pid }));

// Path -> content, null for a directory
const tree = { 'conf': null, 'conf/server.conf': '# Beispielkonfiguration\nname = "Mein Server"\nport = 13000\nmax_players = 40\n\n[database]\nhost = 127.0.0.1\nname = game\n', 'conf/motd.txt': 'Willkommen!\n', 'log': null, 'log/server.log': 'Server bereit.\n', 'start.sh': '#!/bin/sh\n# Startet den Beispielserver\nset -eu\ncd "$(dirname "$0")"\nexec ./server --config conf/server.conf\n', 'liesmich.md': '# Beispielprojekt\n\nDiese Dateien gibt es nur in der Demo.\n' };
const versions = [{ id: 'v1', path: 'conf/server.conf', time: ago(2900), reason: 'edit', user: 'demo', size: 131, content: '# Beispielkonfiguration\nname = "Mein Server"\nport = 13000\nmax_players = 20\n' }];
const size = (p) => new TextEncoder().encode(tree[p] || '').length;
const entry = (p) => ({ name: p.split('/').pop(), path: p, kind: tree[p] === null ? 'dir' : 'file', size: size(p), mtime: ago(600), mode: tree[p] === null ? 'drwxrwx---' : '-rw-rw----' });
const sha = async (s) => [...new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(s)))].map((b) => b.toString(16).padStart(2, '0')).join('');
const keep = (path, reason) => { if (tree[path] != null) versions.unshift({ id: `v${Date.now()}`, path, time: new Date().toISOString(), reason, user: 'demo', size: size(path), content: tree[path] }); };

const step = (title, code, more = {}) => ({ title, code, kind: code ? 'command' : 'check', status: 'open', ...more });
const items = [{ id: 'beispiel', title: 'MariaDB einrichten', by: 'demo', created: ago(1500), updated: ago(90), rev: 1, source: '1. Paket installieren …', steps: [
  step('Paketkatalog aktualisieren', 'pkg update', { status: 'done', admin: ['pkg update'], outputs: [{ time: ago(100), kind: 'output', text: 'Updating FreeBSD repository catalogue...\nFreeBSD repository is up to date.' }] }),
  step('MariaDB installieren', 'pkg install mariadb118-server', { status: 'done', admin: ['pkg install mariadb118-server'] }),
  step('Dienst aktivieren und starten', 'sysrc mysql_enable=YES\nservice mysql-server start', { admin: ['sysrc mysql_enable=YES', 'service mysql-server start'], text: 'Danach muss der Dienst als „läuft“ erscheinen.' }),
  step('Status geprüft') ] }];

const logs = { system: [['info', 'kernel', 're0: link state changed to UP', 400], ['info', 'ntpd', 'kernel reports TIME_ERROR: 0x41: Clock Unsynchronized', 390], ['warn', 'kernel', 'warning: beispielhafte Meldung aus der Demo', 180], ['error', 'spielserver', 'error: cannot connect to database, password=[ENTFERNT]', 45], ['info', 'pkg', 'mariadb118-server installed', 40]],
  auth: [['info', 'sshd', 'Accepted publickey for admin from 192.0.2.31 port 52144 ssh2', 300], ['warn', 'sshd', 'Failed password for invalid user test from 192.0.2.77 port 40022 ssh2', 120]],
  serverdeck: [['info', 'login.ok', 'Benutzer demo, 192.0.2.31', 60], ['info', 'files.save', 'Benutzer demo, conf/server.conf', 50]] };
const backups = [{ id: 'b2', set: 'spielconf', created: ago(700), reason: 'schedule', files: 2, archive: 1843 }, { id: 'b1', set: 'serverdeck', created: ago(700), reason: 'schedule', files: 5, archive: 9216 }];

const no = (msg) => { throw new ApiError(403, 'demo', msg || 'Das geht in der Demo nicht.'); };
const missing = () => { throw new ApiError(404, 'not_found', 'Das gibt es nicht.'); };

async function answer(method, path, q, body) {
  const p = path.split('/').map(decodeURIComponent);
  switch (`${method} ${p.slice(0, 2).join('/')}`) {
    case 'GET session': case 'POST login': return session;
    case 'POST confirm': return { seconds: 300 };
    case 'POST logout': return {};
    case 'GET system/live': return live();
    case 'GET system/static': return fixed;
    case 'GET system/updates': return { base: 'none', packages: { available: true, catalog_time: ago(1500), packages: [{ package: 'curl-8.17.0', note: '8.18.0' }] } };
    case 'POST system/check-release': return { no_release: true };
    case 'GET services/list': return { helper: true, services };
    case 'GET services/processes': return { processes };
    case 'GET files/roots': return { roots: [{ id: 'spielserver', name: 'Spielserver', ok: true, writable: true }] };
    case 'GET files/list': case 'GET files/search': {
      const dir = q.path === '.' ? '' : `${q.path}/`;
      const l = Object.keys(tree).filter((x) => x.startsWith(dir) && (q.q ? x.toLowerCase().includes(q.q.toLowerCase()) : x !== dir && !x.slice(dir.length).includes('/'))).map(entry);
      return { writable: true, entries: l.sort((a, b) => (a.kind + a.name).localeCompare(b.kind + b.name)), space: { free: 10.8 * GB, total: 26 * GB } };
    }
    case 'GET files/text': if (tree[q.path] == null) missing(); return { content: tree[q.path], writable: true, crlf: false, sha256: await sha(tree[q.path]) };
    case 'GET files/checksum': return { sha256: await sha(tree[q.path]) };
    case 'GET files/history': return { versions: versions.filter((v) => v.path === q.path) };
    case 'GET files/recent': return { versions };
    case 'POST files/save': keep(body.path, 'edit'); tree[body.path] = body.content; return {};
    case 'POST files/mkdir': tree[body.path] = null; return {};
    case 'POST files/rename': tree[body.to] = tree[body.from]; delete tree[body.from]; return {};
    case 'POST files/restore': { const v = versions.find((x) => x.id === body.version); keep(v.path, 'restore'); tree[v.path] = v.content; return {}; }
    case 'POST files/delete': return { results: body.paths.map((x) => {
      if (Object.keys(tree).some((y) => y.startsWith(`${x}/`))) return { path: x, error: 'Das Verzeichnis ist nicht leer.' };
      keep(x, 'delete'); delete tree[x]; return { path: x };
    }) };
    case 'GET workflows/items': if (p[2]) return structuredClone(items.find((w) => w.id === p[2]) || missing());
      return { items: items.map((w) => ({ id: w.id, title: w.title, updated: w.updated, steps: w.steps.length, closed: w.steps.filter((s) => s.status === 'done' || s.status === 'skipped').length, failed: w.steps.filter((s) => s.status === 'failed').length })) };
    case 'POST workflows/parse': return no('Die Erkennung der Schritte läuft auf dem Server und fehlt in der Demo. Öffne den Beispielablauf.');
    case 'POST workflows/items': return no('Neue Abläufe gibt es in der Demo nicht. Öffne den Beispielablauf.');
    case 'PUT workflows/items': { const w = items.find((x) => x.id === p[2]); w.steps = structuredClone(body.steps); return { rev: ++w.rev }; }
    case 'DELETE workflows/items': items.splice(items.findIndex((w) => w.id === p[2]), 1); return {};
    case 'GET diagnostics/sources': return { sources: [{ id: 'system', name: 'Systemmeldungen' }, { id: 'auth', name: 'Anmeldungen' }, { id: 'serverdeck', name: 'ServerDeck' }] };
    case 'GET diagnostics/log': case 'GET diagnostics/events': {
      const events = p[1] === 'events';
      const l = logs[events ? 'serverdeck' : p[2]].filter(([lv, proc, msg, min]) => (!q.level || lv === 'error' || lv === q.level) && (!q.q || `${proc} ${msg}`.toLowerCase().includes(q.q.toLowerCase())) && (!q.hours || min <= q.hours * 60));
      return events ? { events: l.map(([level, action, msg, m]) => ({ level, action, msg, time: ago(m) })) } : { lines: l.map(([level, proc, msg, m]) => ({ level, proc, msg, time: ago(m) })) };
    }
    case 'GET backup/list': return { sets: [{ id: 'serverdeck', name: 'ServerDeck' }, { id: 'spielconf', name: 'Spielkonfiguration', paths: ['conf'] }], keep: 7, max_total: 2 * GB, used: backups.reduce((a, b) => a + b.archive, 0), space: { free: 10.8 * GB }, schedule: { enabled: true }, next: new Date(t0 + 6e7).toISOString(), backups };
    case 'POST backup/create': backups.unshift({ id: `b${Date.now()}`, set: body.set, created: new Date().toISOString(), reason: 'manual', files: 2, archive: 1843 }); return { files: 2 };
    case 'GET account/sessions': return { sessions: [{ id: '1', current: true, remote: '192.0.2.31', last_seen: new Date().toISOString(), agent: 'Dieser Browser' }] };
  }
  if (p[0] === 'services' && method === 'POST') {
    const s = services.find((x) => x.name === p[1]);
    s.state = p[2] === 'stop' ? 'stopped' : 'running';
    return { ok: true, state: s.state };
  }
  if (p[0] === 'backup') {
    if (p[2] === 'preview') return { files: [{ path: 'conf/server.conf', state: 'changed' }, { path: 'conf/motd.txt', state: 'same' }] };
    if (p[2] === 'restore') return { files: body.paths.map((x) => ({ path: x, state: 'restored' })) };
    if (method === 'DELETE') backups.splice(backups.findIndex((b) => b.id === p[1]), 1);
    return {};
  }
  return no();
}
const call = async (method, path, q, body) => { await new Promise((r) => setTimeout(r, 60)); return answer(method, path, q || {}, body || {}); };

export const get = (path, q) => call('GET', path, q);
export const post = (path, body) => call('POST', path, null, body);
export const put = (path, body) => call('PUT', path, null, body);
export const del = (path) => call('DELETE', path);
export const upload = async (q, file) => { if (file.size > MB) no('Die Demo nimmt nur kleine Textdateien an. Sie verlassen deinen Browser nicht.'); keep(q.path, 'upload'); tree[q.path] = await file.text(); return {}; };
export const download = () => { const d = document.getElementById('demo-note'); d.textContent = 'Downloads gibt es nur auf dem eigenen Server.'; setTimeout(() => { d.textContent = d.dataset.text; }, 4000); };
