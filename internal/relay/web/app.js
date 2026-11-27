(function () {
  'use strict';

  const { Directory } = window;

  const MAX_RELAYS = 10;
  const RELAYS_KEY = 'heimisgard.relays';
  const THEME_ID = 'heimisgard.theme';
  const THEMES = ['green', 'amber', 'cyan', 'violet'];
  const DIR_BATCH = 24;
  const ITEM_PAGE = 20;
  const FETCH_TIMEOUT_MS = 8000;
  const ID_RE = /^[a-z2-7]{52}$/;
  const MEDIA_RE = /^media\/[0-9a-f]{64}$/;
  const FILE_RE = /^files\/[0-9]{1,18}$/;
  const TABS = ['posts', 'videos', 'library', 'about'];

  const app = document.getElementById('app');
  const relayBar = document.getElementById('relay-bar');
  const hints = document.getElementById('hints');
  let cleanups = [];
  let relays = loadRelays();
  let nodeTabs = null;

  // ---------- helpers ----------

  // Builds elements without parsing HTML. Strings become text nodes.
  function h(tag, attrs, ...children) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === false || v == null) continue;
      el.setAttribute(k, v === true ? '' : String(v));
    }
    for (const c of children) if (c != null) el.append(c);
    return el;
  }
  const clear = (el) => el.replaceChildren();
  const BAD_CHARS = /[\u0000-\u0008\u000B-\u001F\u007F-\u009F\u200B\u202A-\u202E\u2060-\u2064\u2066-\u2069\uFEFF]/g;
  const str = (v, max) => (typeof v === 'string' ? v.replace(BAD_CHARS, '').slice(0, max) : '');
  const arr = (v) => (Array.isArray(v) ? v : []);
  const hostOf = (base) => { try { return new URL(base).host; } catch { return base; } };
  const shortId = (id) => id.slice(0, 6) + '…' + id.slice(-4);
  const setHints = (t) => { hints.textContent = t; };

  function fmtSize(n) {
    if (!Number.isFinite(n) || n < 0) return '';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0;
    while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
    return (i === 0 ? n.toFixed(0) : n.toFixed(1)) + ' ' + units[i];
  }

  function fmtDate(s) {
    const d = new Date(s);
    return Number.isNaN(d.getTime()) ? '' : d.toLocaleDateString();
  }

  function readTheme() {
    try { return localStorage.getItem(THEME_ID); } catch { return null; }
  }

  function applyTheme(t) {
    if (!THEMES.includes(t)) t = THEMES[0];
    document.documentElement.dataset.theme = t;
    try { localStorage.setItem(THEME_ID, t); } catch { /* storage unavailable */ }
  }

  function cycleTheme() {
    const i = THEMES.indexOf(document.documentElement.dataset.theme);
    applyTheme(THEMES[(i + 1) % THEMES.length]);
  }

  function normalizeRelay(input) {
    try {
      const u = new URL(String(input).trim());
      if ((u.protocol !== 'http:' && u.protocol !== 'https:') || u.username || u.password) return null;
      return u.origin;
    } catch {
      return null;
    }
  }

  function loadRelays() {
    try {
      const v = JSON.parse(localStorage.getItem(RELAYS_KEY));
      if (Array.isArray(v)) {
        const out = [...new Set(v.map(normalizeRelay).filter(Boolean))].slice(0, MAX_RELAYS);
        if (out.length) return out;
      }
    } catch { /* fall through to default */ }
    return [location.origin];
  }

  async function getJSON(url) {
    const ctl = new AbortController();
    const timer = setTimeout(() => ctl.abort(), FETCH_TIMEOUT_MS);
    try {
      const r = await fetch(url, { signal: ctl.signal, headers: { Accept: 'application/json' }, credentials: 'omit' });
      if (!r.ok) throw new Error('HTTP ' + r.status);
      return await r.json();
    } finally {
      clearTimeout(timer);
    }
  }

  function fetchNodesPage(base, { limit, offset, q }) {
    const params = new URLSearchParams({ limit: String(limit), offset: String(offset), q });
    return getJSON(`${base}/api/nodes?${params}`);
  }

  // Node-supplied relative URLs are only used if they match a strict pattern.
  function assetURL(base, id, rel, re) {
    return typeof rel === 'string' && re.test(rel) ? `${base}/${id}/${rel}` : null;
  }

  function initialAvatar(name, id, small) {
    const letter = (Array.from(String(name).trim())[0] || '?').toUpperCase();
    const el = h('div', { class: small ? 'avatar sm' : 'avatar', 'aria-hidden': 'true' }, letter);
    let hash = 0;
    for (const ch of id) hash = (hash * 31 + ch.charCodeAt(0)) >>> 0;
    el.style.backgroundColor = `hsl(${hash % 360} 45% 22%)`;
    return el;
  }

  // Loads one page at a time: when the button nears the viewport or is clicked.
  // load() resolves to true while more pages remain.
  function pager(host, load) {
    const status = h('div', { class: 'status pager-status', role: 'status' });
    const btn = h('button', { type: 'button', class: 'more' }, 'load more');
    host.append(status, btn);
    let busy = false;
    let done = false;
    let destroyed = false;

    async function step() {
      if (busy || done || destroyed) return;
      busy = true;
      btn.disabled = true;
      status.textContent = 'loading…';
      let more;
      try {
        more = await load();
      } catch {
        if (destroyed) return;
        busy = false;
        btn.disabled = false;
        status.textContent = 'could not load. use "load more" to retry.';
        return;
      }
      if (destroyed) return;
      busy = false;
      btn.disabled = false;
      status.textContent = '';
      if (!more) {
        done = true;
        btn.hidden = true;
        return;
      }
      requestAnimationFrame(() => {
        if (!destroyed && btn.getBoundingClientRect().top < window.innerHeight + 400) step();
      });
    }

    btn.addEventListener('click', step);
    const io = new IntersectionObserver(
      (entries) => { if (entries.some((e) => e.isIntersecting)) step(); },
      { rootMargin: '400px' }
    );
    io.observe(btn);
    step();
    return { destroy() { destroyed = true; io.disconnect(); } };
  }

  // Reads the next page offset from a response, or null when the list ends.
  function nextOffset(data, offset) {
    return Number.isInteger(data.next) && data.next > offset ? data.next : null;
  }

  // ---------- relay bar ----------

  function setRelays(list) {
    relays = list;
    localStorage.setItem(RELAYS_KEY, JSON.stringify(list));
    renderRelayBar();
    route();
  }

  function renderRelayBar() {
    clear(relayBar);
    for (const r of relays) {
      const rm = h('button', { type: 'button', class: 'chip-x', title: 'Remove ' + r, 'aria-label': 'Remove ' + r }, '×');
      rm.addEventListener('click', () => {
        if (relays.length > 1) setRelays(relays.filter((x) => x !== r));
      });
      relayBar.append(h('span', { class: 'chip' }, hostOf(r), rm));
    }
    const input = h('input', { type: 'url', placeholder: 'add relay https://…', 'aria-label': 'Add relay' });
    input.addEventListener('input', () => input.setCustomValidity(''));
    const form = h('form', { class: 'relay-add' }, input, h('button', { type: 'submit' }, 'add'));
    form.addEventListener('submit', (e) => {
      e.preventDefault();
      const n = normalizeRelay(input.value);
      if (!n) {
        input.setCustomValidity('Enter an http or https URL');
        input.reportValidity();
        return;
      }
      input.value = '';
      if (!relays.includes(n) && relays.length < MAX_RELAYS) setRelays([...relays, n]);
    });
    relayBar.append(form);
  }

  // ---------- directory page ----------

  function relayLabel(n) {
    return n.relays.length === 1 ? '1 relay' : `${n.relays.length} relays`;
  }

  function nodeLink(n) {
    return '#/node/' + n.id + '?r=' + encodeURIComponent(n.relays.join(','));
  }

  function nodeRow(n, rows) {
    if (!ID_RE.test(n.id)) return null;
    const badge = h('span', { class: 'col-relays' }, relayLabel(n));
    const a = h('a', { class: 'row node-grid', href: nodeLink(n), 'data-nav': true },
      h('span', { class: 'col-dot', 'aria-hidden': 'true' }, '●'),
      initialAvatar(n.name, n.id, true),
      h('span', { class: 'col-name' }, str(n.name, 100)),
      h('span', { class: 'col-desc' }, str(n.description, 500)),
      badge,
      h('span', { class: 'col-id' }, shortId(n.id)));
    rows.set(n.id, { a, badge });
    return a;
  }

  function renderDirectory() {
    setHints('/ search · j/k move · enter open · t theme');
    const search = h('input', { type: 'search', placeholder: 'search nodes…', 'aria-label': 'Search nodes', autocomplete: 'off', spellcheck: 'false' });
    const count = h('span', { class: 'dim' });
    const banner = h('div', { class: 'banner', hidden: true });
    const list = h('div');
    const more = h('div');
    app.replaceChildren(h('div', { class: 'page' },
      h('div', { class: 'toolbar' }, h('label', { class: 'cmd' }, h('span', { class: 'prompt' }, '$ grep -i'), search), count),
      banner,
      h('div', { class: 'tablehead node-grid' },
        h('span'), h('span'), h('span', {}, 'name'), h('span', { class: 'col-desc' }, 'description'),
        h('span', {}, 'relays'), h('span', { class: 'col-id' }, 'id')),
      h('div', { class: 'scroll' }, list, more)));

    const rows = new Map();
    let current = null;
    let timer = null;

    function start(q) {
      if (current) current.destroy();
      clear(list);
      clear(more);
      rows.clear();
      count.textContent = '';
      banner.hidden = true;
      const dir = new Directory(relays, q, fetchNodesPage, DIR_BATCH * 2);
      current = pager(more, async () => {
        const r = await dir.nextBatch(DIR_BATCH);
        for (const n of r.fresh) {
          const row = nodeRow(n, rows);
          if (row) list.append(row);
        }
        for (const n of r.updated) {
          const c = rows.get(n.id);
          if (c) { c.badge.textContent = relayLabel(n); c.a.setAttribute('href', nodeLink(n)); }
        }
        count.textContent = `${rows.size} online${r.exhausted ? '' : '+'}`;
        if (r.errors.length) {
          banner.hidden = false;
          banner.textContent = 'could not reach: ' + r.errors.map((e) => hostOf(e.base)).join(', ');
        }
        if (r.exhausted && rows.size === 0) {
          list.append(h('p', { class: 'empty' }, q ? 'no nodes match your search.' : 'no nodes are online right now.'));
        }
        return !r.exhausted;
      });
    }

    search.addEventListener('input', () => {
      clearTimeout(timer);
      timer = setTimeout(() => start(search.value.trim().slice(0, 100)), 300);
    });
    cleanups.push(() => { clearTimeout(timer); if (current) current.destroy(); });
    start('');
  }

  // ---------- node page ----------

  function back() {
    return h('p', {}, h('a', { href: '#/' }, '← all nodes'));
  }

  async function renderNode(id, nodeRelays, tab) {
    let alive = true;
    cleanups.push(() => { alive = false; });
    const candidates = nodeRelays.length ? nodeRelays : relays;
    app.replaceChildren(back(), h('p', { class: 'empty' }, 'connecting…'));

    let base = null;
    let profile = null;
    for (const r of candidates) {
      try {
        profile = await getJSON(`${r}/${id}/api/profile`);
        base = r;
        break;
      } catch { /* try the next relay */ }
      if (!alive) return;
    }
    if (!alive) return;
    if (!base) {
      const retry = h('button', { type: 'button' }, 'retry');
      retry.addEventListener('click', route);
      app.replaceChildren(back(), h('p', { class: 'empty' }, 'this node is offline or unreachable.'), retry);
      return;
    }

    setHints('1-4 tabs · j/k move · esc back · t theme');
    const avatarURL = assetURL(base, id, profile.avatar, MEDIA_RE);
    const name = str(profile.name, 100);
    const avatar = avatarURL
      ? h('img', { class: 'avatar', src: avatarURL, alt: '', loading: 'lazy', width: 72, height: 72, referrerpolicy: 'no-referrer' })
      : initialAvatar(name, id, false);
    const head = h('div', { class: 'node-head' }, avatar,
      h('div', { class: 'grow' },
        h('h1', {}, name),
        h('p', { class: 'clamp' }, str(profile.description, 500)),
        h('small', {}, 'id ' + shortId(id))),
      h('a', { class: 'back', href: '#/' }, '← back [esc]'));

    const panel = h('div', { class: 'panel' });
    const tabsEl = h('div', { class: 'tabs', role: 'tablist' });
    const buttons = TABS.map((t, i) => {
      const b = h('button', { type: 'button', role: 'tab', 'aria-selected': 'false' }, h('kbd', {}, String(i + 1)), t);
      b.addEventListener('click', () => show(t));
      tabsEl.append(b);
      return b;
    });
    app.replaceChildren(h('div', { class: 'page' }, head, tabsEl, panel));

    const ctx = { profile, nodeRelays };
    const builders = { posts: postsTab, videos: videosTab, library: libraryTab, about: aboutTab };
    let panelCleanup = () => {};
    cleanups.push(() => { panelCleanup(); nodeTabs = null; });
    const rel = encodeURIComponent(nodeRelays.join(','));

    function show(t) {
      panelCleanup();
      buttons.forEach((b, i) => b.setAttribute('aria-selected', String(TABS[i] === t)));
      clear(panel);
      history.replaceState(null, '', `#/node/${id}?r=${rel}&t=${t}`);
      panelCleanup = builders[t](panel, base, id, ctx);
    }
    nodeTabs = { select: (i) => { if (i >= 0 && i < TABS.length) show(TABS[i]); } };
    show(tab);
  }

  // Master/detail helper: marks one row as current and runs open() once per row.
  function selector() {
    let selected = null;
    return (item, open) => {
      if (selected === item) return;
      if (selected) selected.removeAttribute('aria-current');
      selected = item;
      item.setAttribute('aria-current', 'true');
      open(() => selected === item);
    };
  }

  // ---------- posts ----------

  function postsTab(host, base, id) {
    const list = h('div');
    const more = h('div');
    const reader = h('article', { class: 'pane detail' }, h('p', { class: 'empty' }, 'select a post'));
    host.append(h('div', { class: 'split' }, h('div', { class: 'pane' }, list, more), reader));
    const select = selector();
    const cache = new Map();

    function open(post, item) {
      select(item, async (current) => {
        const body = h('div', { class: 'prewrap' }, str(post.excerpt, 2000));
        reader.replaceChildren(h('h2', {}, str(post.title, 200)), h('time', {}, fmtDate(post.created_at)), body);
        if (post.truncated !== true || !Number.isInteger(post.id)) return;
        try {
          let full = cache.get(post.id);
          if (!full) {
            full = await getJSON(`${base}/${id}/api/posts/${post.id}`);
            cache.set(post.id, full);
          }
          if (current()) body.textContent = str(full.body, 20000);
        } catch {
          if (current()) body.append(h('p', { class: 'dim' }, '[could not load the full text]'));
        }
      });
    }

    function postRow(post) {
      const item = h('button', { type: 'button', class: 'row post-row', 'data-nav': true },
        h('strong', {}, str(post.title, 200)),
        h('small', {}, fmtDate(post.created_at)),
        h('span', { class: 'excerpt' }, str(post.excerpt, 200).replace(/\s+/g, ' ')));
      item.addEventListener('click', () => open(post, item));
      item.addEventListener('focus', () => open(post, item));
      return item;
    }

    let offset = 0;
    const p = pager(more, async () => {
      const d = await getJSON(`${base}/${id}/api/posts?limit=${ITEM_PAGE}&offset=${offset}`);
      const posts = arr(d.posts);
      if (offset === 0 && posts.length === 0) {
        list.append(h('p', { class: 'empty' }, 'no posts yet.'));
      }
      posts.forEach((post, i) => {
        const item = postRow(post);
        list.append(item);
        if (offset === 0 && i === 0) open(post, item);
      });
      const next = nextOffset(d, offset);
      if (next === null) return false;
      offset = next;
      return true;
    });
    return () => p.destroy();
  }

  // ---------- videos ----------

  function videosTab(host, base, id) {
    const list = h('div');
    const more = h('div');
    const stage = h('div', { class: 'pane detail' }, h('p', { class: 'empty' }, 'select a video'));
    host.append(h('div', { class: 'split' }, h('div', { class: 'pane' }, list, more), stage));
    const select = selector();

    function open(v, item, src, thumb) {
      select(item, () => {
        const title = str(v.title, 200);
        const frame = h('div', { class: 'frame' });
        const play = h('button', { type: 'button', class: 'play', 'aria-label': 'Play ' + title },
          thumb ? h('img', { src: thumb, alt: '' }) : null,
          h('span', { class: 'play-icon' }, '▶'));
        play.addEventListener('click', () => {
          const video = h('video', { controls: true, autoplay: true, playsinline: true, preload: 'none', src, poster: thumb });
          frame.replaceChildren(video);
          video.play().catch(() => {});
        });
        frame.append(play);
        stage.replaceChildren(frame, h('h2', {}, title),
          h('small', {}, [fmtSize(v.size), fmtDate(v.created_at)].filter(Boolean).join(' · ')),
          h('p', { class: 'prewrap' }, str(v.description, 2000)));
      });
    }

    function videoRow(v) {
      const src = assetURL(base, id, v.video, MEDIA_RE);
      if (!src) return null;
      const thumb = assetURL(base, id, v.thumb, MEDIA_RE);
      const item = h('button', { type: 'button', class: 'row video-row', 'data-nav': true },
        thumb ? h('img', { class: 'vthumb', src: thumb, alt: '', loading: 'lazy' }) : h('span', { class: 'vthumb' }, '▶'),
        h('span', { class: 'vinfo' }, h('strong', {}, str(v.title, 200)), h('small', {}, fmtSize(v.size))));
      item.addEventListener('click', () => open(v, item, src, thumb));
      item.addEventListener('focus', () => open(v, item, src, thumb));
      return { item, first: () => open(v, item, src, thumb) };
    }

    let offset = 0;
    const p = pager(more, async () => {
      const d = await getJSON(`${base}/${id}/api/videos?limit=${ITEM_PAGE}&offset=${offset}`);
      const videos = arr(d.videos);
      if (offset === 0 && videos.length === 0) list.append(h('p', { class: 'empty' }, 'no videos yet.'));
      let firstShown = offset !== 0;
      for (const v of videos) {
        const row = videoRow(v);
        if (!row) continue;
        list.append(row.item);
        if (!firstShown) { row.first(); firstShown = true; }
      }
      const next = nextOffset(d, offset);
      if (next === null) return false;
      offset = next;
      return true;
    });
    return () => p.destroy();
  }

  // ---------- library ----------

  function libraryTab(host, base, id) {
    let destroyers = [];

    function open(folder) {
      destroyers.forEach((d) => d());
      destroyers = [];
      clear(host);

      const crumbs = h('div', { class: 'cmd crumbs' }, h('span', { class: 'prompt' }, '$ ls'));
      const root = h('button', { type: 'button', class: 'link' }, '~/library');
      root.addEventListener('click', () => open(''));
      crumbs.append(root);
      const parts = folder ? folder.split('/') : [];
      parts.forEach((part, i) => {
        const path = parts.slice(0, i + 1).join('/');
        const b = h('button', { type: 'button', class: 'link' }, part);
        b.addEventListener('click', () => open(path));
        crumbs.append('/', b);
      });

      const folderList = h('div');
      const folderMore = h('div');
      const fileList = h('div');
      const fileMore = h('div');
      if (folder) {
        const up = h('button', { type: 'button', class: 'row', 'data-nav': true },
          h('span', { class: 'col-kind' }, 'd'), h('span', { class: 'col-name' }, '../'));
        up.addEventListener('click', () => open(parts.slice(0, -1).join('/')));
        folderList.append(up);
      }
      host.append(crumbs, h('div', { class: 'scroll box' }, folderList, folderMore, fileList, fileMore));

      const q = encodeURIComponent(folder);
      let fo = 0;
      let fi = 0;

      destroyers.push(pager(folderMore, async () => {
        const d = await getJSON(`${base}/${id}/api/library/folders?folder=${q}&limit=${ITEM_PAGE}&offset=${fo}`);
        for (const name of arr(d.folders)) {
          if (typeof name !== 'string' || name.includes('/')) continue;
          const b = h('button', { type: 'button', class: 'row', 'data-nav': true },
            h('span', { class: 'col-kind' }, 'd'), h('span', { class: 'col-name' }, name.slice(0, 100) + '/'));
          b.addEventListener('click', () => open(folder ? folder + '/' + name : name));
          folderList.append(b);
        }
        const next = nextOffset(d, fo);
        if (next === null) return false;
        fo = next;
        return true;
      }).destroy);

      destroyers.push(pager(fileMore, async () => {
        const d = await getJSON(`${base}/${id}/api/library?folder=${q}&limit=${ITEM_PAGE}&offset=${fi}`);
        const files = arr(d.files);
        if (fi === 0 && files.length === 0) fileList.append(h('p', { class: 'empty' }, 'no files here.'));
        for (const f of files) {
          const href = assetURL(base, id, f.url, FILE_RE);
          if (!href) continue;
          const name = str(f.name, 200);
          fileList.append(h('a', { class: 'row', href, download: name, 'data-nav': true },
            h('span', { class: 'col-kind' }, '-'), h('span', { class: 'col-name' }, name),
            h('span', { class: 'col-size' }, fmtSize(f.size))));
        }
        const next = nextOffset(d, fi);
        if (next === null) return false;
        fi = next;
        return true;
      }).destroy);
    }

    open('');
    return () => destroyers.forEach((d) => d());
  }

  // ---------- about ----------

  function copyButton(text) {
    const b = h('button', { type: 'button' }, 'copy');
    b.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(text);
        b.textContent = 'copied';
      } catch {
        b.textContent = 'copy failed';
      }
      setTimeout(() => { b.textContent = 'copy'; }, 1500);
    });
    return b;
  }

  function aboutTab(host, base, id, ctx) {
    const via = ctx.nodeRelays.length ? ctx.nodeRelays : [base];
    const link = `${location.origin}${location.pathname}#/node/${id}?r=${encodeURIComponent(via.join(','))}`;
    const dl = h('dl', { class: 'about' },
      h('dt', {}, 'name'), h('dd', {}, str(ctx.profile.name, 100)),
      h('dt', {}, 'node id'), h('dd', {}, id, copyButton(id)),
      h('dt', {}, 'share link'), h('dd', {}, link, copyButton(link)),
      h('dt', {}, 'relays'), h('dd', {}, via.map(hostOf).join(', ')),
      h('dt', {}, 'about'), h('dd', { class: 'prewrap' }, str(ctx.profile.description, 500)));
    host.append(h('div', { class: 'pane detail' }, h('h2', {}, 'about.txt'), dl));
    return () => {};
  }

  // ---------- routing and keys ----------

  function parseHash() {
    const raw = location.hash.slice(1) || '/';
    const [path, query = ''] = raw.split('?');
    const m = /^\/node\/([a-z2-7]{52})$/.exec(path);
    if (m) {
      const q = new URLSearchParams(query);
      const t = q.get('t');
      return {
        page: 'node',
        id: m[1],
        relays: (q.get('r') || '').split(',').map(normalizeRelay).filter(Boolean).slice(0, MAX_RELAYS),
        tab: TABS.includes(t) ? t : TABS[0],
      };
    }
    return { page: 'dir' };
  }

  function route() {
    cleanups.forEach((f) => f());
    cleanups = [];
    nodeTabs = null;
    const r = parseHash();
    if (r.page === 'node') renderNode(r.id, r.relays, r.tab);
    else renderDirectory();
    window.scrollTo(0, 0);
  }

  function moveFocus(dir) {
    const items = [...app.querySelectorAll('[data-nav]')].filter((el) => el.offsetParent !== null);
    if (!items.length) return;
    const i = items.indexOf(document.activeElement);
    const next = i < 0 ? (dir > 0 ? 0 : items.length - 1) : Math.min(items.length - 1, Math.max(0, i + dir));
    items[next].focus();
  }

  document.addEventListener('keydown', (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const t = e.target;
    const typing = t instanceof HTMLElement && (t.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(t.tagName));
    if (typing) {
      if (e.key === 'Escape') t.blur();
      return;
    }
    if (e.key === 't') {
      cycleTheme();
    } else if (e.key === '/') {
      const s = app.querySelector('input[type="search"]');
      if (s) { e.preventDefault(); s.focus(); }
    } else if (e.key === 'j' || e.key === 'k') {
      e.preventDefault();
      moveFocus(e.key === 'j' ? 1 : -1);
    } else if (/^[1-9]$/.test(e.key) && nodeTabs) {
      nodeTabs.select(Number(e.key) - 1);
    } else if (e.key === 'Escape' && parseHash().page === 'node') {
      location.hash = '#/';
    }
  });

  document.getElementById('theme-btn').addEventListener('click', cycleTheme);
  window.addEventListener('hashchange', route);
  applyTheme(readTheme());
  renderRelayBar();
  route();
})();
