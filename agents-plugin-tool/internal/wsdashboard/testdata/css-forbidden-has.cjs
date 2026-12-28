function findForbiddenHas(css, file) {
  const src = css.replace(/\/\*[\s\S]*?\*\//g, '');
  const violations = [];
  const highAncestorRe = /(?:^|(?<![a-zA-Z0-9_-]))(:root|html|body|\.dash|\.dbody|\.dwrap|\.dgrid)(?![a-zA-Z0-9_-])/;
  const stripBrackets = s => {
    let out = '', depth = 0, open = '';
    for (let i = 0; i < s.length; i++) {
      const ch = s[i];
      if (!depth && (ch === '[' || ch === '(')) { depth = 1; open = ch; continue; }
      if (depth) {
        if (ch === open) depth++;
        else if ((open === '[' && ch === ']') || (open === '(' && ch === ')')) depth--;
        continue;
      }
      out += ch;
    }
    return out;
  };
  const topBranches = body => {
    const out = []; let depth = 0, start = 0;
    for (let i = 0; i < body.length; i++) {
      const ch = body[i];
      if (ch === '(' || ch === '[') depth++;
      else if (ch === ')' || ch === ']') depth--;
      else if (depth === 0 && ch === ',') { out.push(body.slice(start, i)); start = i + 1; }
    }
    out.push(body.slice(start));
    return out;
  };
  const compoundBefore = pos => {
    let i = pos - 1;
    const parts = [];
    while (i >= 0) {
      const ch = src[i];
      if (ch === ')' || ch === ']') {
        const close = ch, open = ch === ')' ? '(' : '[';
        let depth = 1, end = i;
        i--;
        while (i >= 0 && depth > 0) {
          if (src[i] === close) depth++;
          else if (src[i] === open) depth--;
          i--;
        }
        parts.unshift(src.slice(i + 1, end + 1));
        continue;
      }
      if (ch === '(') {
        i--;
        while (i >= 0 && /[a-zA-Z0-9_-]/.test(src[i])) i--;
        if (i >= 0 && src[i] === ':') i--;
        continue;
      }
      if (/[\s,>+~{};]/.test(ch)) {
        if (ch === ',' || /\s/.test(ch)) {
          let j = i, depth = 0, foundOpen = -1;
          while (j >= 0) {
            const c = src[j];
            if (c === ')' || c === ']') depth++;
            else if (c === '(' || c === '[') {
              if (depth === 0) { foundOpen = j; break; }
              depth--;
            } else if (depth === 0 && (c === '{' || c === '}' || c === ';')) break;
            j--;
          }
          if (foundOpen >= 0 && src[foundOpen] === '(') {
            const branch = src.slice(foundOpen + 1, pos);
            const cur = topBranches(branch).at(-1).trim();
            if (cur === '' || !/[\s>+~]/.test(cur)) { i = foundOpen; continue; }
          }
        }
        break;
      }
      parts.unshift(ch);
      i--;
    }
    return parts.join('');
  };
  const re = /:has\(/g;
  let m;
  while ((m = re.exec(src))) {
    const start = m.index, bodyStart = start + 5;
    let depth = 1, end = bodyStart;
    while (end < src.length && depth > 0) {
      if (src[end] === '(') depth++;
      else if (src[end] === ')') depth--;
      end++;
    }
    const body = src.slice(bodyStart, end - 1);
    const expr = src.slice(start, end);
    if (topBranches(body).some(b => /^\s*[+~]/.test(b))) {
      violations.push(`${file}: sibling ${expr}`);
    }
    if (/:empty\b/.test(body)) {
      violations.push(`${file}: :empty inside ${expr}`);
    }
    const compound = stripBrackets(compoundBefore(start));
    if (highAncestorRe.test(compound)) {
      violations.push(`${file}: high-ancestor ${compound}${expr}`);
    }
  }
  return violations;
}

module.exports = { findForbiddenHas };
