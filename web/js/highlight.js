import { h } from './dom.js';

const rules = {
  shell: [['com', /#.*/y, true], ['str', /"(?:\\.|[^"\\])*"|'[^']*'/y], ['var', /\$(?:\w+|\{[^}]*\}|[?!@*#$])/y], ['adm', /\b(?:sudo|doas|su)\b/y], ['op', /\|\||&&|[|;&<>]+/y], ['opt', /(?<=\s)--?[\w-]+/y]],
  conf: [['com', /(?:#|;|\/\/).*/y, true], ['str', /"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'/y], ['num', /\b\d+(?:\.\d+)*\b/y], ['var', /[\w.-]+(?=\s*[=:])/y], ['op', /[{}[\]=:]/y]],
};

export function language(name) {
  const ext = name.toLowerCase().split('.').pop();
  return ['sh', 'bash', 'csh', 'zsh', 'rc', '', 'shell', 'console', 'terminal'].includes(ext) ? 'shell' : 'conf';
}

// highlight returns nodes; long texts stay plain to keep the phone responsive.
export function highlight(text, lang) {
  if (text.length > 60000) return [text];
  const out = [];
  let plain = '';
  const flush = () => { if (plain) { out.push(plain); plain = ''; } };
  for (let i = 0; i < text.length;) {
    let hit = null;
    for (const [cls, re, wordStart] of rules[lang]) {
      if (wordStart && i && !/\s/.test(text[i - 1])) continue;
      if (/\w/.test(text[i]) && i && /\w/.test(text[i - 1])) break;
      re.lastIndex = i;
      const m = re.exec(text);
      if (m && m[0]) { hit = [cls, m[0]]; break; }
    }
    if (hit) { flush(); out.push(h('span', { class: `t-${hit[0]}` }, hit[1])); i += hit[1].length; } else plain += text[i++];
  }
  flush();
  return out;
}

export const code = (text, lang = 'shell') => h('pre', { class: 'code', tabindex: 0 }, h('code', {}, highlight(text, lang)));
