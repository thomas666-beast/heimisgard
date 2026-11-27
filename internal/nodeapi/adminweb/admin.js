(function () {
  'use strict';

  const KEY = 'heimisgard.admin.token';
  const THEME_ID = 'heimisgard.theme';
  const THEMES = ['green', 'amber', 'cyan', 'violet'];
  const MEDIA_RE = /^media\/[0-9a-f]{64}$/;
  const PAGE = 20;
  const app = document.getElementById('app');
  const tabsEl = document.getElementById('tabs');
  const topActions = document.getElementById('top-actions');
  const nodeLabel = document.getElementById('node-name');
  const statusLeft = document.getElementById('status-left');
  let token = readToken();
  let selectTab = null;

  // ---------- helpers ----------

  function h(tag, attrs, ...kids) {
    const el = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs || {})) {
      if (v === false || v == null) continue;
      el.setAttribute(k, v === true ? '' : String(v));
    }
    for (const c of kids) if (c != null) el.append(c);
    return el;
  }
  const clear = (el) => el.replaceChildren();
  const arr = (v) => (Array.isArray(v) ? v : []);
  const str = (v, max) => (typeof v === 'string' ? v.slice(0, max) : '');

  function fmtSize(n) {
    if (!Number.isFinite(n) || n < 0) return '';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0;
    while (n >= 1024 && i < units.length - 1) { n /= 1024; i++; }
    return (i === 0 ? n.toFixed(0) : n.toFixed(1)) + ' ' + units[i];
  }

  function fmtDate(s) {
    const d = new Date(s);
    return Number.isNaN(d.getTime()) ? '' : d.toLocaleString();
  }

  function readToken() {
    const m = /(?:^|&)token=([0-9a-f]{64})(?:&|$)/.exec(location.hash.slice(1));
    if (m) {
      sessionStorage.setItem(KEY, m[1]);
      history.replaceState(null, '', location.pathname);
      return m[1];
    }
    return sessionStorage.getItem(KEY) || '';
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

  async function api(method, path, body) {
    const opts = { method, headers: { Authorization: 'Bearer ' + token } };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    const r = await fetch(path, opts);
    if (r.status === 204) return null;
    let data = {};
    try { data = await r.json(); } catch { /* empty body */ }
    if (!r.ok) {
      const e = new Error(data.error || 'HTTP ' + r.status);
      e.status = r.status;
      throw e;
    }
    return data;
  }

  // Raw-body upload with progress; resolves to {hash, size, mime}.
  function upload(file, onProgress) {
    return new Promise((resolve, reject) => {
      const x = new XMLHttpRequest();
      x.open('POST', '/admin/api/blobs');
      x.setRequestHeader('Authorization', 'Bearer ' + token);
      x.setRequestHeader('Content-Type', 'application/octet-stream');
      x.upload.onprogress = (e) => { if (e.lengthComputable) onProgress(e.loaded / e.total); };
      x.onload = () => {
        let d = {};
        try { d = JSON.parse(x.responseText); } catch { /* ignore */ }
        if (x.status === 201) resolve(d);
        else reject(new Error(d.error || 'upload failed (HTTP ' + x.status + ')'));
      };
      x.onerror = () => reject(new Error('network error (is the file larger than -max-upload?)'));
      x.send(file);
    });
  }

  function msg() {
    const el = h('p', { class: 'msg', role: 'status' });
    return {
      el,
      ok(t) { el.className = 'msg ok'; el.textContent = t; },
      err(t) { el.className = 'msg err'; el.textContent = t; },
      clear() { el.className = 'msg'; el.textContent = ''; },
    };
  }

  const field = (label, input) => h('label', { class: 'field' }, h('span', {}, label), input);
  const card = (title, ...kids) => h('section', { class: 'card' }, h('h2', {}, title), ...kids);
  const scroller = (el) => h('div', { class: 'scroll' }, el);
  const cols = (...kids) => h('div', { class: 'cols' }, ...kids);
  const nextOf = (d, offset) => (Number.isInteger(d.next) && d.next > offset ? d.next : null);

  // load(offset, rows) appends rows to `rows` and returns the next offset or null.
  function pager(host, load, emptyText) {
    const rows = h('div');
    const note = h('p', { class: 'msg' });
    const more = h('button', { type: 'button', class: 'more', hidden: true }, 'load more');
    host.append(rows, note, more);
    let offset = 0;
    let busy = false;

    async function step() {
      if (busy) return;
      busy = true;
      more.disabled = true;
      try {
        const next = await load(offset, rows);
        note.textContent = rows.children.length === 0 ? emptyText : '';
        if (next === null) more.hidden = true;
        else { offset = next; more.hidden = false; }
      } catch (e) {
        note.textContent = 'could not load: ' + e.message;
        more.hidden = false;
      }
      busy = false;
      more.disabled = false;
    }
    more.addEventListener('click', step);

    function reset() {
      offset = 0;
      clear(rows);
      note.textContent = '';
      more.hidden = true;
      step();
    }
    reset();
    return { reset };
  }

  // ---------- profile ----------

  function setNodeName(n) {
    nodeLabel.textContent = n ? ' // ' + n : '';
  }

  function profileTab() {
    const status = msg();
    const name = h('input', { maxlength: 64, required: true });
    const desc = h('textarea', { maxlength: 500, rows: 4 });
    const file = h('input', { type: 'file', accept: 'image/png,image/jpeg,image/gif,image/webp' });
    const remove = h('input', { type: 'checkbox' });
    const bar = h('progress', { max: 1, value: 0, hidden: true });
    const save = h('button', { type: 'submit' }, 'save profile');
    const pv = {
      img: h('img', { class: 'avatar', alt: '', width: 96, height: 96, hidden: true }),
      name: h('strong', { class: 'pv-name' }),
      desc: h('p', { class: 'pv-desc' }),
    };
    let avatarHash = '';

    const form = h('form', {}, field('name', name), field('description', desc), field('new avatar', file),
      h('label', { class: 'inline row' }, remove, 'remove current avatar'), bar, save, status.el);

    name.addEventListener('input', () => { pv.name.textContent = name.value || '(unnamed)'; });
    desc.addEventListener('input', () => { pv.desc.textContent = desc.value; });

    async function load() {
      const p = await api('GET', '/api/profile');
      name.value = str(p.name, 64);
      desc.value = str(p.description, 500);
      pv.name.textContent = name.value || '(unnamed)';
      pv.desc.textContent = desc.value;
      setNodeName(name.value);
      avatarHash = '';
      pv.img.hidden = true;
      if (typeof p.avatar === 'string' && MEDIA_RE.test(p.avatar)) {
        avatarHash = p.avatar.slice('media/'.length);
        pv.img.setAttribute('src', '/' + p.avatar);
        pv.img.hidden = false;
      }
    }

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      save.disabled = true;
      status.clear();
      try {
        let hash = remove.checked ? '' : avatarHash;
        if (file.files[0]) {
          bar.hidden = false;
          hash = (await upload(file.files[0], (f) => { bar.value = f; })).hash;
        }
        await api('PUT', '/admin/api/profile', { name: name.value.trim(), description: desc.value, avatar_hash: hash });
        status.ok('saved. relays pick up the change within a few seconds.');
        file.value = '';
        remove.checked = false;
        await load();
      } catch (err) {
        status.err(err.message);
      }
      bar.hidden = true;
      save.disabled = false;
    });

    load().catch((err) => status.err(err.message));
    return cols(
      card('profile.conf', form),
      card('visitor-view', h('div', { class: 'profile-card' }, pv.img, h('div', {}, pv.name, pv.desc))),
    );
  }

  // ---------- posts ----------

  function postsTab() {
    const status = msg();
    const title = h('input', { maxlength: 120, required: true });
    const body = h('textarea', { maxlength: 20000, rows: 10 });
    const submit = h('button', { type: 'submit' }, 'publish');
    const cancel = h('button', { type: 'button', hidden: true }, 'cancel edit');
    const form = h('form', {}, field('title', title), field('text', body),
      h('div', { class: 'row' }, submit, cancel), status.el);
    const listHost = h('div');
    let editing = null;
    let list = null;

    function stopEditing() {
      editing = null;
      title.value = '';
      body.value = '';
      submit.textContent = 'publish';
      cancel.hidden = true;
    }
    cancel.addEventListener('click', stopEditing);

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      submit.disabled = true;
      status.clear();
      try {
        const payload = { title: title.value.trim(), body: body.value };
        if (editing === null) await api('POST', '/admin/api/posts', payload);
        else await api('PUT', '/admin/api/posts/' + editing, payload);
        status.ok(editing === null ? 'published.' : 'saved.');
        stopEditing();
        list.reset();
      } catch (err) {
        status.err(err.message);
      }
      submit.disabled = false;
    });

    list = pager(listHost, async (offset, rows) => {
      const d = await api('GET', `/api/posts?limit=${PAGE}&offset=${offset}`);
      for (const p of arr(d.posts)) {
        if (!Number.isInteger(p.id)) continue;
        const edit = h('button', { type: 'button' }, 'edit');
        const del = h('button', { type: 'button', class: 'danger' }, 'delete');
        const row = h('div', { class: 'item' },
          h('div', { class: 'grow' }, h('strong', {}, str(p.title, 200)), h('small', {}, fmtDate(p.created_at))),
          edit, del);
        edit.addEventListener('click', async () => {
          try {
            const full = await api('GET', '/api/posts/' + p.id);
            editing = p.id;
            title.value = str(full.title, 120);
            body.value = str(full.body, 20000);
            submit.textContent = 'save changes';
            cancel.hidden = false;
            title.focus();
          } catch (err) {
            status.err(err.message);
          }
        });
        del.addEventListener('click', async () => {
          if (!confirm('Delete this post?')) return;
          try { await api('DELETE', '/admin/api/posts/' + p.id); row.remove(); } catch (err) { status.err(err.message); }
        });
        rows.append(row);
      }
      return nextOf(d, offset);
    }, 'no posts yet.');

    return cols(card('new-post', form), card('posts.log', scroller(listHost)));
  }

  // ---------- videos ----------

  function videosTab() {
    const status = msg();
    const title = h('input', { maxlength: 120, required: true });
    const desc = h('textarea', { maxlength: 2000, rows: 3 });
    const video = h('input', { type: 'file', accept: 'video/*', required: true });
    const thumb = h('input', { type: 'file', accept: 'image/png,image/jpeg,image/gif,image/webp' });
    const bar = h('progress', { max: 1, value: 0, hidden: true });
    const label = h('small');
    const submit = h('button', { type: 'submit' }, 'upload video');
    const form = h('form', {}, field('title', title), field('description', desc),
      field('video file', video), field('thumbnail (optional)', thumb), bar, label, submit, status.el);
    const listHost = h('div');
    let list = null;

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      submit.disabled = true;
      status.clear();
      bar.hidden = false;
      try {
        label.textContent = 'uploading video...';
        const v = await upload(video.files[0], (f) => { bar.value = f; });
        let thumbHash = '';
        if (thumb.files[0]) {
          label.textContent = 'uploading thumbnail...';
          bar.value = 0;
          thumbHash = (await upload(thumb.files[0], (f) => { bar.value = f; })).hash;
        }
        await api('POST', '/admin/api/videos', {
          title: title.value.trim(), description: desc.value, blob_hash: v.hash, thumb_hash: thumbHash,
        });
        status.ok('video published.');
        form.reset();
        list.reset();
      } catch (err) {
        status.err(err.message);
      }
      bar.hidden = true;
      label.textContent = '';
      submit.disabled = false;
    });

    list = pager(listHost, async (offset, rows) => {
      const d = await api('GET', `/api/videos?limit=${PAGE}&offset=${offset}`);
      for (const v of arr(d.videos)) {
        if (!Number.isInteger(v.id)) continue;
        const del = h('button', { type: 'button', class: 'danger' }, 'delete');
        const row = h('div', { class: 'item' },
          h('div', { class: 'grow' }, h('strong', {}, str(v.title, 200)),
            h('small', {}, fmtSize(v.size) + ' · ' + fmtDate(v.created_at))),
          del);
        del.addEventListener('click', async () => {
          if (!confirm('Delete this video?')) return;
          try { await api('DELETE', '/admin/api/videos/' + v.id); row.remove(); } catch (err) { status.err(err.message); }
        });
        rows.append(row);
      }
      return nextOf(d, offset);
    }, 'no videos yet.');

    return cols(card('upload', form), card('videos.db', scroller(listHost)));
  }

  // ---------- library ----------

  function libraryTab() {
    const status = msg();
    const folder = h('input', { maxlength: 400, placeholder: 'tools/linux  (empty = top level)' });
    const file = h('input', { type: 'file', required: true });
    const name = h('input', { maxlength: 200, required: true });
    const bar = h('progress', { max: 1, value: 0, hidden: true });
    const submit = h('button', { type: 'submit' }, 'upload file');
    file.addEventListener('change', () => {
      if (file.files[0] && !name.value) name.value = file.files[0].name;
    });
    const form = h('form', {}, field('folder', folder), field('file', file), field('name', name), bar, submit, status.el);

    const crumb = h('strong', {}, '/');
    const up = h('button', { type: 'button' }, '..');
    const foldersHost = h('div');
    const filesHost = h('div');
    let current = '';
    let folders = null;
    let files = null;

    function go(path) {
      current = path;
      crumb.textContent = '/' + path;
      up.disabled = path === '';
      folders.reset();
      files.reset();
    }
    up.addEventListener('click', () => go(current.split('/').slice(0, -1).join('/')));

    folders = pager(foldersHost, async (offset, rows) => {
      const d = await api('GET', `/api/library/folders?folder=${encodeURIComponent(current)}&limit=${PAGE}&offset=${offset}`);
      for (const f of arr(d.folders)) {
        if (typeof f !== 'string' || f.includes('/')) continue;
        const b = h('button', { type: 'button', class: 'link' }, f.slice(0, 100) + '/');
        b.addEventListener('click', () => go(current ? current + '/' + f : f));
        rows.append(h('div', { class: 'item' }, b));
      }
      return nextOf(d, offset);
    }, 'no subfolders.');

    files = pager(filesHost, async (offset, rows) => {
      const d = await api('GET', `/api/library?folder=${encodeURIComponent(current)}&limit=${PAGE}&offset=${offset}`);
      for (const f of arr(d.files)) {
        if (!Number.isInteger(f.id)) continue;
        const del = h('button', { type: 'button', class: 'danger' }, 'delete');
        const row = h('div', { class: 'item' },
          h('div', { class: 'grow' }, h('strong', {}, str(f.name, 200)), h('small', {}, fmtSize(f.size))), del);
        del.addEventListener('click', async () => {
          if (!confirm('Delete this file from the library?')) return;
          try { await api('DELETE', '/admin/api/library/' + f.id); row.remove(); } catch (err) { status.err(err.message); }
        });
        rows.append(row);
      }
      return nextOf(d, offset);
    }, 'no files here.');

    form.addEventListener('submit', async (e) => {
      e.preventDefault();
      submit.disabled = true;
      status.clear();
      bar.hidden = false;
      bar.value = 0;
      try {
        const b = await upload(file.files[0], (f) => { bar.value = f; });
        const target = folder.value.trim().replace(/^\/+|\/+$/g, '');
        await api('POST', '/admin/api/library', { folder: target, name: name.value.trim(), blob_hash: b.hash });
        status.ok('file added.');
        file.value = '';
        name.value = '';
        go(target);
      } catch (err) {
        status.err(err.status === 409 ? 'a file with that name already exists in this folder.' : err.message);
      }
      bar.hidden = true;
      submit.disabled = false;
    });

    go('');
    return cols(
      card('upload', form),
      card('browser', h('div', { class: 'crumbs' }, up, crumb), scroller(h('div', {}, foldersHost, filesHost))),
    );
  }

  // ---------- system ----------

  function systemTab() {
    const status = msg();
    const btn = h('button', { type: 'button' }, 'remove unused uploads');
    btn.addEventListener('click', async () => {
      btn.disabled = true;
      status.clear();
      try {
        const r = await api('POST', '/admin/api/prune');
        status.ok(`removed ${r.removed} unused file(s) older than one hour.`);
      } catch (err) {
        status.err(err.message);
      }
      btn.disabled = false;
    });

    const themeButtons = THEMES.map((t) => {
      const b = h('button', { type: 'button' }, t);
      b.addEventListener('click', () => applyTheme(t));
      return b;
    });

    return cols(
      card('maintenance',
        h('p', { class: 'hint' }, 'Uploads not used by a video, library file or avatar are deleted once they are an hour old.'),
        btn, status.el),
      card('interface',
        h('p', { class: 'hint' }, 'Colour theme (saved in this browser):'),
        h('div', { class: 'row' }, ...themeButtons),
        h('dl', { class: 'keys' },
          h('dt', {}, '1-5'), h('dd', {}, 'switch tab'),
          h('dt', {}, '← →'), h('dd', {}, 'move along the tab bar'),
          h('dt', {}, 't'), h('dd', {}, 'next colour theme'))),
    );
  }

  // ---------- tabs ----------

  const TABS = [
    ['profile', profileTab],
    ['posts', postsTab],
    ['videos', videosTab],
    ['library', libraryTab],
    ['system', systemTab],
  ];

  function mountTabs() {
    const buttons = [];
    const panels = [];
    TABS.forEach(([id, build], i) => {
      const btn = h('button', {
        type: 'button', class: 'tab', role: 'tab', id: 'tab-' + id,
        'aria-controls': 'panel-' + id, 'aria-selected': 'false', tabindex: '-1',
      }, h('kbd', {}, String(i + 1)), id);
      const panel = h('div', { role: 'tabpanel', id: 'panel-' + id, 'aria-labelledby': 'tab-' + id, hidden: true }, build());
      btn.addEventListener('click', () => select(id));
      buttons.push(btn);
      panels.push(panel);
    });
    tabsEl.replaceChildren(...buttons);
    app.replaceChildren(...panels);
    tabsEl.hidden = false;

    function select(id) {
      const idx = TABS.findIndex((t) => t[0] === id);
      if (idx < 0) return;
      buttons.forEach((b, i) => {
        b.setAttribute('aria-selected', String(i === idx));
        b.tabIndex = i === idx ? 0 : -1;
        panels[i].hidden = i !== idx;
      });
      history.replaceState(null, '', '#/' + id);
      app.scrollTop = 0;
    }

    tabsEl.onkeydown = (e) => {
      const cur = buttons.findIndex((b) => b.getAttribute('aria-selected') === 'true');
      let next = -1;
      if (e.key === 'ArrowRight') next = (cur + 1) % buttons.length;
      else if (e.key === 'ArrowLeft') next = (cur - 1 + buttons.length) % buttons.length;
      else if (e.key === 'Home') next = 0;
      else if (e.key === 'End') next = buttons.length - 1;
      if (next < 0) return;
      e.preventDefault();
      select(TABS[next][0]);
      buttons[next].focus();
    };

    const m = /^#\/(\w+)/.exec(location.hash);
    select(m && TABS.some((t) => t[0] === m[1]) ? m[1] : TABS[0][0]);
    return select;
  }

  document.addEventListener('keydown', (e) => {
    if (!selectTab || e.ctrlKey || e.metaKey || e.altKey) return;
    const t = e.target;
    if (t instanceof HTMLElement && (t.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(t.tagName))) return;
    const n = Number(e.key);
    if (Number.isInteger(n) && n >= 1 && n <= TABS.length) {
      selectTab(TABS[n - 1][0]);
      e.preventDefault();
    } else if (e.key === 't') {
      cycleTheme();
    }
  });

  // ---------- sign-in ----------

  function showLogin(errText) {
    selectTab = null;
    tabsEl.hidden = true;
    clear(topActions);
    setNodeName('');
    statusLeft.textContent = 'signed out';
    const input = h('input', { type: 'password', autocomplete: 'off', required: true, placeholder: 'paste the contents of admin.token' });
    const status = msg();
    if (errText) status.err(errText);
    const form = h('form', { class: 'card login' }, h('h2', {}, 'auth'),
      h('p', { class: 'hint' }, 'The token is in the node data directory (admin.token). Opening the link printed at node start-up signs you in automatically.'),
      input, h('button', { type: 'submit' }, 'sign in'), status.el);
    form.addEventListener('submit', (e) => {
      e.preventDefault();
      token = input.value.trim();
      sessionStorage.setItem(KEY, token);
      start();
    });
    app.replaceChildren(form);
    input.focus();
  }

  async function start() {
    if (!/^[0-9a-f]{64}$/.test(token)) {
      token = '';
      sessionStorage.removeItem(KEY);
      showLogin('');
      return;
    }
    try {
      await api('GET', '/admin/api/profile');
    } catch (e) {
      if (e.status === 401) {
        token = '';
        sessionStorage.removeItem(KEY);
        showLogin('that token was not accepted.');
      } else {
        app.replaceChildren(h('p', { class: 'msg err' }, 'cannot reach the node: ' + e.message));
      }
      return;
    }
    const themeBtn = h('button', { type: 'button' }, 'theme');
    themeBtn.addEventListener('click', cycleTheme);
    const out = h('button', { type: 'button' }, 'sign out');
    out.addEventListener('click', () => {
      sessionStorage.removeItem(KEY);
      token = '';
      showLogin('');
    });
    topActions.replaceChildren(themeBtn, out);
    statusLeft.textContent = 'token ok · ' + location.host;
    selectTab = mountTabs();
  }

  applyTheme(readTheme());
  start();
})();
