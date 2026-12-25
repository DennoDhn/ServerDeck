const nf = (d) => new Intl.NumberFormat('de-DE', { minimumFractionDigits: d, maximumFractionDigits: d });

export function bytes(n) {
  if (n == null) return 'nicht verfügbar';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${nf(i && n < 100 ? 1 : 0).format(n)} ${u[i]}`;
}
export const rate = (n) => (n == null ? 'wird gemessen' : `${bytes(n)}/s`);
export const percent = (n) => `${nf(0).format(n)} %`;
export const number = (n, d = 0) => nf(d).format(n);
export function duration(s) {
  const d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60);
  if (d) return `${d} ${d === 1 ? 'Tag' : 'Tage'} ${h} Std.`;
  if (h) return `${h} Std. ${m} Min.`;
  return m ? `${m} Min.` : `${Math.floor(s)} Sek.`;
}
export const date = (t) => new Date(t).toLocaleString('de-DE', { dateStyle: 'medium', timeStyle: 'short' });
export const linkSpeed = (b) => (b >= 1e9 ? `${number(b / 1e9, b % 1e9 ? 1 : 0)} Gbit/s` : `${number(b / 1e6)} Mbit/s`);
