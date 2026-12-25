// All traffic with the server goes through this file. The public demo replaces
// it with a version that only knows sample data.
export const DEMO = false;

export class ApiError extends Error {
  constructor(status, code, message) { super(message); this.status = status; this.code = code; }
}

let csrf = '';
let online = true;
const listeners = new Set();
export const onConnection = (f) => { listeners.add(f); return () => listeners.delete(f); };
function setOnline(v) { if (v !== online) { online = v; listeners.forEach((f) => f(v)); } }
export const isOnline = () => online;

const handlers = { login: null, confirm: null };
export const setHandlers = (h) => Object.assign(handlers, h);
export const setCSRF = (t) => { csrf = t || ''; };

const query = (q) => {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(q || {})) for (const x of [v].flat()) if (x !== '' && x != null) p.append(k, x);
  const s = p.toString();
  return s ? `?${s}` : '';
};
export const url = (path, q) => `/api/${path}${query(q)}`;

async function send(method, path, { q, body, timeout = 20000 } = {}) {
  const headers = {};
  if (csrf) headers['X-CSRF-Token'] = csrf;
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  let r;
  try {
    r = await fetch(url(path, q), {
      method, headers, credentials: 'same-origin', cache: 'no-store', redirect: 'error',
      body: body === undefined ? undefined : JSON.stringify(body), signal: AbortSignal.timeout(timeout),
    });
  } catch {
    setOnline(false);
    throw new ApiError(0, 'offline', method === 'GET' ? 'Der Server ist gerade nicht erreichbar.'
      : 'Keine Antwort vom Server. Prüfe den aktuellen Stand, bevor du es noch einmal versuchst.');
  }
  setOnline(true);
  const data = await r.json().catch(() => null);
  if (!r.ok || data === null) throw new ApiError(r.status, data?.error || 'http', data?.message || `Der Server antwortet mit Fehler ${r.status}.`);
  return data;
}

// call handles the two situations in which a person has to step in: an expired
// session and an action that needs the password again.
async function call(method, path, opt = {}) {
  try {
    return await send(method, path, opt);
  } catch (e) {
    if (e.code === 'confirm_required' && handlers.confirm && await handlers.confirm()) return send(method, path, opt);
    if (e.code === 'login_required') handlers.login?.();
    throw e;
  }
}

export const get = (path, q, opt) => call('GET', path, { q, ...opt });
export const post = (path, body = {}, opt) => call('POST', path, { body, ...opt });
export const put = (path, body, opt) => call('PUT', path, { body, ...opt });
export const del = (path) => call('DELETE', path);

// XHR because fetch cannot report upload progress in Safari.
export function upload(q, file, onProgress) {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open('PUT', url('files/upload', q));
    x.setRequestHeader('X-CSRF-Token', csrf);
    x.setRequestHeader('Content-Type', 'application/octet-stream');
    x.upload.onprogress = (e) => e.lengthComputable && onProgress(e.loaded / e.total);
    x.onload = () => {
      let d = null;
      try { d = JSON.parse(x.responseText); } catch { /* handled below */ }
      if (x.status === 200 && d) resolve(d);
      else reject(new ApiError(x.status, d?.error || 'http', d?.message || 'Der Upload ist fehlgeschlagen.'));
    };
    x.onerror = () => reject(new ApiError(0, 'offline', 'Die Verbindung wurde während des Uploads unterbrochen. Die Datei wurde nicht übernommen.'));
    x.send(file);
  });
}

export function download(path, q) {
  const a = document.createElement('a');
  a.href = url(path, q);
  a.download = '';
  document.body.append(a);
  a.click();
  a.remove();
}
