package main

import (
	"html"
	"strings"
)

// connectPageHTML is shown inside the launcher window when the target server is unreachable
// (or when the user opens local settings from the tray). It is a fully local settings page:
// 服务器地址、公网地址都保存在本机，不需要服务器连接即可打开和修改。
func connectPageHTML(reason, defaultURL, publicURL string) string {
	page := strings.ReplaceAll(connectPageTemplate, "{{REASON}}", html.EscapeString(reason))
	page = strings.ReplaceAll(page, "{{DEFAULT}}", html.EscapeString(defaultURL))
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
  :root { color-scheme: dark; }
  * { box-sizing: border-box; }
  html, body { min-height: 100%; margin: 0; }
  body {
    background: radial-gradient(900px 500px at 50% -10%, #2a1e0c 0%, #0c0a08 62%);
    color: #f4ebdb; font-family: "Segoe UI", "Microsoft YaHei", system-ui, sans-serif;
    display: flex; align-items: flex-start; justify-content: center; padding: 40px 20px 28px;
  }
  .wrap { width: 100%; max-width: 560px; }
  .brand { display: flex; align-items: baseline; gap: 8px; margin-bottom: 8px; }
  .brand b { font-size: 24px; letter-spacing: 0.02em; color: #ffb020; }
  .brand span { color: #a2967f; font-size: 13px; }
  .sub { color: #a2967f; font-size: 13px; line-height: 1.65; margin: 0 0 18px; }
  .card { background: #15110c; border: 1px solid #2a2318; border-radius: 14px; padding: 18px 16px; margin-bottom: 14px; }
  .card h2 { margin: 0 0 10px; font-size: 14px; color: #ffd58c; font-weight: 700; letter-spacing: 0.02em; }
  label { display: block; font-size: 12.5px; color: #a2967f; font-weight: 600; margin: 0 0 8px; }
  .row { display: flex; gap: 8px; }
  input {
    flex: 1; min-width: 0; height: 40px; border-radius: 10px; border: 1px solid #2f281c;
    background: #100d09; color: #f4ebdb; padding: 0 12px; font-size: 13px; outline: none;
    font-family: ui-monospace, Consolas, "Courier New", monospace;
  }
  input::placeholder { color: #6d6352; }
  input:focus { border-color: #7a5a1f; box-shadow: 0 0 0 3px rgba(255, 176, 32, 0.12); }
  button {
    height: 40px; border-radius: 10px; border: 1px solid transparent; padding: 0 14px;
    font-size: 13.5px; font-weight: 600; cursor: pointer; white-space: nowrap; font-family: inherit;
  }
  button:disabled { opacity: 0.6; cursor: default; }
  button.primary { background: #ffb020; color: #231604; }
  button.primary:hover:not(:disabled) { background: #ffc04d; }
  button.soft { background: rgba(255, 176, 32, 0.12); border-color: rgba(255, 176, 32, 0.25); color: #ffd58c; }
  button.soft:hover:not(:disabled) { background: rgba(255, 176, 32, 0.2); }
  .actions { display: flex; gap: 8px; margin-top: 12px; flex-wrap: wrap; }
  .msg { margin: 10px 0 0; font-size: 12.5px; line-height: 1.55; color: #a2967f; min-height: 18px; }
  .msg.err { color: #ff9d94; }
  .msg.ok { color: #9df3cc; }
  .hint { margin: 8px 0 0; font-size: 12px; line-height: 1.6; color: #8e8370; }
  .discover { margin-top: 14px; padding-top: 12px; border-top: 1px dashed #2a2318; }
  .discover-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px; }
  .discover-head span { font-size: 12.5px; color: #a2967f; font-weight: 600; }
  .list { display: flex; flex-direction: column; gap: 8px; }
  .srv {
    display: flex; justify-content: space-between; align-items: center; gap: 10px; width: 100%;
    height: auto; padding: 10px 12px; background: #1c1710; border: 1px solid #2a2318;
    border-radius: 10px; color: #f4ebdb; text-align: left;
  }
  .srv:hover { border-color: #7a5a1f; }
  .srv .name { font-weight: 700; font-size: 13px; margin-bottom: 2px; }
  .srv .url { color: #ffb020; font-size: 12px; font-family: ui-monospace, Consolas, "Courier New", monospace; word-break: break-all; }
  .srv .go { color: #ffb020; font-size: 12.5px; font-weight: 700; flex: none; }
  .empty { color: #7d725f; font-size: 12.5px; line-height: 1.55; }
</style>
</head>
<body>
<div class="wrap">
  <div class="brand"><b>firefly</b><span>网盘 · 设置</span></div>
  <p class="sub">本页面保存在本机，即使没有连接到服务器也可以打开和修改设置。服务器地址与公网地址填写一次后会保存到本地，无需重复填写。</p>

  <div class="card">
    <h2>服务器地址</h2>
    <label for="url">要连接的服务器地址</label>
    <div class="row">
      <input id="url" type="text" inputmode="url" spellcheck="false" autocomplete="off" placeholder="例如 203.0.113.5:8080 或 192.168.1.10:8080" value="{{DEFAULT}}">
      <button class="primary" id="connect" type="button">连接</button>
    </div>
    <div class="actions">
      <button class="soft" id="search" type="button">搜索局域网服务器</button>
      <button class="soft" id="back" type="button">打开网盘</button>
    </div>
    <p class="msg" id="msg">{{REASON}}</p>
    <div class="discover">
      <div class="discover-head"><span>局域网发现的服务器</span><span id="searchState"></span></div>
      <div class="list" id="list"><div class="empty" id="empty">点击「搜索局域网服务器」查找同一 Wi-Fi 下的 firefly 服务器。</div></div>
    </div>
  </div>

  <div class="card">
    <h2>公网地址</h2>
    <label for="public">公网访问地址（公网 IP / 域名，可带端口或反向代理路径）</label>
    <div class="row">
      <input id="public" type="text" inputmode="url" spellcheck="false" autocomplete="off" placeholder="例如 https://pan.example.com 或 203.0.113.5:8080" value="{{PUBLIC}}">
      <button class="primary" id="savePublic" type="button">保存</button>
    </div>
    <p class="msg" id="pubMsg">保存在本机，之后无需重复填写；网盘内分享链接会优先使用该地址。</p>
    <p class="hint">提示：公网访问需要在路由器/防火墙放行 TCP 8080 端口（WebDAV 为 8081），建议通过 HTTPS 反向代理暴露。服务端控制台中也可以修改公网地址并下发到客户端。</p>
  </div>
</div>
<script>
(function () {
  var wv = window.chrome && window.chrome.webview;
  var input = document.getElementById('url');
  var msg = document.getElementById('msg');
  var list = document.getElementById('list');
  var searchState = document.getElementById('searchState');
  var searchBtn = document.getElementById('search');
  var connectBtn = document.getElementById('connect');
  var backBtn = document.getElementById('back');
  var pubInput = document.getElementById('public');
  var pubMsg = document.getElementById('pubMsg');
  var savePubBtn = document.getElementById('savePublic');

  function post(m) { if (wv) wv.postMessage(m); }
  function setMsg(text, isErr) { msg.textContent = text || ''; msg.className = 'msg' + (isErr ? ' err' : ''); }
  function setPubMsg(text, cls) { pubMsg.textContent = text || ''; pubMsg.className = 'msg' + (cls ? ' ' + cls : ''); }

  window.addEventListener('firefly:discover', function (e) {
    searchBtn.disabled = false;
    searchState.textContent = '';
    var servers = Array.isArray(e.detail) ? e.detail : [];
    list.innerHTML = '';
    if (!servers.length) {
      var d = document.createElement('div');
      d.className = 'empty';
      d.textContent = '没有发现服务器：请确认与服务器连接同一 Wi-Fi / 路由器，且服务器防火墙已放行 UDP 8097。';
      list.appendChild(d);
      return;
    }
    servers.forEach(function (s) {
      var b = document.createElement('button');
      b.className = 'srv';
      b.type = 'button';
      var info = document.createElement('span');
      var n = document.createElement('div'); n.className = 'name'; n.textContent = s.name || 'Firefly 服务器';
      var u = document.createElement('div'); u.className = 'url'; u.textContent = s.url || '';
      info.appendChild(n); info.appendChild(u);
      var go = document.createElement('span'); go.className = 'go'; go.textContent = '连接';
      b.appendChild(info); b.appendChild(go);
      b.addEventListener('click', function () { input.value = s.url || ''; connect(); });
      list.appendChild(b);
    });
  });

  window.addEventListener('firefly:connect-result', function (e) {
    connectBtn.disabled = false;
    setMsg(e && e.detail && e.detail.error ? e.detail.error : '', true);
  });

  window.addEventListener('firefly:public-result', function (e) {
    savePubBtn.disabled = false;
    var d = (e && e.detail) || {};
    if (d.ok) {
      pubInput.value = d.url || '';
      setPubMsg(d.url ? ('已保存到本机：' + d.url) : '已清除公网地址（保存在本机）', 'ok');
    } else {
      setPubMsg(d.error || '保存失败', 'err');
    }
  });

  function search() {
    searchBtn.disabled = true;
    searchState.textContent = '搜索中…';
    list.innerHTML = '<div class="empty">正在发送局域网发现请求…</div>';
    setMsg('', false);
    post('discover');
    setTimeout(function () {
      if (searchBtn.disabled) {
        searchBtn.disabled = false;
        searchState.textContent = '';
      }
    }, 4500);
  }

  function connect() {
    var v = (input.value || '').trim();
    if (!v) { setMsg('请输入服务器地址，例如 203.0.113.5:8080', true); return; }
    connectBtn.disabled = true;
    setMsg('正在连接 ' + v + ' …', false);
    post('switch-server:' + v);
  }

  function savePublic() {
    savePubBtn.disabled = true;
    setPubMsg('正在保存…', '');
    post('set-public-url:' + (pubInput.value || '').trim());
  }

  searchBtn.addEventListener('click', search);
  connectBtn.addEventListener('click', connect);
  backBtn.addEventListener('click', function () { post('open-netdisk'); });
  savePubBtn.addEventListener('click', savePublic);
  pubInput.addEventListener('keydown', function (e) { if (e.key === 'Enter') savePublic(); });
  input.addEventListener('keydown', function (e) { if (e.key === 'Enter') connect(); });
  setTimeout(search, 250);
})();
</script>
</body>
</html>
`
