import { h, icon, fill } from '../dom.js';
import * as api from '../api.js';
import { load, meter, panel, row, rows, status, button, loading, problem, toast } from '../ui.js';
import { bytes, date, duration, linkSpeed, number, percent, rate } from '../format.js';
import { state, can } from '../app.js';

const EVERY = 5000;

function attention(l, s) {
  const out = [];
  for (const f of l.filesystems || []) {
    if (f.read_only || !f.total) continue;
    const p = f.used / (f.used + f.avail || 1) * 100;
    if (p >= 85) out.push([p >= 95 ? 'error' : 'warn', `${f.mount} ist zu ${percent(p)} belegt, frei sind ${bytes(f.avail)}.`]);
  }
  const m = l.memory;
  if (m && m.free / m.total < 0.08) out.push(['warn', `Nur noch ${bytes(m.free)} Arbeitsspeicher frei.`]);
  if (m?.swap_total && m.swap_used / m.swap_total > 0.5) out.push(['warn', 'Mehr als die Hälfte des Swap-Speichers ist belegt.']);
  const hot = Math.max(...(l.temps || []).map((t) => t.celsius));
  if (hot >= 85) out.push(['error', `Die CPU ist ${number(hot)} °C heiß.`]);
  if (s?.reboot_pending) out.push(['warn', `Kernel ${s.kernel_installed} ist installiert, aber erst nach einem Neustart aktiv.`]);
  const exp = state.session.cert_expires && (new Date(state.session.cert_expires) - Date.now()) / 864e5;
  if (exp && exp < 21) out.push(['warn', `Das HTTPS-Zertifikat läuft in ${Math.max(0, Math.floor(exp))} Tagen ab.`]);
  return out;
}

const net = (n) => h('div', { class: 'net' }, h('h3', {}, n.name, ' ', status(n.up ? 'ok' : 'stopped', n.up ? 'verbunden' : 'getrennt')),
  rows(row('Empfang', rate(n.rx_rate)), row('Versand', rate(n.tx_rate)), n.link_bps > 0 && row('Verbindung', linkSpeed(n.link_bps)), row('Adressen', n.addrs.join(', ') || 'keine'),
    row('Seit Start', n.rx_rate == null && !n.rx_bytes && !n.tx_bytes ? null : `${bytes(n.rx_bytes)} empfangen, ${bytes(n.tx_bytes)} gesendet`), n.rx_errors + n.tx_errors > 0 && row('Fehler', `${n.rx_errors} / ${n.tx_errors}`)));

function live(l, s) {
  const nets = (l.net || []).filter((n) => n.up || n.addrs.length), idle = (l.net || []).filter((n) => !nets.includes(n));
  const notes = attention(l, s);
  const m = l.memory;
  const na = (k, d) => l.missing?.[k] || d || 'nicht verfügbar';
  const rootfs = (l.filesystems || []).find((f) => f.mount === '/');
  return [
    h('ul', { class: 'notes' }, notes.length ? notes.map(([k, t]) => h('li', { class: k }, icon(k), t)) : h('li', { class: 'ok' }, icon('ok'), 'Keine Auffälligkeiten bei Speicher, Temperatur und Zertifikat.')),
    panel('Auslastung', h('div', { class: 'meters' },
      l.cpu_percent == null ? row('CPU', na('cpu')) : meter('CPU', l.cpu_percent, 100, percent(l.cpu_percent), l.load ? `Load ${l.load.map((x) => number(x, 2)).join('  ')}` : na('load')),
      m ? meter('Arbeitsspeicher', m.used, m.total, `${bytes(m.used)} von ${bytes(m.total)}`, `${bytes(m.free)} sofort nutzbar`) : row('Arbeitsspeicher', na('memory')),
      m && (m.swap_total ? meter('Swap', m.swap_used, m.swap_total, `${bytes(m.swap_used)} von ${bytes(m.swap_total)}`) : row('Swap', 'nicht eingerichtet')),
      rootfs && meter('Systemspeicher', rootfs.used, rootfs.used + rootfs.avail, `${bytes(rootfs.avail)} frei`, `${rootfs.device}, ${rootfs.type}`)),
    l.cores?.length > 1 && h('details', {}, h('summary', {}, 'Einzelne Kerne'), h('div', { class: 'meters' }, l.cores.map((c, i) => meter(`Kern ${i}`, c, 100, percent(c)))))),
    panel('Temperatur', l.temps?.length ? rows(l.temps.map((t) => row(t.name, `${number(t.celsius, 1)} °C`))) : h('p', { class: 'muted' }, `Nicht verfügbar. ${na('temps', '')}`)),
    panel('Netzwerk', nets.length ? nets.map(net) : h('p', { class: 'muted' }, 'Keine verbundene Schnittstelle gefunden.'),
      idle.length > 0 && h('details', {}, h('summary', {}, 'Nicht verbundene Schnittstellen'), h('p', { class: 'muted' }, idle.map((n) => n.name).join(', ')))),
    panel('Dateisysteme', l.filesystems?.length ? h('div', { class: 'meters' }, l.filesystems.map((f) => meter(f.mount, f.used, f.used + f.avail, `${bytes(f.avail)} frei`, `${f.device}, ${f.type}${f.read_only ? ', nur lesbar' : ''}`))) : h('p', { class: 'muted' }, na('filesystems'))),
  ];
}

function facts(s, l) {
  return [panel('System', rows(row('Betriebssystem', `${s.os} ${s.os_version}`), s.userland && row('Userland', s.userland), row('Hostname', s.hostname), row('Architektur', s.arch),
    row('CPU', s.cpu_model || null), row('Threads', String(s.cpus)), row('Letzter Start', s.boot ? date(s.boot) : null), row('Betriebszeit', l?.uptime_s != null ? duration(l.uptime_s) : null),
    row('Systemzeit', l ? date(l.time) : null), row('Pakete', s.packages ?? s.missing?.packages ?? null), row('Kernel', s.kernel))),
  panel('Datenträger', s.disks?.length ? s.disks.map((d) => h('div', { class: 'net' }, h('h3', {}, d.name, h('small', {}, ` ${[d.model, bytes(d.size)].filter(Boolean).join(', ')}`)),
    rows(d.partitions.map((p) => row(p.name, [bytes(p.size), p.type, p.label].filter(Boolean).join(', ')))))) : h('p', { class: 'muted' }, s.missing?.disks || 'Nicht verfügbar.'))];
}

function updates(box) {
  return load(box, () => api.get('system/updates', null, { timeout: 60000 }), (u) => {
    const p = u.packages;
    return [rows(row('Grundsystem', { ready: 'Aktualisierung ist geladen und bereit', none: 'keine geladene Aktualisierung' }[u.base] || 'nicht verfügbar (Helper liefert keine Auskunft)'),
      row('Pakete', p.available ? (p.packages.length ? `${p.packages.length} veraltet` : 'alle aktuell') : p.reason), p.catalog_time && row('Stand des Katalogs', date(p.catalog_time))),
    p.packages?.length > 0 && h('details', {}, h('summary', {}, 'Veraltete Pakete'), h('ul', { class: 'plain' }, p.packages.map((x) => h('li', {}, x.package, x.note && ` → ${x.note}`)))),
    h('p', { class: 'muted' }, 'ServerDeck prüft nur lokal vorhandene Daten. Neue Kataloge lädst du per SSH mit „pkg update“ und „freebsd-update fetch“.')];
  });
}

export default async function overview(el) {
  const top = h('div', { class: 'stack' }, loading());
  const info = h('div', { class: 'stack' });
  const upd = h('div', {});
  const stamp = h('span', { class: 'muted' });
  fill(el, h('header', { class: 'head' }, h('h1', {}, 'Übersicht'), stamp), h('div', { class: 'columns' }, top, h('div', { class: 'stack' }, info, panel('Aktualisierungen', upd, can('operator') && button('ServerDeck-Version prüfen', async () => {
    const r = await api.post('system/check-release');
    toast(r.no_release ? 'Es ist noch keine Version veröffentlicht.' : r.newer ? `${r.latest} ist verfügbar. Installation per SSH, siehe INSTALLATION.md.` : 'ServerDeck ist aktuell.');
  })))));
  fill(upd, button('Aktualisierungen prüfen', () => updates(upd)));
  let s = null, timer = null, stopped = false, had = false;
  const tick = async () => {
    clearTimeout(timer);
    if (stopped || document.hidden) return;
    try {
      const l = await api.get('system/live');
      if (stopped) return;
      if (!s) {
        s = await api.get('system/static', null, { timeout: 40000 });
        if (stopped) return;
        fill(info, s.reference_platform && h('p', { class: 'note warn' }, icon('warn'), 'Dieses System ist kein FreeBSD. Die Anzeige dient nur der Entwicklung.'), facts(s, l));
      }
      const open = [...top.querySelectorAll('details')].map((d) => d.open);
      fill(top, live(l, s));
      top.querySelectorAll('details').forEach((d, i) => { d.open = !!open[i]; });
      stamp.textContent = `Stand ${new Date(l.time).toLocaleTimeString('de-DE')}`;
      had = true;
    } catch (e) {
      if (!had) fill(top, problem(e, tick));
      if (e.code === 'login_required') had = true;
    }
    if (!stopped) timer = setTimeout(tick, EVERY);
  };
  const vis = () => !document.hidden && tick();
  document.addEventListener('visibilitychange', vis);
  tick();
  return () => { stopped = true; clearTimeout(timer); document.removeEventListener('visibilitychange', vis); };
}
