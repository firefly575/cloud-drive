package main

import (
	"html"
	"strings"
)

// connectPageHTML is shown inside the launcher window when the target server is unreachable
// (or when the user opens local settings from the tray). It is a fully local settings page:
// 服务器地址、Tailscale 地址、公网地址都保存在本机，不需要服务器连接即可打开和修改。
func connectPageHTML(reason, tailscaleURL, publicURL string) string {
	page := strings.ReplaceAll(connectPageTemplate, "{{REASON}}", html.EscapeString(reason))
	page = strings.ReplaceAll(page, "{{TAILSCALE}}", html.EscapeString(tailscaleURL))
	page = strings.ReplaceAll(page, "{{PUBLIC}}", html.EscapeString(publicURL))
	return page
}

const connectPageTemplate = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>firefly网盘 · 设置</title>
<style>
  :root {
    color-scheme: dark;
    --bg: #000000; --panel: #121214; --field: #1a1b1e; --field-border: #33363c;
    --text: #f2f2f2; --muted: #8e8e93; --accent: #3fc5ff; --accent-2: #57c6fc;
    --accent-ink: #04222e; --soft: #8cd8ff; --hover: #25272b; --selected-bg: #0e2f3f;
    --placeholder: #6e7075; --error: #ff9aa2; --ok: #8de6c1; --link: #57c6fc;
  }
  @media (prefers-color-scheme: light) {
    :root {
      color-scheme: light;
      --bg: #ffffff; --panel: #f3f5f8; --field: #ffffff; --field-border: #cbd3dc;
      --text: #17181a; --muted: #737980; --accent: #0078d4; --accent-2: #1e9be8;
      --accent-ink: #ffffff; --soft: #0067b8; --hover: #e8ecf1; --selected-bg: #e3f2fd;
      --placeholder: #9aa0a6; --error: #d13438; --ok: #107c10; --link: #0067b8;
    }
  }
  * { box-sizing: border-box; }
  html, body { min-height: 100%; margin: 0; }
  body {
    background: var(--bg); color: var(--text);
    font-family: "Segoe UI", "Microsoft YaHei", system-ui, sans-serif;
    display: flex; align-items: flex-start; justify-content: center; padding: 36px 20px 28px;
  }
  .wrap { width: 100%; max-width: 600px; }
  .brand { display: flex; align-items: baseline; gap: 8px; margin-bottom: 6px; }
  .brand b { font-size: 24px; letter-spacing: 0.01em; color: var(--accent); }
  .brand span { color: var(--muted); font-size: 13px; }
  .sub { color: var(--muted); font-size: 13px; line-height: 1.6; margin: 0 0 14px; }
  .reason { margin: 0 0 12px; font-size: 12.5px; line-height: 1.55; color: var(--error); }
  .reason:empty { display: none; }
  .card {
    background: var(--panel); border: none; border-radius: 12px;
    padding: 16px 16px 16px; margin-bottom: 12px;
  }
  .card h2 { margin: 0 0 4px; font-size: 16px; color: var(--text); font-weight: 700; }
  .hint { margin: 0 0 10px; font-size: 12.5px; line-height: 1.5; color: var(--muted); }
  .row { display: flex; gap: 8px; }
  input {
    flex: 1; min-width: 0; height: 40px; border-radius: 8px; border: 1px solid var(--field-border);
    background: var(--field); color: var(--text); padding: 0 12px; font-size: 13px; outline: none;
    font-family: ui-monospace, Consolas, "Courier New", monospace;
  }
  input::placeholder { color: var(--placeholder); }
  input:focus { border-color: var(--accent); }
  button {
    height: 40px; border-radius: 8px; border: none; padding: 0 14px;
    font-size: 13.5px; font-weight: 700; cursor: pointer; white-space: nowrap; font-family: inherit;
  }
  button:disabled { opacity: 0.45; cursor: default; }
  button.primary { background: var(--accent); color: var(--accent-ink); }
  button.primary:hover:not(:disabled) { background: var(--accent-2); }
  button.soft { background: var(--field); border: 1px solid var(--field-border); color: var(--soft); }
  button.soft:hover:not(:disabled) { background: var(--hover); }
  button.full { width: 100%; }
  .actions { display: flex; gap: 8px; margin-top: 10px; flex-wrap: wrap; }
  .msg { margin: 10px 0 0; font-size: 12.5px; line-height: 1.55; color: var(--muted); min-height: 18px; }
  .msg:empty { display: none; }
  .msg.err { color: var(--error); }
  .msg.ok { color: var(--ok); }
  .list { display: flex; flex-direction: column; gap: 8px; margin-top: 10px; }
  .srv {
    display: flex; flex-direction: column; align-items: flex-start; gap: 2px; width: 100%;
    height: auto; padding: 10px 12px; background: var(--field);
    border: 1px solid var(--field-border); border-radius: 8px; color: var(--text); text-align: left;
  }
  .srv:hover { background: var(--hover); }
  .srv.active { background: var(--selected-bg); border-color: var(--accent); }
  .srv .name { font-weight: 700; font-size: 13px; }
  .srv .url { color: var(--link); font-size: 12px; font-family: ui-monospace, Consolas, "Courier New", monospace; word-break: break-all; }
  .empty { color: var(--muted); font-size: 12.5px; line-height: 1.55; padding: 2px 0; }
</style>
</head>
<body>
<div class="wrap">
  <div class="brand"><b>firefly 网盘</b><span>设置</span></div>
  <p class="sub">选择一种方式连接你的服务器；没有连接服务器时也可以在这里修改设置。</p>
  <p class="reason" id="reason">{{REASON}}</p>

  <div class="card">
    <h2>Tailscale</h2>
    <p class="hint">填写电脑的 Tailscale 地址，填入后会记住</p>
    <div class="row">
      <input id="tailscale" type="text" inputmode="url" spellcheck="false" autocomplete="off" placeholder="例如 100.x.x.x:8080" value="{{TAILSCALE}}">
      <button class="primary" id="connectTailscale" type="button">连接</button>
    </div>
  </div>

  <div class="card">
    <h2>内网搜索</h2>
    <p class="hint">搜索同一 Wi-Fi 下的服务器，点击下面地址可选择</p>
    <button class="soft full" id="search" type="button">搜索局域网服务器</button>
    <div class="list" id="list"><div class="empty">还没有搜索</div></div>
    <div class="actions">
      <button class="primary full" id="connectLan" type="button" disabled>连接所选服务器</button>
    </div>
  </div>

  <div class="card">
    <h2>公网 / 自定义</h2>
    <p class="hint">填写公网 IP 或域名，地址后面要带端口 8080</p>
    <div class="row">
      <input id="public" type="text" inputmode="url" spellcheck="false" autocomplete="off" placeholder="例如 203.0.113.5:8080 或 nas.example.com:8080" value="{{PUBLIC}}">
      <button class="primary" id="connectPublic" type="button">连接</button>
    </div>
    <div class="actions">
      <button class="soft" id="savePublic" type="button">保存公网地址</button>
      <button class="soft" id="back" type="button">打开网盘</button>
    </div>
    <p class="msg" id="pubMsg"></p>
  </div>
</div>
<script>
(function () {
  var wv = window.chrome && window.chrome.webview;
  var tsInput = document.getElementById('tailscale');
  var pubInput = document.getElementById('public');
  var reasonEl = document.getElementById('reason');
  var pubMsg = document.getElementById('pubMsg');
  var list = document.getElementById('list');
  var searchBtn = document.getElementById('search');
  var connectTsBtn = document.getElementById('connectTailscale');
  var connectLanBtn = document.getElementById('connectLan');
  var connectPubBtn = document.getElementById('connectPublic');
  var savePubBtn = document.getElementById('savePublic');
  var backBtn = document.getElementById('back');
  var selectedLanUrl = '';
  var busy = false;

  function post(m) { if (wv) wv.postMessage(m); }
  function setReason(text) { reasonEl.textContent = text || ''; }
  function setPubMsg(text, cls) { pubMsg.textContent = text || ''; pubMsg.className = 'msg' + (cls ? ' ' + cls : ''); }
  function setBusy(v) {
    busy = v;
    connectTsBtn.disabled = v;
    connectPubBtn.disabled = v;
    connectLanBtn.disabled = v || !selectedLanUrl;
    searchBtn.disabled = v;
    savePubBtn.disabled = v;
  }

  function renderServers(servers) {
    list.innerHTML = '';
    if (!servers.length) {
      selectedLanUrl = '';
      connectLanBtn.disabled = true;
      var e = document.createElement('div');
      e.className = 'empty';
      e.textContent = '没有发现服务器：请确认与服务器连接同一 Wi-Fi / 路由器，且服务器正在运行、防火墙已放行 UDP 8097。';
      list.appendChild(e);
      return;
    }
    var found = false;
    servers.forEach(function (s) { if (s && s.url === selectedLanUrl) found = true; });
    if (!found) selectedLanUrl = servers[0].url || '';
    servers.forEach(function (s) {
      var b = document.createElement('button');
      b.className = 'srv' + (s.url === selectedLanUrl ? ' active' : '');
      b.type = 'button';
      var n = document.createElement('span'); n.className = 'name'; n.textContent = s.name || 'Firefly 服务器';
      var u = document.createElement('span'); u.className = 'url'; u.textContent = s.url || '';
      b.appendChild(n); b.appendChild(u);
      b.addEventListener('click', function () {
        selectedLanUrl = s.url || '';
        Array.prototype.forEach.call(list.querySelectorAll('.srv'), function (el) { el.classList.remove('active'); });
        b.classList.add('active');
        connectLanBtn.disabled = busy || !selectedLanUrl;
      });
      list.appendChild(b);
    });
    connectLanBtn.disabled = busy || !selectedLanUrl;
  }

  window.addEventListener('firefly:discover', function (e) {
    setBusy(false);
    var servers = Array.isArray(e.detail) ? e.detail : [];
    renderServers(servers);
  });

  window.addEventListener('firefly:connect-result', function (e) {
    setBusy(false);
    setReason(e && e.detail && e.detail.error ? e.detail.error : '');
  });

  window.addEventListener('firefly:public-result', function (e) {
    savePubBtn.disabled = false;
    var d = (e && e.detail) || {};
    if (d.ok) {
      pubInput.value = d.url || '';
      setPubMsg(d.url ? ('已保存到本机：' + d.url) : '已清除公网地址', 'ok');
    } else {
      setPubMsg(d.error || '保存失败', 'err');
    }
  });

  function search() {
    if (busy) return;
    searchBtn.disabled = true;
    list.innerHTML = '<div class="empty">正在搜索局域网服务器…</div>';
    setReason('');
    post('discover');
    setTimeout(function () {
      if (searchBtn.disabled) {
        searchBtn.disabled = false;
      }
    }, 4500);
  }

  function saveTailscale() {
    var v = (tsInput.value || '').trim();
    if (v) post('set-tailscale-url:' + v);
  }

  function connectTarget(v, msgEl) {
    v = (v || '').trim();
    if (!v) {
      setReason('请填写服务器地址，例如 100.x.x.x:8080 或 203.0.113.5:8080');
      return;
    }
    setBusy(true);
    setReason('正在连接 ' + v + ' …');
    post('switch-server:' + v);
  }

  function connectTailscale() {
    saveTailscale();
    connectTarget(tsInput.value);
  }

  function connectLan() {
    if (!selectedLanUrl) {
      setReason('请先搜索并选择一个局域网服务器');
      return;
    }
    connectTarget(selectedLanUrl);
  }

  function connectPublic() {
    var v = (pubInput.value || '').trim();
    if (!v) {
      setReason('请填写公网地址或域名，例如 203.0.113.5:8080');
      return;
    }
    savePubBtn.disabled = true;
    post('set-public-url:' + v);
    connectTarget(v);
  }

  function savePublic() {
    savePubBtn.disabled = true;
    setPubMsg('正在保存…', '');
    post('set-public-url:' + (pubInput.value || '').trim());
  }

  searchBtn.addEventListener('click', search);
  connectTsBtn.addEventListener('click', connectTailscale);
  connectLanBtn.addEventListener('click', connectLan);
  connectPubBtn.addEventListener('click', connectPublic);
  savePubBtn.addEventListener('click', savePublic);
  backBtn.addEventListener('click', function () { post('open-netdisk'); });
  tsInput.addEventListener('blur', saveTailscale);
  tsInput.addEventListener('keydown', function (e) { if (e.key === 'Enter') connectTailscale(); });
  pubInput.addEventListener('keydown', function (e) { if (e.key === 'Enter') connectPublic(); });
})();
</script>
</body>
</html>
`
