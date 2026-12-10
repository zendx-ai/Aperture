package browser

const jsPickerHelpers = jsPublish + `
` + jsQuery + `
const attrEsc = (v) => String(v).replace(/\\/g, '\\\\').replace(/"/g, '\\"').replace(/[\r\n]/g, ' ');
const cssEsc = (v) => (typeof CSS !== 'undefined' && typeof CSS.escape === 'function')
  ? CSS.escape(String(v))
  : String(v).replace(/([^a-zA-Z0-9_-])/g, '\\$1');
const autoGenId = (id) => {
  if (!id || id.length > 80) return true;
  if (/^[0-9a-f]{8}-[0-9a-f]{4}-/i.test(id)) return true;
  if (/^(?::r[0-9a-z]+:|ember\d+|mui-\d+|radix-|headlessui-|react-select-|react-aria-|downshift-|el-id-|ng-[a-z]*\d+|yui_|uid[-_]?\d+)/i.test(id)) return true;
  if (/[0-9a-f]{8,}/i.test(id)) return true;
  if (/\d{5,}/.test(id)) return true;
  if (/[-_][a-z0-9]*\d[a-z0-9]{5,}$/i.test(id)) return true;
  return false;
};
const stableClasses = (e) => {
  if (!e || !e.classList) return [];
  const out = [];
  for (const c of e.classList) {
    if (!c || c.length < 2 || c.length > 48) continue;
    if (/^(?:css-|sc-|jss|jsx-|svelte-|_[a-f0-9]{4,}|[a-z]{1,2}-[a-z0-9]{5,}|\d)/.test(c)) continue;
    out.push(c);
    if (out.length >= 2) break;
  }
  return out;
};
const inOpenShadow = (e) => {
  let cur = e;
  while (cur) {
    const root = cur.getRootNode();
    if (root instanceof ShadowRoot) {
      if (root.mode === 'open') return true;
      cur = root.host;
      continue;
    }
    break;
  }
  return false;
};
const structuralSelector = (e, stopAt) => {
  const parts = [];
  let cur = e;
  for (let depth = 0; cur && cur.nodeType === 1 && cur !== stopAt && depth < 6; depth++) {
    const tag = cur.tagName.toLowerCase();
    if (tag === 'html') break;
    if (depth > 0 && tag === 'body') {
      parts.unshift('body');
      break;
    }
    if (depth > 0 && cur.id && !autoGenId(cur.id)) {
      parts.unshift('#' + cssEsc(cur.id));
      break;
    }
    const dt = cur.getAttribute('data-testid') || cur.getAttribute('data-test') || cur.getAttribute('data-qa');
    if (depth > 0 && dt && dt.length <= 80) {
      const attrName = cur.hasAttribute('data-testid') ? 'data-testid' : cur.hasAttribute('data-test') ? 'data-test' : 'data-qa';
      parts.unshift('[' + attrName + '="' + attrEsc(dt) + '"]');
      break;
    }
    const parent = cur.parentElement;
    let piece = tag;
    const cls = stableClasses(cur);
    if (cls.length) piece += '.' + cls.map(cssEsc).join('.');
    if (parent && tag !== 'body') {
      const sameTagSiblings = Array.from(parent.children).filter((s) => s.tagName === cur.tagName);
      if (sameTagSiblings.length > 1) {
        const idx = sameTagSiblings.indexOf(cur) + 1;
        piece += ':nth-of-type(' + idx + ')';
      }
    }
    parts.unshift(piece);
    if (parent) {
      cur = parent;
    } else {
      break;
    }
  }
  return parts.join(' > ');
};
`

const pickHitDrillScript = `function() {
  ` + jsPickerHelpers + `
  const el = this;
  const tag = el && el.tagName ? el.tagName.toLowerCase() : '';
  if (tag !== 'iframe' && tag !== 'frame') {
    return { isFrame: false };
  }
  const pierce = inOpenShadow(el);
  const candidates = [];
  for (const attr of ['data-testid', 'data-test', 'data-qa']) {
    const v = el.getAttribute(attr);
    if (v && v.length <= 120) candidates.push('iframe[' + attr + '="' + attrEsc(v) + '"]');
  }
  if (el.id && !autoGenId(el.id)) candidates.push('#' + cssEsc(el.id));
  for (const attr of ['name', 'title']) {
    const v = el.getAttribute(attr);
    if (v && v.length <= 120) candidates.push('iframe[' + attr + '="' + attrEsc(v) + '"]');
  }
  const src = el.getAttribute('src') || '';
  if (src && !src.includes('?') && !src.includes('#') && !src.includes('@') && src.length <= 140) {
    candidates.push('iframe[src="' + attrEsc(src) + '"]');
  }
  const path = structuralSelector(el, null);
  if (path) candidates.push(path);
  let chosen = '';
  let count = 0;
  for (const sel of candidates) {
    try {
      const m = query(document, sel, pierce);
      if (m.length === 1 && m[0] === el) {
        chosen = sel;
        count = 1;
        break;
      }
      if (!chosen && m.includes(el)) {
        chosen = sel;
        count = m.length;
      }
    } catch {}
  }
  const rect = el.getBoundingClientRect();
  const cs = getComputedStyle(el);
  const contentLeft = rect.left + (el.clientLeft || 0) + (parseFloat(cs.paddingLeft) || 0);
  const contentTop = rect.top + (el.clientTop || 0) + (parseFloat(cs.paddingTop) || 0);
  return {
    isFrame: true,
    frameSel: chosen,
    frameCount: count,
    frameShadow: pierce,
    contentLeft,
    contentTop
  };
}`

const pickInspectScript = `function(origin, framesArg, stepCounts, within) {
  ` + jsPickerHelpers + `
  const el = this;
  const meta = metadata(el);
  const tag = meta.tag || '';
  const isSens = sensitive(el);
  const shadow = inOpenShadow(el);
  const containsOrShadow = (container, node) => {
    let cur = node;
    while (cur) {
      if (cur === container) return true;
      if (cur.parentNode) { cur = cur.parentNode; continue; }
      const root = cur.getRootNode && cur.getRootNode();
      if (root instanceof ShadowRoot) { cur = root.host; continue; }
      break;
    }
    return false;
  };
  const candidates = [];
  const seen = new Set();

  if (within && within.selector) {
    let rows = [];
    try { rows = query(document, within.selector, within.shadow === 'open'); } catch {}
    const hostRow = rows.find((r) => r !== el && containsOrShadow(r, el));
    const pushRelCandidate = (sel, kind, label, baseDesc) => {
      if (!sel || sel.length > 500 || seen.has(sel) || !hostRow) return;
      let hostMatches = [];
      try {
        hostMatches = query(hostRow, sel, shadow);
      } catch { return; }
      if (!hostMatches.includes(el)) return;
      seen.add(sel);
      let missing = 0;
      let ambiguous = 0;
      let totalMatched = 0;
      const checkedRows = rows.slice(0, 50);
      for (const r of checkedRows) {
        let rm = [];
        try { rm = query(r, sel, shadow); } catch { rm = []; }
        if (rm.length === 0) missing++;
        else if (rm.length > 1) ambiguous++;
        totalMatched += rm.length;
      }
      let matchCount = hostMatches.length;
      let desc = baseDesc || '';
      if (ambiguous > 0) {
        matchCount = Math.max(hostMatches.length, 2);
        desc = (desc ? desc + ' · ' : '') + ambiguous + ' of ' + checkedRows.length + ' rows match multiple elements';
      } else if (missing > 0) {
        matchCount = 0;
        desc = (desc ? desc + ' · ' : '') + 'Missing in ' + missing + ' of ' + checkedRows.length + ' rows';
      } else {
        matchCount = 1;
        desc = (desc ? desc + ' · ' : '') + '1 match in each of ' + checkedRows.length + ' rows';
      }
      candidates.push({
        locator: { selector: sel },
        kind,
        label: String(label || kind).slice(0, 80),
        description: String(desc).slice(0, 180),
        matchCount,
        sensitive: isSens
      });
    };
    if (hostRow) {
      for (const attr of ['data-testid', 'data-test', 'data-qa']) {
        const v = el.getAttribute(attr);
        if (v && v.length <= 120) {
          pushRelCandidate('[' + attr + '="' + attrEsc(v) + '"]', 'testid', 'Row attribute · ' + attr, meta.role);
        }
      }
      const aria = !isSens ? el.getAttribute('aria-label') : '';
      if (aria && aria.length <= 120) {
        pushRelCandidate(tag + '[aria-label="' + attrEsc(aria) + '"]', 'aria-label', 'Row accessible label', '"' + aria.slice(0, 60) + '"');
      }
      for (const [attr, title] of [['name', 'Row attribute · name'], ['placeholder', 'Row attribute · placeholder']]) {
        const v = !isSens ? el.getAttribute(attr) : '';
        if (v && v.length <= 100 && !/secret|token|password|key/i.test(v)) {
          pushRelCandidate(tag + '[' + attr + '="' + attrEsc(v) + '"]', 'attributes', title, meta.role);
        }
      }
      const cls = stableClasses(el);
      if (cls.length) {
        pushRelCandidate(tag + '.' + cls.map(cssEsc).join('.'), 'attributes', 'Row element & class', meta.role);
      }
      const relStruct = structuralSelector(el, hostRow);
      if (relStruct) {
        pushRelCandidate(relStruct, 'path', 'Row-relative path', meta.role);
      }
      pushRelCandidate(tag, 'path', 'Row tag selector', meta.role);
    }
    return {
      tag,
      role: meta.role || '',
      accessibleName: isSens ? '' : (meta.name || ''),
      inShadow: shadow,
      sensitive: isSens,
      candidates: candidates.slice(0, 8),
      rowSuggestions: []
    };
  }

  const pushCandidate = (sel, kind, label, desc) => {
    if (!sel || sel.length > 500 || seen.has(sel)) return;
    let count = 0;
    try {
      const found = query(document, sel, shadow);
      if (!found.includes(el)) return;
      count = found.length;
    } catch { return; }
    seen.add(sel);
    candidates.push({
      locator: { selector: sel },
      kind,
      label: String(label || kind).slice(0, 80),
      description: String(desc || '').slice(0, 180),
      matchCount: count,
      sensitive: isSens
    });
  };

  // 1. Test attributes (highest priority — outranks even non-auto IDs & auto IDs).
  for (const attr of ['data-testid', 'data-test', 'data-qa']) {
    const v = el.getAttribute(attr);
    if (v && v.length <= 120) {
      pushCandidate('[' + attr + '="' + attrEsc(v) + '"]', 'testid', 'Test attribute · ' + attr, meta.role + (meta.name && !isSens ? ' · "' + meta.name.slice(0, 60) + '"' : ''));
    }
  }
  // 2. Non-generated explicit ID.
  if (el.id && !autoGenId(el.id)) {
    pushCandidate('#' + cssEsc(el.id), 'id', 'Stable ID · #' + el.id.slice(0, 40), meta.role + (meta.name && !isSens ? ' · "' + meta.name.slice(0, 60) + '"' : ''));
  }
  // 3. Accessible attributes expressible as CSS (role/name stay descriptions only).
  if (!isSens) {
    const aria = el.getAttribute('aria-label');
    if (aria && aria.length <= 120) {
      pushCandidate(tag + '[aria-label="' + attrEsc(aria) + '"]', 'aria-label', 'Accessible label', (meta.role ? meta.role + ' · ' : '') + '"' + aria.slice(0, 80) + '"');
    }
    if (el.labels && el.labels.length > 0) {
      const labelTxt = safeText(el.labels[0]).text.slice(0, 80);
      if (labelTxt) {
        const nameAttr = el.getAttribute('name');
        const sel = (el.id && !autoGenId(el.id))
          ? '#' + cssEsc(el.id)
          : (nameAttr ? tag + '[name="' + attrEsc(nameAttr) + '"]' : structuralSelector(el, null));
        pushCandidate(sel, 'label', 'Form label', 'Label "' + labelTxt + '"' + (meta.role ? ' · ' + meta.role : ''));
      }
    }
    for (const [attr, title] of [['name', 'Name attribute'], ['placeholder', 'Placeholder'], ['title', 'Title attribute'], ['alt', 'Alt text']]) {
      const v = el.getAttribute(attr);
      if (v && v.length <= 100 && !/secret|token|password|key/i.test(v)) {
        const typeAttr = tag === 'input' && el.type ? '[type="' + attrEsc(el.type) + '"]' : '';
        pushCandidate(tag + typeAttr + '[' + attr + '="' + attrEsc(v) + '"]', 'attributes', title, meta.role + (meta.name ? ' · "' + meta.name.slice(0, 60) + '"' : ''));
      }
    }
  }
  // 4. Stable semantic classes / role attribute combos.
  const cls = stableClasses(el);
  if (cls.length) {
    pushCandidate(tag + '.' + cls.map(cssEsc).join('.'), 'attributes', 'Element & class', meta.role + (!isSens && meta.name ? ' · "' + meta.name.slice(0, 60) + '"' : ''));
  }
  const roleAttr = el.getAttribute('role');
  if (roleAttr && !isSens) {
    pushCandidate(tag + '[role="' + attrEsc(roleAttr) + '"]', 'attributes', 'Role selector', 'Role "' + roleAttr + '"' + (meta.name ? ' · "' + meta.name.slice(0, 60) + '"' : ''));
  }
  // 5. Bounded structural CSS path.
  const struct = structuralSelector(el, null);
  if (struct) {
    pushCandidate(struct, 'path', 'Structural CSS path', meta.role + (!isSens && meta.name ? ' · "' + meta.name.slice(0, 60) + '"' : ''));
  }
  // 6. Auto-generated ID always ranked lowest (below test attributes, accessible attrs, and structural path).
  if (el.id && autoGenId(el.id)) {
    pushCandidate('#' + cssEsc(el.id), 'auto-id', 'Auto-generated ID (brittle)', 'ID looks generated; prefer higher-ranked candidates');
  }

  // Build rowSuggestions for repeating containers wrapping this element.
  const rowSuggestions = [];
  const seenRows = new Set();
  const buildFieldRel = (rowEl, fe, allRows) => {
    const fMeta = metadata(fe);
    const fSens = sensitive(fe);
    const fShadow = inOpenShadow(fe);
    const tryRel = (relSel) => {
      if (!relSel) return null;
      try {
        const m = query(rowEl, relSel, fShadow);
        if (m.length !== 1 || m[0] !== fe) return null;
        if (allRows && allRows.length > 1) {
          const sampleRows = allRows.slice(0, 25);
          for (const r of sampleRows) {
            const rm = query(r, relSel, fShadow);
            if (rm.length > 1) return null;
          }
        }
        return 1;
      } catch {}
      return null;
    };
    const sels = [];
    for (const attr of ['data-testid', 'data-test', 'data-qa']) {
      const v = fe.getAttribute(attr);
      if (v && v.length <= 100) sels.push('[' + attr + '="' + attrEsc(v) + '"]');
    }
    const fCls = stableClasses(fe);
    const fTag = fe.tagName.toLowerCase();
    if (fCls.length) sels.push(fTag + '.' + fCls.map(cssEsc).join('.'));
    const fPath = structuralSelector(fe, rowEl);
    if (fPath) sels.push(fPath);
    sels.push(fTag);
    let chosenSel = '';
    let chosenCount = 0;
    for (const s of sels) {
      const cnt = tryRel(s);
      if (cnt === 1) { chosenSel = s; chosenCount = 1; break; }
      if (!chosenSel && cnt) { chosenSel = s; chosenCount = cnt; }
    }
    if (!chosenSel) return null;
    let read = 'text', attribute = '', sample = '';
    if (fTag === 'a' && fe.getAttribute('href')) {
      read = 'attribute'; attribute = 'href'; sample = fSens ? '' : String(fe.getAttribute('href') || '').slice(0, 80);
    } else if (fTag === 'img' && fe.getAttribute('src')) {
      read = 'attribute'; attribute = 'src'; sample = fSens ? '' : String(fe.getAttribute('src') || '').slice(0, 80);
    } else if (fTag === 'time' && fe.getAttribute('datetime')) {
      read = 'attribute'; attribute = 'datetime'; sample = fSens ? '' : String(fe.getAttribute('datetime') || '').slice(0, 80);
    } else if (['input', 'textarea', 'select'].includes(fTag)) {
      read = 'value'; sample = fSens ? '' : String(fe.value || '').slice(0, 80);
    } else {
      sample = fSens ? '' : safeText(fe).text.slice(0, 80);
    }
    const rawName = (fe.getAttribute('data-testid') || fCls[0] || fMeta.name || fTag).toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '').slice(0, 32) || fTag;
    const fieldName = /^[a-z]/.test(rawName) ? rawName : 'field_' + rawName;
    return {
      name: fieldName,
      locator: { selector: chosenSel, shadow: fShadow ? 'open' : undefined },
      read,
      attribute: attribute || undefined,
      matchCount: chosenCount,
      sample
    };
  };

  const leafTags = new Set(['span', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'a', 'p', 'strong', 'em', 'img', 'button', 'input', 'time', 'small', 'label']);
  let cur = el;
  for (let hop = 0; cur && cur.nodeType === 1 && hop < 6 && rowSuggestions.length < 5; hop++) {
    const rTag = cur.tagName.toLowerCase();
    if (rTag !== 'body' && rTag !== 'html') {
      const rCls = stableClasses(cur);
      const rRole = cur.getAttribute('role');
      const parent = cur.parentElement;
      const rowSelectors = [];
      if (rCls.length) rowSelectors.push(rTag + '.' + rCls.map(cssEsc).join('.'));
      if (rRole && ['row', 'listitem', 'article'].includes(rRole)) rowSelectors.push(rTag + '[role="' + attrEsc(rRole) + '"]');
      if (['article', 'tr', 'li'].includes(rTag) && parent) {
        if (parent.id && !autoGenId(parent.id)) {
          rowSelectors.push('#' + cssEsc(parent.id) + ' > ' + rTag);
        } else {
          const pCls = stableClasses(parent);
          if (pCls.length) rowSelectors.push(parent.tagName.toLowerCase() + '.' + pCls.map(cssEsc).join('.') + ' > ' + rTag);
          else rowSelectors.push(rTag);
        }
      } else if (parent) {
        if (parent.id && !autoGenId(parent.id)) rowSelectors.push('#' + cssEsc(parent.id) + ' > ' + rTag + (rCls.length ? '.' + rCls.map(cssEsc).join('.') : ''));
        else if (rCls.length) rowSelectors.push(parent.tagName.toLowerCase() + ' > ' + rTag + '.' + cssEsc(rCls[0]));
      }
      for (const rs of rowSelectors) {
        if (seenRows.has(rs)) continue;
        let matches = [];
        try { matches = query(document, rs, shadow).filter(visible); } catch { continue; }
        if (matches.length < 2 || !matches.includes(cur)) continue;
        seenRows.add(rs);
        const previews = matches.slice(0, 3).map((m) => sensitive(m) ? '[sensitive]' : safeText(m).text.slice(0, 120));
        const fieldPool = [];
        const usedNames = new Set();
        const tryNodes = [el, ...query(cur, '[data-testid],[data-test],h1,h2,h3,h4,a[href],time,td,span,p', true)];
        for (const fn of tryNodes) {
          if (fieldPool.length >= 8) break;
          if (!visible(fn) || fn === cur) continue;
          if (fieldPool.some((f) => f._node === fn)) continue;
          const built = buildFieldRel(cur, fn, matches);
          if (!built || built.matchCount !== 1) continue;
          if (!built.sample && built.read === 'text') continue;
          let uniqueName = built.name;
          let suffix = 2;
          while (usedNames.has(uniqueName)) {
            uniqueName = built.name.slice(0, 28) + '_' + suffix++;
          }
          usedNames.add(uniqueName);
          built.name = uniqueName;
          built._node = fn;
          fieldPool.push(built);
        }
        if (fieldPool.length === 0 && cur === el && leafTags.has(rTag)) {
          seenRows.delete(rs);
          continue;
        }
        rowSuggestions.push({
          locator: { selector: rs },
          count: matches.length,
          previews,
          fields: fieldPool.map(({ _node, ...rest }) => rest)
        });
        break;
      }
    }
    cur = cur.parentElement;
  }

  rowSuggestions.sort((a, b) => (b.fields.length > 0 ? 1 : 0) - (a.fields.length > 0 ? 1 : 0));

  return {
    tag,
    role: meta.role || '',
    accessibleName: isSens ? '' : (meta.name || ''),
    inShadow: shadow,
    sensitive: isSens,
    candidates: candidates.slice(0, 8),
    rowSuggestions
  };
}`
