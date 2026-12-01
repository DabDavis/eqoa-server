import { h, mount, pageHead, button, toast, card, copyButton, confirmBox, formBox, empty } from '../lib/dom.js';
import { api } from '../lib/api.js';
import { state } from '../lib/nav.js';
import { ago, when, bytes } from '../lib/fmt.js';

// The GM wiki (wiki_panel.go): opening it on its own host, and for those who
// may, its versions, an upload, a rollback, the upload keys, the upload
// permission and the pages each GM opens a day. Everything the wiki's
// manifest says is shown as text, never as markup.
export async function render(box) {
  let st;
  try {
    st = await api('api/wiki/state');
  } catch (e) {
    mount(box, pageHead('Wiki (GMs only)'), h('div', { class: 'notice danger' }, e.status === 404 ? 'This server has no GM wiki.' : e.message));
    return;
  }
  const acc = st.access || {};
  const opened = h('div', { class: 'stack' });

  async function openWiki() {
    try {
      const out = await api('api/wiki/open', {});
      window.open(out.url, '_blank', 'noopener,noreferrer');
      mount(opened, h('p', { class: 'muted small' }, 'If no tab opened: ',
        h('a', { href: out.url, target: '_blank', rel: 'noopener noreferrer' }, 'open the wiki'),
        ' (the link works once, for a minute).'));
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  const ver = (v) => h('dl', { class: 'kv' },
    h('dt', null, 'Wiki version'), h('dd', { class: 'mono' }, v.version || '?'),
    h('dt', null, 'Rules build'), h('dd', { class: 'mono' }, v.rulesBuild || '—'),
    h('dt', null, 'Data'), h('dd', { class: 'mono small' }, v.data || '—'),
    h('dt', null, 'SHA-256'), h('dd', { class: 'mono small' }, v.sha256),
    h('dt', null, 'Size'), h('dd', null, bytes(v.size) + ' zipped, ' + bytes(v.unpacked) + ' unpacked'),
    h('dt', null, 'Files'), h('dd', null, v.files + ' (' + v.pages + ' pages)'),
    h('dt', null, 'Uploaded'), h('dd', null, (v.uploadedBy || '?') + ' (' + (v.via || '') + '), ' + when(v.uploadedAt)));

  const parts = [pageHead('Wiki (GMs only)', 'A private wiki for GMs to check before players see it. It opens on its own address; never share its pages or links.')];
  if (acc.read) {
    parts.push(card('Read it', h('div', { class: 'stack' },
      h('p', null, 'Opens in a new tab, signed in as you. Signing out of the panel closes it.'),
      button('Open the wiki', { icon: 'book', class: 'primary', onclick: openWiki }), opened)));
  } else if (!acc.onlyUpload) {
    parts.push(h('div', { class: 'notice' }, 'The wiki is read by GMs and admins signed in with an authenticator code: sign out and in again with your code (Security, to enrol one).'));
  }
  parts.push(card('Current version', st.current ? ver(st.current) : empty('No version is installed yet.')));

  if (acc.upload) {
    const versions = h('div');
    const rows = (st.versions || []).map((v) => h('tr', null,
      h('td', { class: 'mono' }, v.version),
      h('td', { class: 'mono small', title: v.sha256 }, v.sha256.slice(0, 16) + '…'),
      h('td', null, bytes(v.size)), h('td', null, String(v.files)),
      h('td', null, v.uploadedBy + ' · ' + ago(v.uploadedAt)),
      h('td', null, st.current && st.current.sha256 === v.sha256 ? h('span', { class: 'badge ok' }, 'current')
        : button('Roll back to this', { class: 'small', onclick: async () => {
          if (!(await confirmBox({ title: 'Roll back to ' + v.version + '?', message: 'Every GM sees this version at their next page.', confirmLabel: 'Roll back' }))) return;
          try { await api('api/wiki/rollback', { sha256: v.sha256 }); toast('Rolled back', 'ok'); render(box); } catch (e) { toast(e.message, 'error'); }
        } }))));
    mount(versions, rows.length ? h('div', { class: 'table-scroll' }, h('table', { class: 'plain' },
      h('thead', null, h('tr', null, ...['Version', 'SHA-256', 'Size', 'Files', 'Uploaded', ''].map((t) => h('th', null, t)))),
      h('tbody', null, ...rows))) : empty('No versions kept yet.'));
    parts.push(card('Kept versions (at least ' + st.keep + ')', versions));

    const file = h('input', { type: 'file', accept: '.zip,application/zip' });
    const expect = h('input', { placeholder: 'optional: the SHA-256 you expect', autocomplete: 'off', class: 'mono' });
    const msg = h('p', { class: 'muted small' });
    parts.push(card('Upload a new version', h('div', { class: 'stack' },
      h('p', null, 'A zip with index.html and manifest.json at its top. It is checked in full before it replaces the current version; a refused or stopped upload changes nothing.'),
      h('label', null, 'Zip', file), h('label', null, 'Expected SHA-256', expect), msg,
      button('Upload', { icon: 'plus', class: 'primary', onclick: async () => {
        const f = file.files[0];
        if (!f) { toast('Choose the zip first', 'warn'); return; }
        msg.textContent = 'Working out its SHA-256…';
        const sum = Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256', await f.arrayBuffer())))
          .map((b) => b.toString(16).padStart(2, '0')).join('');
        const want = expect.value.trim().toLowerCase();
        if (want && want !== sum) { msg.textContent = 'This file\'s SHA-256 is ' + sum + ', not the one expected: not sent.'; return; }
        msg.textContent = 'Uploading ' + bytes(f.size) + ' (sha256 ' + sum + ')…';
        try {
          const res = await fetch('api/wiki/upload', { method: 'POST', credentials: 'same-origin', body: f,
            headers: { 'Content-Type': 'application/zip', 'X-CSRF-Token': state.session.csrf, 'X-Wiki-SHA256': sum } });
          const out = await res.json().catch(() => ({}));
          if (!res.ok) { msg.textContent = out.error || res.statusText; return; }
          toast('Installed ' + out.installed.version, 'ok');
          render(box);
        } catch (e) {
          msg.textContent = 'The upload stopped: ' + e.message;
        }
      } }))));
  }

  if (acc.admin) {
    const keys = h('div');
    const ups = h('div');
    const pages = h('div');
    parts.push(card('Upload keys', h('div', { class: 'stack' },
      h('p', { class: 'muted small' }, 'A key uploads a new version and does nothing else: it cannot read the wiki, roll back, or use anything of the panel. It is shown once; keep it out of chats, boards and Git.'),
      keys), button('New key', { icon: 'plus', class: 'small primary', onclick: async () => {
      const v = await formBox({ title: 'New upload key', fields: [
        { name: 'name', label: 'Name (who or what it is for)' },
        { name: 'days', label: 'Days until it expires (1 to 90)', type: 'number', value: 30 }], submitLabel: 'Make' });
      if (!v) return;
      try {
        const out = await api('api/wiki/keys', { action: 'create', name: v.name, days: v.days });
        const cmd = `curl -fS --data-binary @wiki.zip -H 'Content-Type: application/zip' -H "${out.header}: $KEY" -H "X-Wiki-SHA256: $(sha256sum wiki.zip | cut -d' ' -f1)" ${out.url}`;
        mount(keys, h('div', { class: 'stack' },
          h('div', { class: 'notice warn' }, 'Copy the key now: it is not shown again.'),
          h('div', { class: 'secret-box' }, h('code', null, out.key), copyButton(out.key)),
          h('p', { class: 'muted small' }, 'Upload with it (KEY set to the key):'),
          h('div', { class: 'secret-box' }, h('pre', { class: 'json grow' }, cmd), copyButton(cmd)),
          button('Done', { class: 'small', onclick: loadKeys })));
      } catch (e) { toast(e.message, 'error'); }
    } })));
    parts.push(card('Who may upload', h('div', { class: 'stack' },
      h('p', { class: 'muted small' }, 'Admins signed in with an authenticator code may always upload and roll back. This permission gives an account those two and nothing else; it reads the wiki only if it is a GM.'),
      ups), button('Give or take', { icon: 'user', class: 'small', onclick: async () => {
      const v = await formBox({ title: 'Wiki upload permission', fields: [
        { name: 'account', label: 'Account name' },
        { name: 'on', label: 'Give it (untick to take it away)', type: 'checkbox', value: true }], submitLabel: 'Save' });
      if (!v) return;
      try { await api('api/wiki/uploaders', { account: v.account, on: v.on }); toast('Saved', 'ok'); loadUps(); } catch (e) { toast(e.message, 'error'); }
    } })));
    const me = state.session.user.username;
    const readers = st.closedReaders || [];
    parts.push(card('Who reads it', h('div', { class: 'stack' },
      h('p', null, st.openToGMs ? 'Every GM signed in with an authenticator code reads the wiki.'
        : 'Closed: only its test readers read it (' + (readers.length ? readers.join(', ') : 'none') + '). A new install starts so, to be checked before the GMs see it.'),
      st.openToGMs ? null : button(readers.includes(me) ? 'Stop reading it while closed' : 'Let me read it while closed', { class: 'small', onclick: async () => {
        const next = readers.includes(me) ? readers.filter((n) => n !== me) : [...readers, me];
        try { await api('api/wiki/readers', { closedReaders: next }); render(box); } catch (e) { toast(e.message, 'error'); }
      } }),
      button(st.openToGMs ? 'Close it to all but its test readers' : 'Open it to every GM', { class: 'small' + (st.openToGMs ? ' danger' : ' primary'), onclick: async () => {
        try { await api('api/wiki/readers', { openToGMs: !st.openToGMs }); render(box); } catch (e) { toast(e.message, 'error'); }
      } }))));
    parts.push(card('Pages opened per GM per day', pages));

    async function loadKeys() {
      try {
        const out = await api('api/wiki/keys');
        mount(keys, out.keys.length ? h('div', { class: 'table-scroll' }, h('table', { class: 'plain' },
          h('thead', null, h('tr', null, ...['Name', 'Made', 'Expires', 'Last used', ''].map((t) => h('th', null, t)))),
          h('tbody', null, ...out.keys.map((k) => h('tr', null,
            h('td', null, k.name, h('div', { class: 'faint small mono' }, k.prefix + '…')),
            h('td', null, k.createdBy + ' · ' + ago(k.created)),
            h('td', null, k.revoked ? h('span', { class: 'badge danger' }, 'cancelled by ' + k.revokedBy) : when(k.expires)),
            h('td', null, k.lastUsed ? ago(k.lastUsed) + ' from ' + k.lastIP : 'never'),
            h('td', null, k.revoked ? null : button('Cancel', { class: 'small danger', onclick: async () => {
              if (!(await confirmBox({ title: 'Cancel ' + k.name + '?', message: 'It stops working at once.', confirmLabel: 'Cancel the key', danger: true }))) return;
              try { await api('api/wiki/keys', { action: 'revoke', id: k.id }); loadKeys(); } catch (e) { toast(e.message, 'error'); }
            } }))))))) : empty('No upload keys.'));
      } catch (e) { mount(keys, h('p', { class: 'err' }, e.message)); }
    }
    async function loadUps() {
      try {
        const out = await api('api/wiki/uploaders');
        mount(ups, out.uploaders.length ? h('ul', null, ...out.uploaders.map((u) =>
          h('li', null, u.username + ' (#' + u.accountid + ', level ' + u.level + '), given by ' + u.grantedBy + ' ' + ago(u.grantedAt)))) : empty('Nobody but the admins.'));
      } catch (e) { mount(ups, h('p', { class: 'err' }, e.message)); }
    }
    async function loadPages() {
      try {
        const out = await api('api/wiki/pages?days=30');
        mount(pages, out.days.length ? h('div', { class: 'table-scroll' }, h('table', { class: 'plain' },
          h('thead', null, h('tr', null, h('th', null, 'Day (UTC)'), h('th', null, 'Pages opened'))),
          h('tbody', null, ...out.days.map((d) => h('tr', null, h('td', null, d.day),
            h('td', null, d.counts.map((c) => c.who + ': ' + c.pages).join(', '))))))) : empty('No pages opened in the last 30 days.'));
      } catch (e) { mount(pages, h('p', { class: 'err' }, e.message)); }
    }
    loadKeys(); loadUps(); loadPages();
  }
  mount(box, ...parts);
}
