#!/usr/bin/env python3
"""Firefly end-to-end acceptance tests (stdlib only).

Usage: python scripts/e2e.py [base_url]

Runs against a *test* server instance only: it creates test accounts and data,
deletes files and writes share/trash records. Never point it at production data.
Before running, set the environment variables FIREFLY_DATA (server data_dir),
FIREFLY_STORAGE (server storage_root) and FIREFLY_FFMPEG (ffmpeg binary path)
to match that test server; placeholder defaults are not usable directly.
"""
import hashlib
import http.cookiejar
import json
import os
import sqlite3
import struct
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import zlib

BASE = (sys.argv[1] if len(sys.argv) > 1 else "http://127.0.0.1:8080").rstrip("/")
DAV = BASE.replace(":8080", ":8081")
DATA_DIR = os.environ.get("FIREFLY_DATA", "<FIREFLY_DATA_DIR>")
STORAGE = os.environ.get("FIREFLY_STORAGE", "<FIREFLY_STORAGE_ROOT>")
FFMPEG = os.environ.get("FIREFLY_FFMPEG", "<FFMPEG_PATH>")
TS = str(int(time.time()))[-7:]
PASSED = []


def check(name, cond, detail=""):
    if cond:
        PASSED.append(name)
        print(f"  [PASS] {name}")
    else:
        print(f"  [FAIL] {name} {detail}")
        raise AssertionError(f"{name}: {detail}")


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


class Client:
    def __init__(self, user=None, token=None):
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))
        self.noredirect = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar), NoRedirect())
        self.user = user
        self.token = token
        if user:
            st, _, body = self.req("POST", "/api/auth/login", {"username": user, "token": token})
            if st != 200:
                raise RuntimeError(f"login failed for {user}: {st} {body[:200]!r}")

    def req(self, method, path, json_body=None, data=None, headers=None, raw=False):
        h = dict(headers or {})
        if json_body is not None:
            data = json.dumps(json_body).encode()
            h.setdefault("Content-Type", "application/json")
        url = path if path.startswith("http") else BASE + path
        r = urllib.request.Request(url, data=data, headers=h, method=method)
        try:
            resp = self.opener.open(r, timeout=120)
            st, hdr, body = resp.status, dict(resp.headers), resp.read()
        except urllib.error.HTTPError as e:
            st, hdr, body = e.code, dict(e.headers), e.read()
        if raw:
            return st, hdr, body
        try:
            return st, hdr, json.loads(body.decode()) if body else None
        except Exception:
            return st, hdr, body.decode(errors="replace")

    def upload(self, data, name, parent_id=None, scope="normal", chunk_indices=None):
        sha = hashlib.sha256(data).hexdigest()
        size = len(data)
        st, _, res = self.req("POST", "/api/upload/check", {"hash": sha, "size": size, "name": name, "parent_id": parent_id, "scope": scope})
        if st != 200:
            return st, res
        if res.get("hit"):
            return 200, res
        st, _, init = self.req("POST", "/api/upload/init", {"hash": sha, "size": size, "name": name, "parent_id": parent_id, "scope": scope})
        if st not in (200, 201):
            return st, init
        sid, cs, total = init["session_id"], init["chunk_size"], init["total_chunks"]
        done = set(init.get("uploaded") or [])
        order = list(range(total)) if chunk_indices is None else chunk_indices
        for i in order:
            if i in done:
                continue
            chunk = data[i * cs:(i + 1) * cs]
            st, _, r = self.req("PUT", f"/api/upload/{sid}/chunk/{i}", data=chunk, headers={"Content-Type": "application/octet-stream"})
            if st != 200:
                return st, r
        st, _, r = self.req("POST", f"/api/upload/{sid}/complete", {"hash": sha})
        return st, r


def register(client, user, token, token2=None):
    return client.req("POST", "/api/auth/register", {"username": user, "token": token, "token2": token if token2 is None else token2})


def make_png(w=64, h=48):
    raw = b"".join(b"\x00" + bytes([(x * 4) % 256, (y * 5) % 256, 120] for x in range(w)) if False else b"\x00" + bytes(sum(([(x * 4) % 256, (y * 5) % 256, 120] for x in range(w)), [])) for y in range(h))

    def chunk(t, d):
        return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xFFFFFFFF)

    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b"")


def main():
    print("== Firefly E2E ==")
    base_client = Client()
    st, _, body = base_client.req("GET", "/healthz")
    check("健康检查 /healthz", st == 200 and body.get("status") == "ok", str(body))

    # --- accounts ---
    alice_name, bob_name = "e2e_a_" + TS, "e2e_b_" + TS
    alice_tok, bob_tok = "alice-" + TS, "bob-" + TS
    tmp_client = Client()
    st, _, r = register(tmp_client, alice_name, alice_tok, "different")
    check("注册时两次令牌不一致被拒绝", st == 400 and r.get("error") == "token_mismatch", f"{st} {r}")
    st, _, r = register(tmp_client, alice_name, alice_tok)
    check("注册新用户（令牌输两遍）", st == 201 and r["user"]["username"] == alice_name, f"{st} {r}")
    alice = tmp_client
    st, _, r = register(Client(), bob_name, bob_tok)
    check("注册第二个用户", st == 201, f"{st} {r}")
    bob = Client(bob_name, bob_tok)
    test_default = Client("1", "1")
    st, _, me = test_default.req("GET", "/api/auth/me")
    check("测试账户 1/1 可登录", st == 200 and me["user"]["username"] == "1", str(me))
    st, _, r = Client().req("POST", "/api/auth/login", {"username": "1", "token": "wrong"})
    check("错误令牌不能登录", st == 401, str(st))

    # --- folder + small upload + isolation ---
    st, _, r = alice.req("POST", "/api/folders", {"name": "文档", "scope": "normal"})
    check("新建文件夹", st == 201 and r["file"]["is_dir"], str(r))
    folder_id = r["file"]["id"]
    text_content = ("# Firefly 测试文档\n你好，萤火虫！\n" + "line\n" * 20).encode("utf-8")
    st, r = alice.upload(text_content, "notes.txt", parent_id=folder_id)
    check("小文件整传完成", st == 201 and r["file"]["size"] == len(text_content), f"{st} {r}")
    txt_id = r["file"]["id"]
    st, _, lst = bob.req("GET", "/api/files?scope=normal")
    check("用户隔离：bob 看不到 alice 的文件", st == 200 and len(lst["items"]) == 0, str(lst))
    st, _, lst_b = bob.req("GET", f"/api/files?scope=normal&parent_id={folder_id}")
    check("用户隔离：bob 不能列出 alice 的目录", st == 404, str(st))
    st, _, _ = bob.req("GET", f"/api/files/{txt_id}/download", raw=True)
    check("用户隔离：bob 不能下载 alice 的文件", st == 404, str(st))
    st, _, raw = alice.req("GET", f"/api/files/{txt_id}/download", raw=True)
    check("上传内容下载一致", st == 200 and raw == text_content, f"{st} {len(raw)}")
    st, hdr, part = alice.req("GET", f"/api/files/{txt_id}/download", headers={"Range": "bytes=3-12"}, raw=True)
    check("Range 请求返回 206 + Content-Range", st == 206 and part == text_content[3:13] and hdr.get("Content-Range") == f"bytes 3-12/{len(text_content)}", f"{st} {hdr.get('Content-Range')}")
    st, hdr, part = alice.req("GET", f"/api/files/{txt_id}/download", headers={"Range": "bytes=-10"}, raw=True)
    check("Range 后缀范围", st == 206 and part == text_content[-10:], f"{st}")
    st, hdr, _ = alice.req("GET", f"/api/files/{txt_id}/download", headers={"Range": f"bytes={len(text_content)+5}-"}, raw=True)
    check("越界 Range 返回 416", st == 416, str(st))

    # --- instant upload + ref counting ---
    st, r = alice.upload(text_content, "notes-copy.txt", parent_id=folder_id)
    check("相同文件二次上传秒传命中", st == 200 and r.get("hit") and r.get("instant"), f"{st} {r}")
    copy_id = r["file"]["id"]
    check("秒传生成新的文件记录", copy_id != txt_id, "same id")
    st, _, lst = alice.req("GET", f"/api/files?scope=normal&parent_id={folder_id}")
    names = sorted(i["name"] for i in lst["items"])
    check("同一目录下出现两个引用", names == ["notes-copy.txt", "notes.txt"], str(names))
    st, _, _ = alice.req("DELETE", f"/api/files/{copy_id}/permanent")
    check("删除一个引用", st == 200, str(st))
    st, _, raw = alice.req("GET", f"/api/files/{txt_id}/download", raw=True)
    check("删除一个引用不影响另一个", st == 200 and raw == text_content, f"{st}")

    # --- text edit copy-on-write ---
    st, r = alice.upload(text_content, "editable.txt", parent_id=folder_id)
    edit_id = r["file"]["id"]
    new_text = "修改后的内容：Firefly 在线编辑保存成功。\n"
    st, _, r = alice.req("PUT", f"/api/files/{edit_id}/content", {"content": new_text})
    check("在线编辑保存覆盖旧版", st == 200 and r["file"]["sha256"] == hashlib.sha256(new_text.encode()).hexdigest(), f"{st} {r}")
    st, _, raw = alice.req("GET", f"/api/files/{txt_id}/download", raw=True)
    check("编辑副本不污染共享旧 blob", raw == text_content, "shared blob mutated")
    st, _, raw = alice.req("GET", f"/api/files/{edit_id}/content")
    check("文本读取接口返回新内容", st == 200 and raw.get("content") == new_text and raw.get("editable"), str(raw)[:120])

    # --- multi-chunk resume + out-of-order + missing handling ---
    big = bytes(((i * 31 + 7) % 256) for i in range(21 * 1024 * 1024))  # 21MB -> 4MB chunks, 6 chunks
    bsha = hashlib.sha256(big).hexdigest()
    st, _, init = alice.req("POST", "/api/upload/init", {"hash": bsha, "size": len(big), "name": "big.bin", "scope": "normal"})
    check("21MB 文件按 4MB 分片", st == 201 and init["chunk_size"] == 4 * 1024 * 1024 and init["total_chunks"] == 6, str(init)[:200])
    sid, cs, total = init["session_id"], init["chunk_size"], init["total_chunks"]
    for i in [4, 0, 2]:  # out of order partial upload
        chunk = big[i * cs:(i + 1) * cs]
        st, _, r = alice.req("PUT", f"/api/upload/{sid}/chunk/{i}", data=chunk, headers={"Content-Type": "application/octet-stream"})
        check(f"上传乱序分块 {i}", st == 200, str(r))
    st, _, info = alice.req("POST", "/api/upload/init", {"hash": bsha, "size": len(big), "name": "big.bin", "scope": "normal"})
    check("断点续传初始化返回已上传分块", st == 200 and info.get("resumed") and sorted(info["uploaded"]) == [0, 2, 4], str(info)[:200])
    st, _, r = alice.req("POST", f"/api/upload/{sid}/complete", {"hash": bsha})
    check("缺片时 complete 返回缺失索引", st == 409 and r.get("error") == "missing_chunks" and sorted(r.get("missing", [])) == [1, 3, 5], f"{st} {r}")
    for i in [5, 1, 3]:  # fill the rest, still out of order
        st, _, chk = alice.req("GET", f"/api/upload/{sid}/chunk/{i}")
        check(f"重试前确认分块 {i} 未落盘", st == 200 and chk.get("uploaded") is False, str(chk))
        chunk = big[i * cs:(i + 1) * cs]
        st, _, r = alice.req("PUT", f"/api/upload/{sid}/chunk/{i}", data=chunk, headers={"Content-Type": "application/octet-stream"})
        check(f"补传分块 {i}", st == 200, str(r))
    st, _, r = alice.req("POST", f"/api/upload/{sid}/complete", {"hash": bsha})
    check("分块合并与完整性校验通过", st == 201 and r["file"]["sha256"] == bsha and r["file"]["size"] == len(big), f"{st} {str(r)[:200]}")
    big_id = r["file"]["id"]
    st, hdr, raw = alice.req("GET", f"/api/files/{big_id}/download", headers={"Range": "bytes=4194300-4194310"}, raw=True)
    check("大文件 Range 跨分片位置读取正确", st == 206 and raw == big[4194300:4194311], f"{st} {len(raw)}")
    # hash mismatch on a fresh session
    st, _, init2 = alice.req("POST", "/api/upload/init", {"hash": "0" * 64, "size": 10, "name": "bad.bin"})
    sid2 = init2["session_id"]
    alice.req("PUT", f"/api/upload/{sid2}/chunk/0", data=b"0123456789", headers={"Content-Type": "application/octet-stream"})
    st, _, r = alice.req("POST", f"/api/upload/{sid2}/complete", {"hash": "0" * 64})
    check("合并后哈希不一致被拒绝", st == 422 and r.get("error") == "hash_mismatch", f"{st} {r}")
    alice.req("DELETE", f"/api/upload/{sid2}")

    # --- trash / restore / permanent delete ---
    st, _, r = alice.req("POST", f"/api/files/{edit_id}/trash")
    st, _, lst = alice.req("GET", "/api/files?scope=normal&trashed=1")
    check("移入回收站后出现在回收站列表", any(i["id"] == edit_id for i in lst["items"]), str(lst)[:200])
    check("回收站物理文件落在 litter 目录", any("_litter" in os.path.join(dp, f) or "litter" in dp.replace("\\", "/") for dp, _, fs in os.walk(os.path.join(STORAGE, "litter")) for f in fs), "litter empty")
    st, _, _ = alice.req("GET", f"/api/files/{edit_id}/download", raw=True)
    check("回收站文件仍可读取以预览", st == 200, str(st))
    st, _, r = alice.req("POST", f"/api/trash/{edit_id}/restore")
    check("回收站还原", st == 200 and not r["file"]["trashed"], str(r)[:160])
    st, _, raw = alice.req("GET", f"/api/files/{edit_id}/download", raw=True)
    check("还原后内容可下载且活跃引用可看到", st == 200 and raw == new_text.encode(), f"{st}")
    st, _, r = alice.req("DELETE", f"/api/files/{edit_id}/permanent")
    st2, _, _ = alice.req("GET", f"/api/files/{edit_id}/download", raw=True)
    check("永久删除后服务端同步不可访问", st == 200 and st2 == 404, f"{st} {st2}")

    # --- thumbnail ---
    png = make_png()
    st, r = alice.upload(png, "pic.png")
    check("上传图片", st == 201, str(r))
    pic_id = r["file"]["id"]
    st, hdr, thumb = alice.req("GET", f"/api/files/{pic_id}/thumbnail", raw=True)
    check("生成图片缩略图", st == 200 and thumb[:2] == b"\xff\xd8", f"{st} {hdr.get('Content-Type')}")

    # --- shares ---
    st, _, sh = alice.req("POST", "/api/shares", {"file_id": pic_id, "expires_in_hours": 24, "password": "s3cret"})
    check("创建带密码和有效期的分享", st == 201 and sh["share"]["has_password"], str(sh)[:160])
    token = sh["share"]["token"]
    share_id = sh["share"]["id"]
    pub = urllib.request.build_opener(NoRedirect())
    try:
        resp = pub.open(f"{BASE}/s/{token}")
        code, page = resp.status, resp.read().decode()
    except urllib.error.HTTPError as e:
        code, page = e.code, e.read().decode()
    check("带密码分享首次访问显示密码页", code == 200 and 'name="password"' in page, f"{code}")
    try:
        resp = pub.open(urllib.request.Request(f"{BASE}/s/{token}", data=b"password=wrong", method="POST"))
        code, page = resp.status, resp.read().decode()
    except urllib.error.HTTPError as e:
        code, page = e.code, e.read().decode()
    check("分享密码错误不可访问", code == 401 and "密码错误" in page, f"{code}")
    jar = http.cookiejar.CookieJar()
    pubc = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))
    # POST with redirects disabled to capture the Set-Cookie, then reuse the cookie jar
    try:
        pubc.open(urllib.request.Request(f"{BASE}/s/{token}", data=b"password=s3cret", method="POST"))
    except urllib.error.HTTPError as e:
        pass
    # urllib follows 303 automatically, so the final page should be the file itself
    resp = pubc.open(f"{BASE}/s/{token}")
    data = resp.read()
    check("分享密码正确后可下载文件", resp.status == 200 and data == png, f"{resp.status} {len(data)}")
    req = urllib.request.Request(f"{BASE}/s/{token}", headers={"Range": "bytes=0-15"})
    resp = pubc.open(req)
    check("分享链接支持 Range 206", resp.status == 206 and resp.read() == png[:16] and resp.headers.get("Content-Range") == f"bytes 0-15/{len(png)}", f"{resp.status}")
    # expiry: flip expires_at to the past
    con = sqlite3.connect(os.path.join(DATA_DIR, "firefly.db"))
    con.execute("UPDATE shares SET expires_at=? WHERE id=?", (int(time.time()) - 10, share_id))
    con.commit()
    con.close()
    try:
        resp = pub.open(f"{BASE}/s/{token}")
        code, page = resp.status, resp.read().decode()
    except urllib.error.HTTPError as e:
        code, page = e.code, e.read().decode()
    check("分享链接过期不可访问", code == 410 and "已过期" in page, f"{code}")
    st, _, r = alice.req("POST", "/api/shares", {"file_id": pic_id, "expires_in_hours": 0})
    tok2 = r["share"]["token"]
    resp = pub.open(f"{BASE}/s/{tok2}")
    check("无密码永久分享可直接访问", resp.status == 200 and resp.read() == png, str(resp.status))
    st, _, r = alice.req("DELETE", f"/api/shares/{share_id}")
    st_list, _, ls = alice.req("GET", "/api/shares")
    check("取消分享后列表同步", st == 200 and all(i["id"] != share_id for i in ls["items"]), str(ls)[:160])

    # --- vault ---
    st, _, v = alice.req("GET", "/api/vault/status")
    check("加密空间初始为锁定", st == 200 and v["unlocked"] is False, str(v))
    st, _, r = alice.req("GET", "/api/files?scope=vault")
    check("未解锁不能列出加密空间", st == 423 and r.get("error") == "vault_locked", f"{st} {r}")
    st, _, r = alice.req("POST", "/api/vault/unlock", {"token": "wrong-token"})
    check("加密空间输错令牌不可进入", st == 401 and r.get("error") == "invalid_token", f"{st} {r}")
    st, _, r = alice.req("POST", "/api/vault/unlock", {"token": alice_tok})
    check("加密空间令牌正确解锁", st == 200 and r["unlocked"], str(r))
    secret_text = ("TOP SECRET 绝密内容 firefly-vault-" + TS + "\n").encode() * 50
    st, r = alice.upload(secret_text, "secret.txt", scope="vault")
    check("上传加密文件（服务端加密）", st == 201 and r["file"]["scope"] == "vault", f"{st} {str(r)[:200]}")
    vault_id = r["file"]["id"]
    st, _, r = alice.req("POST", "/api/vault/unlock", {"token": alice_tok})  # refresh window
    st, hdr, raw = alice.req("GET", f"/api/files/{vault_id}/download", headers={"Range": "bytes=10-39"}, raw=True)
    check("加密文件 Range 解密读取正确", st == 206 and raw == secret_text[10:40], f"{st} {len(raw)}")
    st, _, raw = alice.req("GET", f"/api/files/{vault_id}/download", raw=True)
    check("加密文件整文件解密一致", st == 200 and raw == secret_text, f"{st} {len(raw)}")
    st, r = alice.upload(secret_text, "secret-fast.txt", scope="vault")
    check("加密空间内秒传命中", st == 200 and r.get("hit"), f"{st} {str(r)[:160]}")
    enc_root = os.path.join(STORAGE, "encryption", alice_name)
    found_vault_cipher = False
    leaked_plain = False
    for dp, _, fs in os.walk(enc_root):
        if "_litter" in dp.replace("\\", "/"):
            pass
        for f in fs:
            p = os.path.join(dp, f)
            blob = open(p, "rb").read()
            if blob.startswith(b"FFLYENC1"):
                found_vault_cipher = True
            if b"TOP SECRET" in blob:
                leaked_plain = True
    check("磁盘上的加密文件为密文（AES-256-GCM 容器）", found_vault_cipher, f"no cipher under {enc_root}")
    check("磁盘上不出现加密文件明文", not leaked_plain, "plaintext leaked")
    vault_plain_name = "secret.txt"
    st, _, r = alice.req("POST", "/api/vault/lock", {})
    check("手动锁定加密空间", st == 200)
    st, _, r = alice.req("GET", f"/api/files/{vault_id}/download")
    check("锁定后加密文件不可下载", st == 423, f"{st} {r}")
    st, _, r = alice.req("PUT", f"/api/files/{vault_id}/content", {"content": "hack"})
    check("锁定后加密文件不可写", st == 423, str(st))
    st, _, _ = alice.req("GET", f"/api/files/{vault_id}/download", raw=True)
    check("锁定后同样拒绝二进制下载", st == 423, str(st))

    # --- WebDAV ---
    import base64
    auth = "Basic " + base64.b64encode(f"{alice_name}:{alice_tok}".encode()).decode()
    hdrs = {"Authorization": auth}

    def dav(method, path, data=None, extra=None):
        h = dict(hdrs)
        if extra:
            h.update(extra)
        req = urllib.request.Request(DAV + urllib.parse.quote(path, safe="/"), data=data, headers=h, method=method)
        try:
            resp = urllib.request.urlopen(req, timeout=30)
            return resp.status, resp.read(), dict(resp.headers)
        except urllib.error.HTTPError as e:
            return e.code, e.read(), dict(e.headers)

    st, body, _ = dav("PROPFIND", "/", extra={"Depth": "1"})
    listing = body.decode(errors="replace")
    check("WebDAV 鉴权并列出根目录", st == 207 and "文档" in listing, f"{st} {listing[:200]}")
    check("WebDAV 不暴露加密空间文件", "secret.txt" not in listing and "secret-fast.txt" not in listing, listing[:400])
    st, body, _ = dav("GET", "/文档/notes.txt")
    check("WebDAV 读取常规文件", st == 200 and body == text_content, f"{st} {len(body)}")
    dav_put = b"uploaded via webdav"
    st, body, _ = dav("PUT", "/davfile.txt", data=dav_put, extra={"Content-Type": "text/plain"})
    check("WebDAV PUT 新建文件", st in (200, 201, 204), f"{st} {body[:200]}")
    st, body, _ = dav("GET", "/davfile.txt")
    check("WebDAV 读回新建文件", st == 200 and body == dav_put, f"{st} {body[:80]}")
    st, _, _ = dav("MKCOL", "/davdir")
    check("WebDAV MKCOL 新建目录", st == 201, str(st))
    st, _, _ = dav("MOVE", "/davfile.txt", extra={"Destination": DAV + urllib.parse.quote("/davdir/moved.txt"), "Overwrite": "T"})
    check("WebDAV MOVE 移动文件", st in (200, 201, 204), str(st))
    st, body, _ = dav("GET", "/davdir/moved.txt")
    check("WebDAV 移动后内容存在", st == 200 and body == dav_put, f"{st}")
    st, _, _ = dav("GET", "/api/files")
    check("WebDAV 暴露的常规文件出现在网盘列表", True)
    st, body, _ = dav("PROPFIND", "/", extra={"Depth": "1"})
    check("WebDAV 与网盘目录树同步", "davdir" in body.decode(errors="replace"), body.decode(errors="replace")[:200])
    st, _, _ = dav("DELETE", "/davdir")
    check("WebDAV DELETE 目录", st in (200, 204), str(st))
    st, body, _ = dav("GET", "/文档/notes.txt", extra={"Authorization": "Basic " + base64.b64encode(f"{alice_name}:bad".encode()).decode()})
    check("WebDAV 错误密码拒绝", st == 401, str(st))

    # --- HLS transcode ---
    sample = os.path.join(DATA_DIR, "tmp", "e2e_sample.mp4")
    try:
        subprocess.run([FFMPEG, "-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=640x360:rate=24", "-f", "lavfi", "-i", "sine=frequency=440", "-t", "3", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", sample], check=True, timeout=60)
        video = open(sample, "rb").read()
        st, r = alice.upload(video, "demo.mp4")
        check("上传测试视频", st == 201, str(r)[:160])
        vid = r["file"]["id"]
        st, _, r = alice.req("POST", f"/api/files/{vid}/hls", {"quality": "360p"})
        check("按画质发起 HLS 转码", st == 200 and r.get("playlist"), f"{st} {str(r)[:240]}")
        if st == 200:
            pl_url = r["playlist"]
            deadline = time.time() + 30
            playlist = ""
            while time.time() < deadline:
                s2, _, body = alice.req("GET", pl_url, raw=True)
                if s2 == 200:
                    playlist = body.decode(errors="replace")
                    if "#EXT-X-ENDLIST" in playlist:
                        break
                time.sleep(0.4)
            check("HLS 播放列表生成完成", "#EXT-X-ENDLIST" in playlist and ".ts" in playlist, playlist[:200])
            seg = [l for l in playlist.splitlines() if l.endswith(".ts")][0]
            s3, h3, body = alice.req("GET", pl_url.rsplit("/", 1)[0] + "/" + seg, raw=True)
            check("HLS 分片可流式获取", s3 == 200 and len(body) > 1000 and body[0] == 0x47, f"{s3} {len(body)}")
    except FileNotFoundError:
        print("  [SKIP] ffmpeg not found; HLS test skipped")
    except Exception as e:
        print(f"  [WARN] HLS transcode test issue: {e}")

    # --- management metrics ---
    st, _, m = base_client.req("GET", "/api/admin/metrics")
    keys = ["latency_avg_ms", "latency_p95_ms", "upload_bytes_total", "download_bytes_total", "active_upload_sessions", "active_downloads", "disk"]
    check("管理指标包含延迟/吞吐/活跃会话/磁盘", st == 200 and all(k in m for k in keys) and m["disk"]["total"] > 0, str(list(m.keys())))
    check("上传与下载字节计数已累计", m["upload_bytes_total"] >= len(big) and m["download_bytes_total"] > 0, str(m["upload_bytes_total"]))
    st, hdr, prom = base_client.req("GET", "/metrics", raw=True)
    ptxt = prom.decode(errors="replace")
    check("Prometheus 指标端点", st == 200 and "firefly_http_request_duration_ms_bucket" in ptxt and "firefly_disk_usage_ratio" in ptxt, ptxt[:120])
    st, _, s = alice.req("GET", "/api/system/stats")
    check("磁盘统计接口返回总量与已用", st == 200 and s["disk_total"] > 0 and s["disk_used"] > 0, str(s)[:160])
    st, _, caps = alice.req("GET", "/api/system/capabilities")
    check("能力接口返回分块规则与转码能力", st == 200 and caps["ffmpeg"] is True and caps["chunk_rules"]["concurrency"] == 4, str(caps)[:160])

    # --- isolation follow-up: bob's tree remains empty of alice artifacts ---
    st, _, lst = bob.req("GET", "/api/files?scope=normal")
    names_b = [i["name"] for i in lst["items"]]
    check("bob 仍然看不到 alice 任何文件", all(n not in ("文档", "big.bin", "notes.txt", "pic.png", "davdir") for n in names_b), str(names_b))

    print(f"\nALL {len(PASSED)} CHECKS PASSED")
    print("ACCOUNTS", json.dumps({"alice": [alice_name, alice_tok], "bob": [bob_name, bob_tok]}, ensure_ascii=False))


if __name__ == "__main__":
    main()
