package cn.firefly.launcher;

import android.app.Activity;
import android.app.DownloadManager;
import android.content.BroadcastReceiver;
import android.content.ClipData;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.res.ColorStateList;
import android.graphics.Typeface;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Environment;
import android.os.Handler;
import android.os.Looper;
import android.text.Editable;
import android.text.InputType;
import android.text.TextUtils;
import android.text.TextWatcher;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowManager;
import android.webkit.CookieManager;
import android.webkit.DownloadListener;
import android.webkit.JavascriptInterface;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebStorage;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.RadioButton;
import android.widget.RadioGroup;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * Firefly Android launcher: thin WebView shell for the Firefly web UI.
 * It only displays the web app; uploads/downloads are handled by WebView and the
 * Android system DownloadManager. On exit only this app's own WebView cache is cleared,
 * never the system Downloads folder.
 */
public class MainActivity extends Activity {
    private static final int REQ_FILE_CHOOSER = 1001;
    private static final String PREF_KEY_URL = "server_url";
    private static final String PREF_KEY_PUBLIC = "public_url";

    // Shortcut presets for this deployment (Tailscale / LAN). They are optional: the user can
    // type any public IP / domain / LAN address, or use "搜索局域网服务器" (UDP broadcast
    // discovery) on the same Wi-Fi without Tailscale at all.
    private static final String URL_TAILSCALE = "http://<TAILSCALE_IP>:8080";
    private static final String URL_LAN = "http://<LAN_IP>:8080";

    private WebView webView;
    private View overlay;
    private RadioGroup urlGroup;
    private RadioButton optTailscale;
    private RadioButton optLan;
    private RadioButton optCustom;
    private EditText customInput;
    private Button searchButton;
    private final Map<Integer, String> optionUrls = new HashMap<>();
    private final List<RadioButton> discoveredButtons = new ArrayList<>();
    private boolean suppressCustomCheck = false;
    private volatile boolean discovering = false;
    private TextView statusText;
    private Button connectBtn;
    private EditText publicInput;
    private Button savePublicBtn;
    private volatile boolean probing = false;
    private ValueCallback<Uri[]> filePathCallback;
    private DownloadManager downloadManager;
    private ProgressBar progressBar;
    private long lastBackAt;
    private BroadcastReceiver downloadReceiver;
    private final Handler ui = new Handler(Looper.getMainLooper());

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        downloadManager = (DownloadManager) getSystemService(Context.DOWNLOAD_SERVICE);
        configureSystemBars();

        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(0xFF0C0A08);

        webView = new WebView(this);
        webView.setBackgroundColor(0xFF0C0A08);
        webView.setLayoutParams(new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));
        configureWebView();
        root.addView(webView);

        progressBar = buildProgressBar();
        root.addView(progressBar);

        overlay = buildOverlay();
        root.addView(overlay);

        setContentView(root);
        registerDownloadReceiver();

        String saved = getSharedPreferences("firefly", MODE_PRIVATE).getString(PREF_KEY_URL, "");
        if (TextUtils.isEmpty(saved)) {
            showOverlay("");
            startDiscovery();
        } else {
            // Show the selection screen with a "connecting" status right away instead of a blank page.
            showOverlay("");
            probeAndLoad(saved);
        }
    }

    /** Dark, immersive status bar and navigation bar matching the app theme. */
    private void configureSystemBars() {
        Window w = getWindow();
        w.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS);
        w.setStatusBarColor(0xFF0C0A08);
        w.setNavigationBarColor(0xFF0C0A08);
        if (Build.VERSION.SDK_INT >= 29) {
            w.setStatusBarContrastEnforced(false);
            w.setNavigationBarContrastEnforced(false);
        }
        w.getDecorView().setSystemUiVisibility(0);
    }

    private ProgressBar buildProgressBar() {
        ProgressBar pb = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        pb.setMax(100);
        pb.setProgress(0);
        pb.setProgressTintList(ColorStateList.valueOf(0xFFFFB020));
        pb.setProgressBackgroundTintList(ColorStateList.valueOf(0x00000000));
        FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, dp(3), Gravity.TOP);
        // Content area already starts below the status bar, so the bar hugs its top edge.
        pb.setLayoutParams(lp);
        pb.setVisibility(View.GONE);
        return pb;
    }

    private int statusBarHeight() {
        int id = getResources().getIdentifier("status_bar_height", "dimen", "android");
        return id > 0 ? getResources().getDimensionPixelSize(id) : dp(24);
    }

    private void configureWebView() {
        WebSettings ws = webView.getSettings();
        ws.setJavaScriptEnabled(true);
        ws.setDomStorageEnabled(true);
        ws.setDatabaseEnabled(true);
        ws.setAllowFileAccess(false);
        ws.setAllowContentAccess(true);
        ws.setMediaPlaybackRequiresUserGesture(false);
        ws.setMixedContentMode(WebSettings.MIXED_CONTENT_ALWAYS_ALLOW);
        ws.setJavaScriptCanOpenWindowsAutomatically(true);
        ws.setCacheMode(WebSettings.LOAD_DEFAULT);
        ws.setUserAgentString(ws.getUserAgentString() + " FireflyLauncher/1.0");
        CookieManager.getInstance().setAcceptCookie(true);
        CookieManager.getInstance().setAcceptThirdPartyCookies(webView, true);

        webView.addJavascriptInterface(new JsBridge(), "FireflyNative");
        webView.setWebViewClient(new WebViewClient() {
            @Override
            public boolean shouldOverrideUrlLoading(WebView view, WebResourceRequest request) {
                Uri uri = request.getUrl();
                String scheme = uri.getScheme();
                if ("http".equalsIgnoreCase(scheme) || "https".equalsIgnoreCase(scheme)) {
                    return false;
                }
                try {
                    startActivity(new Intent(Intent.ACTION_VIEW, uri));
                } catch (Exception ignored) { }
                return true;
            }

            @Override
            public void onPageFinished(WebView view, String url) {
            }

            @Override
            public void onReceivedError(WebView view, android.webkit.WebResourceRequest request,
                                        android.webkit.WebResourceError error) {
                if (request != null && request.isForMainFrame()) {
                    // Do not leave the white WebView error page on screen; go back to the opaque overlay.
                    view.stopLoading();
                    view.loadUrl("about:blank");
                    String failedUrl = request.getUrl() != null ? request.getUrl().toString() : "";
                    showOverlay(buildErrorText(failedUrl, describeError(error)));
                }
            }
        });

        webView.setWebChromeClient(new WebChromeClient() {
            @Override
            public void onProgressChanged(WebView view, int newProgress) {
                if (progressBar == null) return;
                if (newProgress >= 100) {
                    progressBar.setVisibility(View.GONE);
                } else {
                    progressBar.setProgress(newProgress);
                    progressBar.setVisibility(View.VISIBLE);
                }
            }

            @Override
            public boolean onShowFileChooser(WebView view, ValueCallback<Uri[]> callback,
                                             FileChooserParams params) {
                if (filePathCallback != null) filePathCallback.onReceiveValue(null);
                filePathCallback = callback;
                Intent intent = new Intent(Intent.ACTION_GET_CONTENT);
                intent.setType("*/*");
                intent.addCategory(Intent.CATEGORY_OPENABLE);
                intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
                try {
                    startActivityForResult(Intent.createChooser(intent, "选择要上传的文件"), REQ_FILE_CHOOSER);
                    return true;
                } catch (Exception e) {
                    filePathCallback = null;
                    Toast.makeText(MainActivity.this, "无法打开文件选择器", Toast.LENGTH_SHORT).show();
                    return false;
                }
            }
        });

        webView.setDownloadListener(new DownloadListener() {
            @Override
            public void onDownloadStart(String url, String userAgent, String contentDisposition,
                                        String mimeType, long contentLength) {
                startSystemDownload(url, guessName(contentDisposition, url), mimeType);
            }
        });
    }

    private class JsBridge {
        @JavascriptInterface
        public void downloadFile(String url, String name) {
            runOnUiThread(() -> startSystemDownload(url, name, "application/octet-stream"));
        }

        @JavascriptInterface
        public String platform() {
            return "android";
        }

        /** Download a file into the app cache and hand it to the Android share sheet. */
        @JavascriptInterface
        public void shareFile(final String url, final String name, final String mime) {
            runOnUiThread(() -> {
                Toast.makeText(MainActivity.this, "正在准备分享…", Toast.LENGTH_SHORT).show();
                final String cookie = CookieManager.getInstance().getCookie(url);
                new Thread(() -> prepareShare(url, name, mime, cookie)).start();
            });
        }

        /** Connection presets shown in the web UI's Settings page ("更换连接方式"). */
        @JavascriptInterface
        public String serverOptions() {
            try {
                org.json.JSONObject root = new org.json.JSONObject();
                root.put("current", getSharedPreferences("firefly", MODE_PRIVATE).getString(PREF_KEY_URL, ""));
                org.json.JSONArray arr = new org.json.JSONArray();
                org.json.JSONObject o1 = new org.json.JSONObject();
                o1.put("label", "选项 1 · Tailscale 地址（可选）");
                o1.put("url", URL_TAILSCALE);
                o1.put("desc", "已安装并登录 Tailscale 时使用（可选）");
                arr.put(o1);
                org.json.JSONObject o2 = new org.json.JSONObject();
                o2.put("label", "选项 2 · 局域网地址（同一 Wi-Fi）");
                o2.put("url", URL_LAN);
                o2.put("desc", "设备与服务器连接同一 Wi-Fi / 路由器时使用");
                arr.put(o2);
                root.put("options", arr);
                return root.toString();
            } catch (Exception e) {
                return "";
            }
        }

        /** Called from the web UI to switch the server address without clearing app data. */
        @JavascriptInterface
        public void switchServer(String url) {
            final String target = normalizeServerUrl(url);
            if (TextUtils.isEmpty(target)) return;
            runOnUiThread(() -> {
                getSharedPreferences("firefly", MODE_PRIVATE).edit().putString(PREF_KEY_URL, target).apply();
                showOverlay("");
                probeAndLoad(target);
            });
        }

        /** LAN discovery for the web UI's Settings page ("搜索局域网服务器"). Blocking ~1.8s. */
        @JavascriptInterface
        public String discoverServers() {
            return Discovery.toJson(Discovery.discover(1800));
        }

        /** Public URL saved locally on this phone (shared by the web Settings page and share links). */
        @JavascriptInterface
        public String getPublicUrl() {
            return getSharedPreferences("firefly", MODE_PRIVATE).getString(PREF_KEY_PUBLIC, "");
        }

        @JavascriptInterface
        public void setPublicUrl(String url) {
            final String norm = normalizePublicUrl(url);
            runOnUiThread(() -> {
                getSharedPreferences("firefly", MODE_PRIVATE).edit().putString(PREF_KEY_PUBLIC, norm).apply();
                if (publicInput != null) publicInput.setText(norm);
            });
        }
    }

    private void startSystemDownload(String url, String name, String mime) {
        try {
            String cookie = CookieManager.getInstance().getCookie(url);
            DownloadManager.Request req = new DownloadManager.Request(Uri.parse(url));
            if (!TextUtils.isEmpty(cookie)) req.addRequestHeader("Cookie", cookie);
            req.setTitle(name);
            req.setDescription("Firefly 网盘下载");
            req.setMimeType(mime);
            req.setNotificationVisibility(DownloadManager.Request.VISIBILITY_VISIBLE_NOTIFY_COMPLETED);
            req.setDestinationInExternalPublicDir(Environment.DIRECTORY_DOWNLOADS, safeName(name));
            downloadManager.enqueue(req);
            Toast.makeText(this, "已加入系统下载：" + name, Toast.LENGTH_SHORT).show();
        } catch (Exception e) {
            Toast.makeText(this, "无法开始下载：" + e.getMessage(), Toast.LENGTH_LONG).show();
        }
    }

    private static String safeName(String name) {
        if (TextUtils.isEmpty(name)) return "firefly-download";
        return name.replaceAll("[\\\\/:*?\"<>|]", "_").trim();
    }

    private static String guessName(String disposition, String url) {
        if (disposition != null) {
            int i = disposition.toLowerCase().indexOf("filename*=");
            if (i >= 0) {
                String part = disposition.substring(i + 10);
                int semi = part.indexOf(';');
                if (semi >= 0) part = part.substring(0, semi);
                int q = part.indexOf("''");
                return safeName(q >= 0 ? part.substring(q + 2) : part);
            }
            i = disposition.toLowerCase().indexOf("filename=");
            if (i >= 0) {
                String part = disposition.substring(i + 9).trim();
                if (part.startsWith("\"") && part.endsWith("\"")) part = part.substring(1, part.length() - 1);
                return safeName(part);
            }
        }
        int q = url.indexOf('?');
        String path = q >= 0 ? url.substring(0, q) : url;
        int slash = path.lastIndexOf('/');
        return safeName(slash >= 0 ? path.substring(slash + 1) : "firefly-download");
    }

    private View buildOverlay() {
        ScrollView scroll = new ScrollView(this);
        scroll.setBackgroundColor(0xFF0C0A08);
        scroll.setFillViewport(true);
        scroll.setLayoutParams(new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));
        scroll.setVisibility(View.GONE);

        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setBackgroundColor(0xFF0C0A08);
        box.setPadding(dp(24), dp(28), dp(24), dp(24));

        TextView title = new TextView(this);
        title.setText("firefly网盘");
        title.setTextColor(0xFFFFB020);
        title.setTextSize(22);
        title.setTypeface(null, android.graphics.Typeface.BOLD);
        box.addView(title);

        TextView hint = new TextView(this);
        hint.setText("请选择或填写服务端地址：\n· 同一 Wi-Fi 下可点击「搜索局域网服务器」自动发现（不需要 Tailscale）\n· 也可以直接填写外网 IP / 域名或局域网地址\n· 已安装 Tailscale 时可使用下方的 Tailscale 地址（可选）");
        hint.setTextColor(0xFFA2967F);
        hint.setTextSize(13);
        hint.setLineSpacing(dp(2), 1f);
        hint.setPadding(0, dp(10), 0, dp(14));
        box.addView(hint);

        urlGroup = new RadioGroup(this);
        urlGroup.setOrientation(RadioGroup.VERTICAL);
        optTailscale = buildOption("选项 1 · Tailscale 地址（可选）\n" + URL_TAILSCALE);
        optTailscale.setId(View.generateViewId());
        optLan = buildOption("选项 2 · 局域网地址（同一 Wi-Fi）\n" + URL_LAN);
        optLan.setId(View.generateViewId());
        optionUrls.put(optTailscale.getId(), URL_TAILSCALE);
        optionUrls.put(optLan.getId(), URL_LAN);
        urlGroup.addView(optTailscale);
        urlGroup.addView(optLan);

        optCustom = buildOption("自定义地址（外网 IP / 域名 / 内网 IP）");
        optCustom.setId(View.generateViewId());
        urlGroup.addView(optCustom);

        customInput = new EditText(this);
        customInput.setHint("例如 203.0.113.5:8080 或 nas.example.com:8080");
        customInput.setHintTextColor(0xFF6D6352);
        customInput.setTextColor(0xFFF4EBDB);
        customInput.setTextSize(14);
        customInput.setSingleLine(true);
        customInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        customInput.setBackgroundColor(0xFF1F1A13);
        customInput.setPadding(dp(12), dp(12), dp(12), dp(12));
        LinearLayout.LayoutParams inputLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        inputLp.leftMargin = dp(14);
        inputLp.rightMargin = dp(14);
        inputLp.bottomMargin = dp(12);
        customInput.setLayoutParams(inputLp);
        customInput.addTextChangedListener(new TextWatcher() {
            @Override
            public void beforeTextChanged(CharSequence s, int start, int count, int after) { }

            @Override
            public void onTextChanged(CharSequence s, int start, int before, int count) { }

            @Override
            public void afterTextChanged(Editable s) {
                if (suppressCustomCheck || TextUtils.isEmpty(s)) return;
                if (urlGroup.getCheckedRadioButtonId() != optCustom.getId()) {
                    urlGroup.check(optCustom.getId());
                }
            }
        });
        urlGroup.addView(customInput);
        box.addView(urlGroup);

        searchButton = new Button(this);
        searchButton.setText("搜索局域网服务器");
        searchButton.setAllCaps(false);
        searchButton.setBackgroundColor(0xFF2B2114);
        searchButton.setTextColor(0xFFFFD58C);
        searchButton.setOnClickListener(v -> startDiscovery());
        LinearLayout.LayoutParams searchLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        searchLp.bottomMargin = dp(4);
        searchButton.setLayoutParams(searchLp);
        box.addView(searchButton);

        statusText = new TextView(this);
        statusText.setTextColor(0xFFFF8A80);
        statusText.setTextSize(13);
        statusText.setLineSpacing(dp(3), 1f);
        statusText.setPadding(0, dp(10), 0, dp(10));
        box.addView(statusText);

        connectBtn = new Button(this);
        connectBtn.setText("连接并进入网盘");
        connectBtn.setAllCaps(false);
        connectBtn.setBackgroundColor(0xFFFFB020);
        connectBtn.setTextColor(0xFF231604);
        connectBtn.setOnClickListener(v -> {
            String url = selectedUrl();
            if (TextUtils.isEmpty(url)) {
                setStatus("请先选择一个地址，或填写正确的自定义地址（例如 203.0.113.5:8080）", true);
                return;
            }
            getSharedPreferences("firefly", MODE_PRIVATE).edit().putString(PREF_KEY_URL, url).apply();
            probeAndLoad(url);
        });
        box.addView(connectBtn);

        // 公网地址：保存在本机（SharedPreferences），离线时也可在此设置；网页设置页与分享链接会复用它。
        TextView pubTitle = new TextView(this);
        pubTitle.setText("公网地址（可选，保存在本机）");
        pubTitle.setTextColor(0xFFFFB020);
        pubTitle.setTextSize(16);
        pubTitle.setTypeface(null, android.graphics.Typeface.BOLD);
        pubTitle.setPadding(0, dp(22), 0, 0);
        box.addView(pubTitle);

        TextView pubHint = new TextView(this);
        pubHint.setText("填写一次后保存在本机，不需要重复填写；分享链接和网页设置页会自动使用它。没有连接服务器时也可以在这里修改。");
        pubHint.setTextColor(0xFFA2967F);
        pubHint.setTextSize(13);
        pubHint.setLineSpacing(dp(2), 1f);
        pubHint.setPadding(0, dp(8), 0, dp(10));
        box.addView(pubHint);

        publicInput = new EditText(this);
        publicInput.setHint("例如 https://nas.example.com 或 http://203.0.113.5:8080");
        publicInput.setHintTextColor(0xFF6D6352);
        publicInput.setTextColor(0xFFF4EBDB);
        publicInput.setTextSize(14);
        publicInput.setSingleLine(true);
        publicInput.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        publicInput.setBackgroundColor(0xFF1F1A13);
        publicInput.setPadding(dp(12), dp(12), dp(12), dp(12));
        LinearLayout.LayoutParams pubLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        pubLp.bottomMargin = dp(8);
        publicInput.setLayoutParams(pubLp);
        box.addView(publicInput);

        savePublicBtn = new Button(this);
        savePublicBtn.setText("保存公网地址");
        savePublicBtn.setAllCaps(false);
        savePublicBtn.setBackgroundColor(0xFF2B2114);
        savePublicBtn.setTextColor(0xFFFFD58C);
        savePublicBtn.setOnClickListener(v -> {
            String raw = publicInput.getText().toString().trim();
            String norm = normalizePublicUrl(raw);
            if (!raw.isEmpty() && norm.isEmpty()) {
                Toast.makeText(MainActivity.this, "公网地址格式不正确，例如 https://nas.example.com 或 http://203.0.113.5:8080", Toast.LENGTH_LONG).show();
                return;
            }
            getSharedPreferences("firefly", MODE_PRIVATE).edit().putString(PREF_KEY_PUBLIC, norm).apply();
            publicInput.setText(norm);
            Toast.makeText(MainActivity.this, norm.isEmpty() ? "已清除公网地址" : "公网地址已保存：" + norm, Toast.LENGTH_SHORT).show();
        });
        box.addView(savePublicBtn);

        Button clear = new Button(this);
        clear.setText("清理应用内缓存并退出");
        clear.setAllCaps(false);
        clear.setBackgroundColor(0xFF241D14);
        clear.setTextColor(0xFFFFD58C);
        clear.setOnClickListener(v -> {
            clearAppCache();
            finish();
        });
        box.addView(clear, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT, LinearLayout.LayoutParams.WRAP_CONTENT));

        scroll.addView(box);
        return scroll;
    }

    private RadioButton buildOption(String label) {
        RadioButton rb = new RadioButton(this);
        rb.setText(label);
        rb.setTextSize(15);
        rb.setTextColor(0xFFF4EBDB);
        rb.setButtonTintList(ColorStateList.valueOf(0xFFFFB020));
        rb.setBackgroundColor(0xFF1F1A13);
        rb.setPadding(dp(12), dp(12), dp(12), dp(12));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.bottomMargin = dp(10);
        rb.setLayoutParams(lp);
        return rb;
    }

    private String selectedUrl() {
        int id = urlGroup.getCheckedRadioButtonId();
        if (id == optCustom.getId()) {
            return normalizeServerUrl(customInput.getText().toString());
        }
        String url = optionUrls.get(id);
        return url == null ? "" : url;
    }

    private void showOverlay(String message) {
        String saved = getSharedPreferences("firefly", MODE_PRIVATE).getString(PREF_KEY_URL, "");
        suppressCustomCheck = true;
        try {
            if (URL_TAILSCALE.equals(saved)) {
                customInput.setText("");
                urlGroup.check(optTailscale.getId());
            } else if (URL_LAN.equals(saved)) {
                customInput.setText("");
                urlGroup.check(optLan.getId());
            } else if (!TextUtils.isEmpty(saved)) {
                customInput.setText(saved);
                urlGroup.check(optCustom.getId());
            } else {
                customInput.setText("");
                urlGroup.check(optTailscale.getId());
            }
        } finally {
            suppressCustomCheck = false;
        }
        if (publicInput != null) {
            String pub = getSharedPreferences("firefly", MODE_PRIVATE).getString(PREF_KEY_PUBLIC, "");
            if (!TextUtils.equals(pub, publicInput.getText().toString())) publicInput.setText(pub);
        }
        setStatus(message, !TextUtils.isEmpty(message));
        overlay.setVisibility(View.VISIBLE);
    }

    /** Mirrors web/src/publicUrl.js normalizePublicUrl: scheme://host[:port][/path], default http port 8080. */
    private static String normalizePublicUrl(String raw) {
        if (raw == null) return "";
        String s = raw.trim();
        if (s.isEmpty()) return "";
        String lower = s.toLowerCase();
        if (!lower.startsWith("http://") && !lower.startsWith("https://")) {
            if (s.matches("^[a-zA-Z][a-zA-Z0-9+.\\-]*://.*")) return "";
            s = "http://" + s;
        }
        try {
            java.net.URI u = new java.net.URI(s);
            String scheme = u.getScheme() == null ? "" : u.getScheme().toLowerCase();
            if (!scheme.equals("http") && !scheme.equals("https")) return "";
            String host = u.getHost();
            if (host == null || host.isEmpty()) return "";
            int port = u.getPort();
            if (port == -1 && scheme.equals("http")) port = 8080;
            if (port != -1 && (port <= 0 || port > 65535)) return "";
            String path = u.getPath() == null ? "" : u.getPath();
            while (path.endsWith("/")) path = path.substring(0, path.length() - 1);
            String h = host.contains(":") ? "[" + host + "]" : host;
            boolean omitPort = port == -1 || (scheme.equals("http") && port == 80) || (scheme.equals("https") && port == 443);
            return scheme + "://" + h + (omitPort ? "" : ":" + port) + path;
        } catch (Exception e) {
            return "";
        }
    }

    private void setStatus(String message, boolean error) {
        statusText.setTextColor(error ? 0xFFFF8A80 : 0xFFFFD58C);
        statusText.setText(message == null ? "" : message);
    }

    /** Accepts 203.0.113.5:8080, nas.example.com or a full URL; returns scheme://host[:port]. */
    private static String normalizeServerUrl(String raw) {
        if (raw == null) return "";
        String s = raw.trim();
        if (s.isEmpty()) return "";
        String lower = s.toLowerCase();
        if (!lower.startsWith("http://") && !lower.startsWith("https://")) {
            if (s.contains("://")) return "";
            s = "http://" + s;
        }
        try {
            java.net.URI u = new java.net.URI(s);
            String scheme = u.getScheme() == null ? "" : u.getScheme().toLowerCase();
            if (!scheme.equals("http") && !scheme.equals("https")) return "";
            String host = u.getHost();
            if (host == null || host.isEmpty()) return "";
            int port = u.getPort();
            if (port == -1) port = scheme.equals("https") ? 443 : 8080;
            if (port <= 0 || port > 65535) return "";
            String h = host.contains(":") ? "[" + host + "]" : host;
            if (scheme.equals("https") && port == 443) return "https://" + h;
            return scheme + "://" + h + ":" + port;
        } catch (Exception e) {
            return "";
        }
    }

    private boolean isPrivateHost(String url) {
        try {
            String host = new java.net.URI(url).getHost();
            if (host == null) return false;
            if (host.equals("localhost")) return true;
            String[] parts = host.split("\\.");
            if (parts.length != 4) return false;
            int a = Integer.parseInt(parts[0]);
            int b = Integer.parseInt(parts[1]);
            return a == 10 || (a == 192 && b == 168) || (a == 172 && b >= 16 && b <= 31)
                    || (a == 100 && b >= 64 && b <= 127);
        } catch (Exception e) {
            return false;
        }
    }

    private String buildErrorText(String url, String reason) {
        String tip;
        if (URL_TAILSCALE.equals(url)) {
            tip = "请确认手机 Tailscale 已开启并登录同一账号；不使用 Tailscale 时，可填写外网 IP / 域名或点击「搜索局域网服务器」；同时确认服务器已启动、防火墙已放行 8080 端口。";
        } else if (isPrivateHost(url)) {
            tip = "请确认手机与服务器连接在同一 Wi-Fi / 路由器下，且服务器上的 firefly 已启动、电脑防火墙已放行 8080 端口。";
        } else {
            tip = "请确认服务器已启动、公网地址和端口填写正确，且路由器端口转发 / 防火墙已放行 8080 端口。";
        }
        return "无法连接服务器（" + reason + "）\n" + url + "\n" + tip;
    }

    /** Broadcasts a discovery probe on the current LAN and lists the discovered servers. */
    private void startDiscovery() {
        if (discovering) return;
        discovering = true;
        if (searchButton != null) searchButton.setEnabled(false);
        setStatus("正在搜索局域网服务器…", false);
        new Thread(() -> {
            final List<Discovery.Server> servers = Discovery.discover(1800);
            runOnUiThread(() -> {
                discovering = false;
                if (isFinishing() || isDestroyed()) return;
                if (searchButton != null) searchButton.setEnabled(true);
                if (servers.isEmpty()) {
                    setStatus("未发现局域网服务器：请确认与服务器连接在同一 Wi-Fi / 路由器，且服务器正在运行、电脑防火墙已放行 UDP 8097。也可以手动填写地址。", true);
                    return;
                }
                for (RadioButton rb : discoveredButtons) {
                    urlGroup.removeView(rb);
                    optionUrls.remove(rb.getId());
                }
                discoveredButtons.clear();
                int insertAt = urlGroup.indexOfChild(optLan) + 1;
                for (Discovery.Server s : servers) {
                    RadioButton rb = buildOption("局域网发现 · " + s.name + "\n" + s.url);
                    rb.setId(View.generateViewId());
                    urlGroup.addView(rb, insertAt++);
                    optionUrls.put(rb.getId(), s.url);
                    discoveredButtons.add(rb);
                }
                suppressCustomCheck = true;
                try {
                    customInput.setText("");
                } finally {
                    suppressCustomCheck = false;
                }
                urlGroup.check(discoveredButtons.get(0).getId());
                setStatus("发现 " + servers.size() + " 台局域网服务器，已自动选中。点击「连接并进入网盘」即可连接。", false);
            });
        }).start();
    }

    private String describeError(android.webkit.WebResourceError error) {
        if (error == null) return "网络错误";
        switch (error.getErrorCode()) {
            case WebViewClient.ERROR_TIMEOUT:
                return "连接超时";
            case WebViewClient.ERROR_CONNECT:
                return "无法建立连接";
            case WebViewClient.ERROR_HOST_LOOKUP:
                return "无法解析地址";
            case WebViewClient.ERROR_FAILED_SSL_HANDSHAKE:
                return "安全连接失败";
            default:
                return "网络错误";
        }
    }

    /**
     * Quick TCP/HTTP reachability probe with a short timeout so a dead address fails in a few
     * seconds with a clear message instead of showing a blank white WebView for half a minute.
     * Returns null when the server answered, otherwise a short Chinese reason.
     */
    private String probeServer(String baseUrl) {
        HttpURLConnection conn = null;
        try {
            conn = (HttpURLConnection) new URL(baseUrl + "/").openConnection();
            conn.setConnectTimeout(4000);
            conn.setReadTimeout(4000);
            conn.setInstanceFollowRedirects(false);
            conn.setRequestMethod("GET");
            conn.setRequestProperty("Connection", "close");
            int code = conn.getResponseCode();
            return code > 0 ? null : "无响应";
        } catch (java.net.SocketTimeoutException e) {
            return "连接超时";
        } catch (java.net.ConnectException e) {
            return "无法建立连接";
        } catch (java.net.UnknownHostException e) {
            return "无法解析地址";
        } catch (Exception e) {
            return "网络错误";
        } finally {
            if (conn != null) conn.disconnect();
        }
    }

    private void probeAndLoad(String url) {
        if (probing) return;
        probing = true;
        if (connectBtn != null) connectBtn.setEnabled(false);
        overlay.setVisibility(View.VISIBLE);
        setStatus("正在连接 " + url + " …", false);
        new Thread(() -> {
            final String err = probeServer(url);
            runOnUiThread(() -> {
                probing = false;
                if (connectBtn != null) connectBtn.setEnabled(true);
                if (isFinishing() || isDestroyed()) return;
                if (err == null) {
                    overlay.setVisibility(View.GONE);
                    webView.loadUrl(url);
                } else {
                    setStatus(buildErrorText(url, err), true);
                    overlay.setVisibility(View.VISIBLE);
                }
            });
        }).start();
    }

    private void clearAppCache() {
        try {
            webView.clearCache(true);
            webView.clearFormData();
            WebStorage.getInstance().deleteAllData();
        } catch (Exception ignored) { }
    }

    private void registerDownloadReceiver() {
        downloadReceiver = new BroadcastReceiver() {
            @Override
            public void onReceive(Context context, Intent intent) {
                Toast.makeText(MainActivity.this, "下载完成，可在通知栏中打开文件", Toast.LENGTH_SHORT).show();
            }
        };
        IntentFilter filter = new IntentFilter(DownloadManager.ACTION_DOWNLOAD_COMPLETE);
        try {
            if (Build.VERSION.SDK_INT >= 33) {
                registerReceiver(downloadReceiver, filter, Context.RECEIVER_EXPORTED);
            } else {
                registerReceiver(downloadReceiver, filter);
            }
        } catch (Exception ignored) { }
    }

    /** Fetch the file with the WebView cookie into cache/share and open the system share sheet. */
    private void prepareShare(String url, String name, String mime, String cookie) {
        HttpURLConnection conn = null;
        try {
            File dir = ShareFileProvider.shareDir(this);
            File[] old = dir.listFiles();
            if (old != null) {
                for (File f : old) {
                    if (!f.delete()) f.deleteOnExit();
                }
            }
            final String safe = safeName(TextUtils.isEmpty(name) ? "firefly-share" : name);
            File out = new File(dir, safe);

            conn = (HttpURLConnection) new URL(url).openConnection();
            if (!TextUtils.isEmpty(cookie)) conn.setRequestProperty("Cookie", cookie);
            conn.setRequestProperty("User-Agent", webView.getSettings().getUserAgentString());
            conn.setConnectTimeout(15000);
            conn.setReadTimeout(60000);
            int code = conn.getResponseCode();
            if (code / 100 != 2) throw new java.io.IOException("HTTP " + code);
            try (InputStream in = conn.getInputStream(); FileOutputStream fo = new FileOutputStream(out)) {
                byte[] buf = new byte[64 * 1024];
                int n;
                while ((n = in.read(buf)) > 0) fo.write(buf, 0, n);
            }

            final Uri uri = ShareFileProvider.uriFor(safe);
            final String type = TextUtils.isEmpty(mime) ? ShareFileProvider.mimeOf(safe) : mime;
            runOnUiThread(() -> {
                try {
                    Intent send = new Intent(Intent.ACTION_SEND);
                    send.setType(type);
                    send.putExtra(Intent.EXTRA_STREAM, uri);
                    send.putExtra(Intent.EXTRA_SUBJECT, safe);
                    send.setClipData(ClipData.newUri(getContentResolver(), safe, uri));
                    send.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                    Intent chooser = Intent.createChooser(send, "发送到其他应用");
                    chooser.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                    startActivity(chooser);
                } catch (Exception e) {
                    Toast.makeText(MainActivity.this, "无法打开分享面板：" + e.getMessage(), Toast.LENGTH_LONG).show();
                }
            });
        } catch (Exception e) {
            runOnUiThread(() -> Toast.makeText(MainActivity.this, "准备分享失败：" + e.getMessage(), Toast.LENGTH_LONG).show());
        } finally {
            if (conn != null) conn.disconnect();
        }
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode != REQ_FILE_CHOOSER || filePathCallback == null) return;
        Uri[] results = null;
        if (resultCode == RESULT_OK && data != null) {
            if (data.getClipData() != null) {
                int n = data.getClipData().getItemCount();
                results = new Uri[n];
                for (int i = 0; i < n; i++) results[i] = data.getClipData().getItemAt(i).getUri();
            } else if (data.getData() != null) {
                results = new Uri[]{data.getData()};
            }
        }
        filePathCallback.onReceiveValue(results);
        filePathCallback = null;
    }

    @Override
    public void onBackPressed() {
        if (overlay.getVisibility() == View.VISIBLE) {
            String cur = webView.getUrl();
            if (TextUtils.isEmpty(cur) || "about:blank".equals(cur)) {
                // Nothing loaded yet: back exits the app instead of revealing a blank page.
                super.onBackPressed();
            } else {
                overlay.setVisibility(View.GONE);
            }
            return;
        }
        // Let the web app handle back first: close open menus/preview, or go up to
        // the parent folder when browsing a sub-folder. If the page does not consume
        // the press (root folder / other tabs), double press within 2s exits the app.
        if (webView == null) {
            super.onBackPressed();
            return;
        }
        webView.evaluateJavascript("(window.__fireflyBack ? window.__fireflyBack() : false)", value -> {
            if ("true".equals(value)) {
                lastBackAt = 0;
                return;
            }
            if (isFinishing() || isDestroyed()) return;
            long now = System.currentTimeMillis();
            if (now - lastBackAt < 2000) {
                lastBackAt = 0;
                finish();
            } else {
                lastBackAt = now;
                Toast.makeText(MainActivity.this, "再按一次退出 firefly网盘", Toast.LENGTH_SHORT).show();
            }
        });
    }

    @Override
    protected void onDestroy() {
        if (downloadReceiver != null) {
            try {
                unregisterReceiver(downloadReceiver);
            } catch (Exception ignored) { }
            downloadReceiver = null;
        }
        clearAppCache();
        webView.destroy();
        super.onDestroy();
    }

    private int dp(int v) {
        return (int) (v * getResources().getDisplayMetrics().density + 0.5f);
    }
}
