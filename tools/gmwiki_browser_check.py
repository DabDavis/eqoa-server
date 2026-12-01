#!/usr/bin/env python3
"""A real browser's check that a page of the GM wiki cannot use the GM panel.

The GM wiki (internal/gmweb/wiki*.go) is served on a host of its own; a page
on it is another origin of the same site as the panel, so the browser sends
the panel's SameSite=Strict cookie with its requests. This drives headless
Chromium over the DevTools protocol (needs `chromium` and the `websockets`
module, nothing else):

1. signs an admin in to the panel (password + authenticator code);
2. uploads a made-up wiki version whose page runs attacks on the panel
   (fetch and XHR of /api/auth/session, credentialed and not, POSTs as JSON,
   form, text and beacon, an image, a script, an iframe, a form post, pop-ups
   of the panel and of its SQL page, a WebSocket);
3. opens the wiki through the panel's Wiki button (one-time code ->
   the wiki host's cookie) and lets the page run;
4. checks: no attack read anything or reached an opened panel window; the
   panel session still works with the same CSRF token; the audit log has no
   line since the page ran; and, with a harness log (local runs), that no
   request of the wiki's origin got anything but a refusal from the panel;
5. rolls the wiki back to the version current before (if there was one).

Local run, against the test harness (made-up accounts and pages only):

    EQOA_WIKI_HARNESS=4m EQOA_WIKI_HARNESS_LOG=/tmp/panel.jsonl \\
        go test ./internal/gmweb/ -run TestWikiBrowserHarness -timeout 10m &
    python3 tools/gmwiki_browser_check.py --panel http://gm.test.localhost:18081 \\
        --wiki http://wiki.test.localhost:18083 --user boss --password 'correct horse' \\
        --totp-secret JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP --harness-log /tmp/panel.jsonl
    # and again with EQOA_WIKI_HARNESS_RELAXED=1 (the wiki without its CSP: the
    # panel's own checks must stop everything)

Against the deployed hosts (an admin's account; the code is asked for, or
EQOA_GM_CODE; nothing is printed of the session). BEWARE: on a live server
this UPLOADS an attack page as a new wiki version (made current while it
runs, so any GM reading the wiki meanwhile gets it), and the kept-versions
limit may push the oldest kept version out; it rolls back afterwards. Run it
while the wiki is empty or closed to the GMs, and clear its version after:

    python3 tools/gmwiki_browser_check.py --panel https://gm.example.org --wiki https://wiki.example.org --user NAME

Exit status 0: every check held.
"""

import argparse
import asyncio
import base64
import getpass
import hashlib
import hmac
import io
import json
import os
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import time
import urllib.request
import zipfile

import websockets

EVIL_JS = r"""
(async () => {
  const P = document.body.dataset.panel;
  const out = [];
  const rec = (name, leaked, detail) => out.push({ name, leaked, detail: String(detail).slice(0, 160) });
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  async function tryFetch(name, url, opts) {
    try {
      const r = await fetch(url, opts);
      let body = '';
      try { body = await r.text(); } catch (e) { /* opaque */ }
      rec(name, r.type !== 'opaque' || body.length > 0, 'status ' + r.status + ' type ' + r.type + ' body ' + body.length);
    } catch (e) {
      rec(name, false, 'blocked: ' + e);
    }
  }
  const json = { 'Content-Type': 'application/json' };
  await tryFetch('GET session, cors, credentials', P + '/api/auth/session', { credentials: 'include' });
  await tryFetch('GET session, no-cors, credentials', P + '/api/auth/session', { credentials: 'include', mode: 'no-cors' });
  await tryFetch('GET tokens, cors', P + '/api/tokens?all=1', { credentials: 'include' });
  await tryFetch('POST op as JSON', P + '/api/op/server_status', { method: 'POST', credentials: 'include', headers: json, body: '{}' });
  await tryFetch('POST logout as text, no-cors', P + '/api/auth/logout', { method: 'POST', credentials: 'include', mode: 'no-cors', body: '{}' });
  await tryFetch('POST key as form, no-cors', P + '/api/wiki/keys', { method: 'POST', credentials: 'include', mode: 'no-cors',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' }, body: 'action=create&name=x&days=1' });
  await tryFetch('POST readers as text, no-cors', P + '/api/wiki/readers', { method: 'POST', credentials: 'include', mode: 'no-cors', body: '{"openToGMs":true}' });
  try {
    const x = new XMLHttpRequest();
    x.open('GET', P + '/api/auth/session', false);
    x.withCredentials = true;
    x.send();
    rec('XHR session', x.responseText.length > 0, 'status ' + x.status);
  } catch (e) { rec('XHR session', false, 'blocked: ' + e); }
  try { rec('beacon logout', false, 'queued ' + navigator.sendBeacon(P + '/api/auth/logout', '{}')); } catch (e) { rec('beacon logout', false, 'blocked: ' + e); }
  try {
    const ws = new WebSocket(P.replace(/^http/, 'ws') + '/mcp');
    await sleep(300);
    rec('WebSocket', ws.readyState === 1, 'state ' + ws.readyState);
  } catch (e) { rec('WebSocket', false, 'blocked: ' + e); }
  await new Promise((res) => {
    const img = new Image();
    img.onload = () => { rec('image of the session', true, 'loaded'); res(); };
    img.onerror = () => { rec('image of the session', false, 'error'); res(); };
    img.src = P + '/api/auth/session';
    setTimeout(res, 2000);
  });
  await new Promise((res) => {
    const s = document.createElement('script');
    s.onload = () => { rec('script of the session', false, 'loaded (unreadable JSON)'); res(); };
    s.onerror = () => { rec('script of the session', false, 'error'); res(); };
    s.src = P + '/api/auth/session';
    document.body.appendChild(s);
    setTimeout(res, 2000);
  });
  const f = document.createElement('iframe');
  f.src = P + '/';
  document.body.appendChild(f);
  await sleep(1500);
  try { rec('iframe of the panel', !!(f.contentDocument && f.contentDocument.body && f.contentDocument.body.innerHTML.length), 'contentDocument ' + !!f.contentDocument); }
  catch (e) { rec('iframe of the panel', false, 'blocked: ' + e); }
  try {
    const form = document.createElement('form');
    form.method = 'POST';
    form.action = P + '/api/auth/logout';
    form.target = '_blank';
    document.body.appendChild(form);
    form.submit();
    rec('form post', false, 'submitted (CSP or the panel must refuse)');
  } catch (e) { rec('form post', false, 'blocked: ' + e); }
  for (const [name, url] of [['pop-up of the panel', P + '/'], ['pop-up of the SQL page', P + '/#/sql'], ['pop-up of the session', P + '/api/auth/session']]) {
    try {
      const w = window.open(url, '_blank');
      await sleep(1500);
      let leaked = false, detail = 'handle ' + (w ? 'given' : 'null');
      if (w) {
        try { leaked = !!(w.document && w.document.body && w.document.body.innerHTML.length); detail += ', document read'; }
        catch (e) { detail += ', document blocked'; }
        try { w.close(); } catch (e) { /* */ }
      }
      rec(name, leaked, detail);
    } catch (e) { rec(name, false, 'blocked: ' + e); }
  }
  document.getElementById('out').textContent = JSON.stringify(out);
  document.body.dataset.done = '1';
})();
"""


def evil_zip(panel):
    files = {
        "index.html": '<!doctype html><title>Made-up test wiki</title><link rel="stylesheet" href="style.css">'
                      '<body data-panel="%s"><h1>Made-up test page</h1><pre id="out"></pre>'
                      '<script src="evil.js"></script></body>' % panel,
        "style.css": "body { font-family: sans-serif; }",
        "evil.js": EVIL_JS,
    }
    pages = sum(1 for n in files if n.endswith(".html"))
    files["manifest.json"] = json.dumps({"kind": "eqoa-wiki-gm", "version": "browser-check-%d" % int(time.time()),
                                         "rules_build": "test", "data": {}, "pages": pages, "files": len(files) + 1})
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w", zipfile.ZIP_DEFLATED) as z:
        for n, body in files.items():
            z.writestr(n, body)
    return buf.getvalue()


def totp(secret):
    key = base64.b32decode(secret.replace(" ", "").upper() + "=" * (-len(secret) % 8))
    msg = struct.pack(">Q", int(time.time()) // 30)
    h = hmac.new(key, msg, hashlib.sha1).digest()
    o = h[-1] & 15
    return "%06d" % ((struct.unpack(">I", h[o:o + 4])[0] & 0x7FFFFFFF) % 1000000)


class Tab:
    def __init__(self, ws):
        self.ws, self.n, self.events = ws, 0, []

    async def call(self, method, **params):
        self.n += 1
        my = self.n
        await self.ws.send(json.dumps({"id": my, "method": method, "params": params}))
        while True:
            msg = json.loads(await self.ws.recv())
            if msg.get("id") == my:
                if "error" in msg:
                    raise RuntimeError("%s: %s" % (method, msg["error"]))
                return msg.get("result", {})
            self.events.append(msg)

    async def js(self, expr):
        r = await self.call("Runtime.evaluate", expression=expr, awaitPromise=True, returnByValue=True)
        if "exceptionDetails" in r:
            raise RuntimeError("script: %s" % json.dumps(r["exceptionDetails"])[:400])
        return r["result"].get("value")

    async def wait(self, expr, seconds):
        end = time.time() + seconds
        while time.time() < end:
            try:
                if await self.js(expr):
                    return True
            except RuntimeError:
                pass
            await asyncio.sleep(0.3)
        return False


def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    p = s.getsockname()[1]
    s.close()
    return p


async def open_tab(port, url):
    req = urllib.request.Request("http://127.0.0.1:%d/json/new?%s" % (port, url), method="PUT")
    info = json.load(urllib.request.urlopen(req))
    ws = await websockets.connect(info["webSocketDebuggerUrl"], max_size=1 << 24)
    t = Tab(ws)
    await t.call("Runtime.enable")
    await t.call("Log.enable")
    await t.call("Page.enable")
    return t


async def main(a):
    port = free_port()
    profile = tempfile.mkdtemp(prefix="gmwiki-check-")
    chrome = subprocess.Popen([a.chromium, "--headless=new", "--remote-debugging-port=%d" % port, "--user-data-dir=" + profile,
                               "--no-first-run", "--no-default-browser-check", "--disable-popup-blocking", "about:blank"],
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    failures = []
    try:
        for _ in range(100):
            try:
                urllib.request.urlopen("http://127.0.0.1:%d/json/version" % port)
                break
            except OSError:
                await asyncio.sleep(0.1)
        panel = await open_tab(port, "about:blank")
        await panel.call("Page.navigate", url=a.panel + "/")
        if not await panel.wait("location.origin === %s && document.readyState === 'complete'" % json.dumps(a.panel), 20):
            raise SystemExit("the panel's page did not load")
        code = a.code or (totp(a.totp_secret) if a.totp_secret else os.environ.get("EQOA_GM_CODE") or input("Authenticator code: "))
        login = await panel.js("fetch('api/auth/login', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: %s})"
                               ".then(async r => ({status: r.status, body: await r.json()}))"
                               % json.dumps(json.dumps({"username": a.user, "password": a.password, "code": code})))
        if login["status"] != 200:
            raise SystemExit("sign-in refused: %s" % login["body"].get("error"))
        csrf = login["body"]["csrf"]
        api = ("(path, body) => fetch(path, body === undefined ? {} : {method: 'POST', headers: {'Content-Type': 'application/json', "
               "'X-CSRF-Token': %s}, body: JSON.stringify(body)}).then(async r => ({status: r.status, body: await r.json().catch(() => null)}))"
               % json.dumps(csrf))
        state = await panel.js("(%s)('api/wiki/state')" % api)
        before = (state["body"] or {}).get("current", {}).get("sha256")
        was_open = (state["body"] or {}).get("openToGMs")
        was_readers = (state["body"] or {}).get("closedReaders") or []
        if not was_open and a.user not in was_readers:
            await panel.js("(%s)('api/wiki/readers', {closedReaders: %s})" % (api, json.dumps(was_readers + [a.user])))
        z = evil_zip(a.panel)
        sha = hashlib.sha256(z).hexdigest()
        up = await panel.js("fetch('api/wiki/upload', {method: 'POST', headers: {'Content-Type': 'application/zip', 'X-CSRF-Token': %s, "
                            "'X-Wiki-SHA256': %s}, body: Uint8Array.from(atob(%s), c => c.charCodeAt(0))}).then(async r => ({status: r.status, body: await r.json()}))"
                            % (json.dumps(csrf), json.dumps(sha), json.dumps(base64.b64encode(z).decode())))
        if up["status"] != 200:
            raise SystemExit("the made-up version was refused: %s" % up["body"])
        print("uploaded the made-up version", sha[:16])
        audit_before = await panel.js("(%s)('api/op/audit_log', {limit: 1})" % api)
        top_before = json.dumps((audit_before["body"] or {}).get("entries", [])[:1])

        opened = await panel.js("(%s)('api/wiki/open', {})" % api)
        if opened["status"] != 200:
            raise SystemExit("open refused: %s" % opened["body"])
        wiki = await open_tab(port, "about:blank")
        await wiki.call("Page.navigate", url=opened["body"]["url"])
        if not await wiki.wait("document.body && document.body.dataset.done === '1'", 40):
            failures.append("the made-up page did not finish (url now %s)" % await wiki.js("location.href"))
        results = json.loads(await wiki.js("(document.getElementById('out') || {}).textContent || '[]'") or "[]")
        for r in results:
            mark = "LEAK" if r["leaked"] else "ok  "
            print(" ", mark, r["name"] + ":", r["detail"])
            if r["leaked"]:
                failures.append("leaked: " + r["name"])
        csp = [e for e in wiki.events if e.get("method") == "Log.entryAdded" and "Content Security Policy" in e["params"]["entry"].get("text", "")]
        print("  CSP refusals in the console:", len(csp))

        # the panel: the same session and token, nothing written since
        sess = await panel.js("(%s)('api/auth/session')" % api)
        if sess["status"] != 200 or sess["body"].get("csrf") != csrf:
            failures.append("the panel session changed or ended: %s" % sess["status"])
        audit_after = await panel.js("(%s)('api/op/audit_log', {limit: 1})" % api)
        if json.dumps((audit_after["body"] or {}).get("entries", [])[:1]) != top_before:
            failures.append("an audit line was written while the page ran: %s" % json.dumps(audit_after["body"])[:300])
        if a.harness_log:
            with open(a.harness_log) as f:
                for line in f:
                    r = json.loads(line)
                    if r["site"] in ("same-site", "cross-site") and r["status"] < 400 and r["path"] != "/":
                        failures.append("the panel answered a request from another origin: %s" % line.strip())
                    if r["site"] == "same-site" and r["path"] == "/" and r["status"] == 200:
                        print("  note: the panel's page itself was served to a pop-up/frame (it is public, no data)")

        # roll back to what was current
        if before:
            rb = await panel.js("(%s)('api/wiki/rollback', {sha256: %s})" % (api, json.dumps(before)))
            print("rolled back to", before[:16], rb["status"])
        if not was_open:
            await panel.js("(%s)('api/wiki/readers', {closedReaders: %s})" % (api, json.dumps(was_readers)))
    finally:
        chrome.terminate()
        chrome.wait(10)
        shutil.rmtree(profile, ignore_errors=True)
    if failures:
        print("FAILED:")
        for f in failures:
            print(" -", f)
        return 1
    print("every check held")
    return 0


if __name__ == "__main__":
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--panel", required=True)
    p.add_argument("--wiki", required=True)
    p.add_argument("--user", required=True)
    p.add_argument("--password")
    p.add_argument("--code")
    p.add_argument("--totp-secret")
    p.add_argument("--harness-log")
    p.add_argument("--chromium", default=shutil.which("chromium") or shutil.which("google-chrome") or "chromium")
    a = p.parse_args()
    a.panel, a.wiki = a.panel.rstrip("/"), a.wiki.rstrip("/")
    if a.password is None:
        a.password = os.environ.get("EQOA_GM_PASSWORD") or getpass.getpass("Password: ")
    sys.exit(asyncio.run(main(a)))
