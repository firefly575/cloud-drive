package cn.firefly.launcher;

import android.app.Activity;
import android.app.DownloadManager;
import android.content.BroadcastReceiver;
import android.content.ClipData;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.content.res.Configuration;
import android.content.res.ColorStateList;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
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
    private static final String PREF_KEY_TS = "tailscale_url";
    private static final String PREF_KEY_LAN = "lan_url";
    private static final String PREF_KEY_MODE = "connect_mode";

    private boolean nightMode;
    private int colorBg;
    private int colorPanel;
    private int colorField;
    private int colorFieldStroke;
    private int colorAccent;
    private int colorAccentInk;
    private int colorText;
    private int colorMuted;
    private int colorSoftText;
    private int colorHint;
    private int colorSelectedBg;
    private int colorError;
    private int colorStatus;

    private WebView webView;
    private View overlay;
    private EditText tailscaleInput;
    private EditText publicInput;
    private Button searchButton;
    private LinearLayout lanList;
    private Button lanConnectBtn;
    private final List<TextView> lanItemViews = new ArrayList<>();
    private final List<String> lanItemUrls = new ArrayList<>();
    private final List<Button> connectButtons = new ArrayList<>();
    private String selectedLanUrl = "";
    private volatile boolean discovering = false;
    private TextView statusText;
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
        applyTheme();
        configureSystemBars();

        FrameLayout root = new FrameLayout(this);
        root.setBackgroundColor(colorBg);

        webView = new WebView(this);
        webView.setBackgroundColor(colorBg);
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

    /** Follows the system theme: black base in dark mode, white base in light mode; blue accents. */
    private void applyTheme() {
        int mode = getResources().getConfiguration().uiMode & Configuration.UI_MODE_NIGHT_MASK;
        nightMode = mode == Configuration.UI_MODE_NIGHT_YES;
        if (nightMode) {
            colorBg = 0xFF000000;
            colorPanel = 0xFF121214;
            colorField = 0xFF1A1B1E;
            colorFieldStroke = 0xFF33363C;
            colorAccent = 0xFF3FC5FF;
            colorAccentInk = 0xFF04222E;
            colorText = 0xFFF2F2F2;
            colorMuted = 0xFF8E8E93;
            colorSoftText = 0xFF8CD8FF;
            colorHint = 0xFF6E7075;
            colorSelectedBg = 0xFF0E2F3F;
            colorError = 0xFFFF9AA2;
            colorStatus = 0xFF8CD8FF;
        } else {
            colorBg = 0xFFFFFFFF;
            colorPanel = 0xFFF3F5F8;
            colorField = 0xFFFFFFFF;
            colorFieldStroke = 0xFFCBD3DC;
            colorAccent = 0xFF0078D4;
            colorAccentInk = 0xFFFFFFFF;
            colorText = 0xFF17181A;
            colorMuted = 0xFF737980;
            colorSoftText = 0xFF0067B8;
            colorHint = 0xFF9AA0A6;
            colorSelectedBg = 0xFFE3F2FD;
            colorError = 0xFFD13438;
            colorStatus = 0xFF0067B8;
        }
    }

    /** System bar colors matching black (dark mode) or white (light mode) base. */
    private void configureSystemBars() {
        Window w = getWindow();
        w.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS);
        w.setStatusBarColor(colorBg);
        w.setNavigationBarColor(colorBg);
        if (Build.VERSION.SDK_INT >= 29) {
            w.setStatusBarContrastEnforced(false);
            w.setNavigationBarContrastEnforced(false);
        }
        int flags = 0;
        if (!nightMode) {
            flags |= View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR;
            if (Build.VERSION.SDK_INT >= 26) flags |= View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR;
        }
        w.getDecorView().setSystemUiVisibility(flags);
    }

    private ProgressBar buildProgressBar() {
        ProgressBar pb = new ProgressBar(this, null, android.R.attr.progressBarStyleHorizontal);
        pb.setMax(100);
        pb.setProgress(0);
        pb.setProgressTintList(ColorStateList.valueOf(colorAccent));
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
                SharedPreferences sp = prefs();
                org.json.JSONObject root = new org.json.JSONObject();
                root.put("current", sp.getString(PREF_KEY_URL, ""));
                org.json.JSONArray arr = new org.json.JSONArray();
                String ts = sp.getString(PREF_KEY_TS, "");
                if (!TextUtils.isEmpty(ts)) {
                    org.json.JSONObject o = new org.json.JSONObject();
                    o.put("label", "Tailscale 地址");
                    o.put("url", ts);
                    o.put("desc", "保存在本机的 Tailscale 地址");
                    arr.put(o);
                }
                String pub = sp.getString(PREF_KEY_PUBLIC, "");
                if (!TextUtils.isEmpty(pub)) {
                    org.json.JSONObject o = new org.json.JSONObject();
                    o.put("label", "公网地址");
                    o.put("url", normalizeServerUrl(pub));
                    o.put("desc", "保存在本机的公网地址 / 域名");
                    arr.put(o);
                }
                String lan = sp.getString(PREF_KEY_LAN, "");
                if (!TextUtils.isEmpty(lan)) {
                    org.json.JSONObject o = new org.json.JSONObject();
                    o.put("label", "局域网地址");
                    o.put("url", lan);
                    o.put("desc", "上次使用的局域网服务器");
                    arr.put(o);
                }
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
            return Discovery.toJson(Discovery.discover(MainActivity.this, 1800));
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

        @JavascriptInterface
        public String getTailscaleUrl() {
            return prefs().getString(PREF_KEY_TS, "");
        }

        @JavascriptInterface
        public void setTailscaleUrl(String url) {
            String raw = url == null ? "" : url.trim();
            if (TextUtils.isEmpty(raw)) {
                prefs().edit().remove(PREF_KEY_TS).apply();
                return;
            }
            String norm = normalizeServerUrl(raw);
            if (!TextUtils.isEmpty(norm)) prefs().edit().putString(PREF_KEY_TS, norm).apply();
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

    private GradientDrawable roundedBg(int color, int radiusDp) {
        GradientDrawable d = new GradientDrawable();
        d.setShape(GradientDrawable.RECTANGLE);
        d.setColor(color);
        d.setCornerRadius(dp(radiusDp));
        return d;
    }

    private GradientDrawable inputBg() {
        GradientDrawable d = roundedBg(colorField, 8);
        d.setStroke(dp(1), colorFieldStroke);
        return d;
    }

    private TextView makeHint(String text, int topDp) {
        TextView v = new TextView(this);
        v.setText(text);
        v.setTextColor(colorMuted);
        v.setTextSize(12.5f);
        v.setPadding(0, dp(topDp), 0, 0);
        return v;
    }

    private LinearLayout makeSection(LinearLayout parent, String titleText) {
        LinearLayout card = new LinearLayout(this);
        card.setOrientation(LinearLayout.VERTICAL);
        card.setBackground(roundedBg(colorPanel, 12));
        card.setPadding(dp(16), dp(14), dp(16), dp(16));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.bottomMargin = dp(12);
        card.setLayoutParams(lp);

        TextView title = new TextView(this);
        title.setText(titleText);
        title.setTextColor(colorText);
        title.setTextSize(16);
        title.setTypeface(null, Typeface.BOLD);
        card.addView(title);
        parent.addView(card);
        return card;
    }

    private EditText makeInput(String hint, int topMarginDp) {
        EditText e = new EditText(this);
        e.setHint(hint);
        e.setHintTextColor(colorHint);
        e.setTextColor(colorText);
        e.setTextSize(14);
        e.setSingleLine(true);
        e.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        e.setBackground(inputBg());
        e.setPadding(dp(12), dp(12), dp(12), dp(12));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(topMarginDp);
        e.setLayoutParams(lp);
        return e;
    }

    private Button makeButton(String text, boolean primary, int topMarginDp) {
        Button b = new Button(this);
        b.setText(text);
        b.setAllCaps(false);
        b.setTextSize(14);
        b.setTypeface(null, Typeface.BOLD);
        if (primary) {
            b.setBackground(roundedBg(colorAccent, 8));
            b.setTextColor(colorAccentInk);
        } else {
            GradientDrawable g = roundedBg(colorField, 8);
            g.setStroke(dp(1), colorFieldStroke);
            b.setBackground(g);
            b.setTextColor(colorSoftText);
        }
        b.setStateListAnimator(null);
        b.setElevation(0);
        b.setPadding(dp(12), dp(8), dp(12), dp(8));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.topMargin = dp(topMarginDp);
        b.setLayoutParams(lp);
        return b;
    }

    private View buildOverlay() {
        ScrollView scroll = new ScrollView(this);
        scroll.setBackgroundColor(colorBg);
        scroll.setFillViewport(true);
        scroll.setLayoutParams(new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT));
        scroll.setVisibility(View.GONE);

        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setBackgroundColor(colorBg);
        box.setPadding(dp(20), dp(28), dp(20), dp(24));

        TextView title = new TextView(this);
        title.setText("firefly 网盘");
        title.setTextColor(colorAccent);
        title.setTextSize(24);
        title.setTypeface(null, Typeface.BOLD);
        box.addView(title);

        TextView subtitle = new TextView(this);
        subtitle.setText("选择一种方式连接你的服务器");
        subtitle.setTextColor(colorMuted);
        subtitle.setTextSize(13.5f);
        subtitle.setPadding(0, dp(6), 0, dp(14));
        box.addView(subtitle);

        statusText = new TextView(this);
        statusText.setTextColor(colorStatus);
        statusText.setTextSize(13f);
        statusText.setLineSpacing(dp(3), 1f);
        statusText.setPadding(0, 0, 0, dp(10));
        statusText.setVisibility(View.GONE);
        box.addView(statusText);

        // 1. Tailscale
        LinearLayout tsBox = makeSection(box, "Tailscale");
        tsBox.addView(makeHint("填写电脑的 Tailscale 地址，填入后会记住", 6));
        tailscaleInput = makeInput("例如 100.x.x.x:8080", 10);
        tsBox.addView(tailscaleInput);
        tailscaleInput.setOnFocusChangeListener((v, hasFocus) -> { if (!hasFocus) saveTailscaleValue(); });
        Button tsBtn = makeButton("连接", true, 12);
        tsBox.addView(tsBtn);
        connectButtons.add(tsBtn);
        tsBtn.setOnClickListener(v -> connectViaTailscale());

        // 2. LAN search
        LinearLayout lanBox = makeSection(box, "内网搜索");
        lanBox.addView(makeHint("搜索同一 Wi-Fi 下的服务器，点击下面的地址可选择", 6));
        searchButton = makeButton("搜索局域网服务器", false, 10);
        lanBox.addView(searchButton);
        searchButton.setOnClickListener(v -> startDiscovery());
        lanList = new LinearLayout(this);
        lanList.setOrientation(LinearLayout.VERTICAL);
        LinearLayout.LayoutParams listLp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        listLp.topMargin = dp(10);
        lanBox.addView(lanList, listLp);
        lanConnectBtn = makeButton("连接所选服务器", true, 4);
        lanBox.addView(lanConnectBtn);
        connectButtons.add(lanConnectBtn);
        lanConnectBtn.setOnClickListener(v -> connectViaLan());

        // 3. Public / custom
        LinearLayout pubBox = makeSection(box, "公网 / 自定义");
        pubBox.addView(makeHint("填写公网 IP 或域名，地址后面要带端口 8080", 6));
        publicInput = makeInput("例如 203.0.113.5:8080 或 nas.example.com:8080", 10);
        pubBox.addView(publicInput);
        publicInput.setOnFocusChangeListener((v, hasFocus) -> { if (!hasFocus) savePublicValue(); });
        Button pubBtn = makeButton("连接", true, 12);
        pubBox.addView(pubBtn);
        connectButtons.add(pubBtn);
        pubBtn.setOnClickListener(v -> connectViaPublic());

        Button clear = makeButton("清理应用内缓存并退出", false, 4);
        clear.setOnClickListener(v -> {
            clearAppCache();
            finish();
        });
        box.addView(clear);

        scroll.addView(box);
        return scroll;
    }

    private SharedPreferences prefs() {
        return getSharedPreferences("firefly", MODE_PRIVATE);
    }

    private void saveTailscaleValue() {
        if (tailscaleInput == null) return;
        String raw = tailscaleInput.getText().toString().trim();
        if (raw.isEmpty()) return;
        String norm = normalizeServerUrl(raw);
        if (TextUtils.isEmpty(norm)) return;
        prefs().edit().putString(PREF_KEY_TS, norm).apply();
    }

    private void savePublicValue() {
        if (publicInput == null) return;
        String raw = publicInput.getText().toString().trim();
        if (raw.isEmpty()) return;
        String norm = normalizePublicUrl(raw);
        if (TextUtils.isEmpty(norm)) return;
        prefs().edit().putString(PREF_KEY_PUBLIC, norm).apply();
    }

    private void connectViaTailscale() {
        String raw = tailscaleInput.getText().toString().trim();
        String url = normalizeServerUrl(raw);
        if (TextUtils.isEmpty(url)) {
            setStatus("请填写正确的 Tailscale 地址，例如 100.x.x.x:8080", true);
            return;
        }
        tailscaleInput.setText(url);
        prefs().edit()
                .putString(PREF_KEY_TS, url)
                .putString(PREF_KEY_URL, url)
                .putString(PREF_KEY_MODE, "tailscale")
                .apply();
        probeAndLoad(url);
    }

    private void connectViaPublic() {
        String raw = publicInput.getText().toString().trim();
        String url = normalizeServerUrl(raw);
        if (TextUtils.isEmpty(url)) {
            setStatus("请填写正确的公网地址或域名，例如 203.0.113.5:8080 或 nas.example.com:8080", true);
            return;
        }
        String pub = normalizePublicUrl(raw);
        SharedPreferences.Editor ed = prefs().edit()
                .putString(PREF_KEY_URL, url)
                .putString(PREF_KEY_MODE, "public");
        if (!TextUtils.isEmpty(pub)) ed.putString(PREF_KEY_PUBLIC, pub);
        ed.apply();
        publicInput.setText(TextUtils.isEmpty(pub) ? url : pub);
        probeAndLoad(url);
    }

    private void connectViaLan() {
        if (TextUtils.isEmpty(selectedLanUrl)) {
            setStatus("请先搜索并选择一个局域网服务器", true);
            return;
        }
        String url = normalizeServerUrl(selectedLanUrl);
        if (TextUtils.isEmpty(url)) {
            setStatus("所选服务器地址无效，请重新搜索", true);
            return;
        }
        prefs().edit()
                .putString(PREF_KEY_LAN, url)
                .putString(PREF_KEY_URL, url)
                .putString(PREF_KEY_MODE, "lan")
                .apply();
        probeAndLoad(url);
    }

    private void renderLanItems(List<Discovery.Server> servers) {
        if (lanList == null) return;
        lanList.removeAllViews();
        lanItemViews.clear();
        lanItemUrls.clear();
        if (servers != null) {
            for (Discovery.Server s : servers) {
                addLanRow("局域网发现 · " + s.name, s.url);
            }
        }
        if (lanItemUrls.isEmpty()) {
            String last = prefs().getString(PREF_KEY_LAN, "");
            if (!TextUtils.isEmpty(last)) {
                addLanRow("上次使用的服务器", last);
            } else {
                TextView empty = new TextView(this);
                empty.setText("还没有搜索");
                empty.setTextColor(colorMuted);
                empty.setTextSize(12.5f);
                empty.setPadding(0, dp(2), 0, dp(2));
                lanList.addView(empty);
            }
        }
        boolean found = false;
        for (String u : lanItemUrls) {
            if (u.equals(selectedLanUrl)) {
                found = true;
                break;
            }
        }
        if (!found) selectedLanUrl = lanItemUrls.isEmpty() ? "" : lanItemUrls.get(0);
        updateLanSelection();
    }

    private void addLanRow(String name, String url) {
        TextView row = new TextView(this);
        row.setText(name + "\n" + url);
        row.setTextColor(colorText);
        row.setTextSize(13.5f);
        row.setLineSpacing(dp(2), 1f);
        row.setPadding(dp(12), dp(10), dp(12), dp(10));
        row.setBackground(roundedBg(colorField, 8));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT);
        lp.bottomMargin = dp(8);
        row.setLayoutParams(lp);
        row.setTag(url);
        row.setOnClickListener(v -> {
            selectedLanUrl = url;
            updateLanSelection();
        });
        lanList.addView(row);
        lanItemViews.add(row);
        lanItemUrls.add(url);
    }

    private void updateLanSelection() {
        for (int i = 0; i < lanItemViews.size(); i++) {
            boolean sel = lanItemUrls.get(i).equals(selectedLanUrl);
            TextView row = lanItemViews.get(i);
            GradientDrawable bg = roundedBg(sel ? colorSelectedBg : colorField, 8);
            if (sel) bg.setStroke(dp(1), colorAccent);
            row.setBackground(bg);
            row.setTextColor(sel ? colorSoftText : colorText);
        }
        updateActionButtons();
    }

    private void updateActionButtons() {
        boolean busy = probing;
        for (Button b : connectButtons) b.setEnabled(!busy);
        if (lanConnectBtn != null) lanConnectBtn.setEnabled(!busy && !TextUtils.isEmpty(selectedLanUrl));
        if (searchButton != null) searchButton.setEnabled(!busy && !discovering);
        for (Button b : connectButtons) b.setAlpha(b.isEnabled() ? 1f : 0.45f);
        if (lanConnectBtn != null) lanConnectBtn.setAlpha(lanConnectBtn.isEnabled() ? 1f : 0.45f);
        if (searchButton != null) searchButton.setAlpha(searchButton.isEnabled() ? 1f : 0.45f);
    }

    private void showOverlay(String message) {
        SharedPreferences sp = prefs();
        String saved = sp.getString(PREF_KEY_URL, "");
        String mode = sp.getString(PREF_KEY_MODE, "");
        String ts = sp.getString(PREF_KEY_TS, "");
        String pub = sp.getString(PREF_KEY_PUBLIC, "");
        String lan = sp.getString(PREF_KEY_LAN, "");
        if (TextUtils.isEmpty(ts) && !TextUtils.isEmpty(saved)
                && ("tailscale".equals(mode) || (TextUtils.isEmpty(mode) && isTailscaleHost(saved)))) {
            ts = saved;
        }
        if (TextUtils.isEmpty(pub) && !TextUtils.isEmpty(saved)
                && ("public".equals(mode) || (TextUtils.isEmpty(mode) && !isTailscaleHost(saved)
                && !saved.startsWith("http://192.168.") && !saved.startsWith("http://10.")))) {
            pub = saved;
        }
        if (TextUtils.isEmpty(lan) && !TextUtils.isEmpty(saved) && "lan".equals(mode)) {
            lan = saved;
        }
        if (tailscaleInput != null) tailscaleInput.setText(ts);
        if (publicInput != null) publicInput.setText(pub);
        if (lanList != null && lanList.getChildCount() == 0) {
            selectedLanUrl = lan;
            renderLanItems(new ArrayList<>());
        }
        setStatus(message, !TextUtils.isEmpty(message));
        overlay.setVisibility(View.VISIBLE);
        updateActionButtons();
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
        if (statusText == null) return;
        boolean empty = TextUtils.isEmpty(message);
        statusText.setVisibility(empty ? View.GONE : View.VISIBLE);
        statusText.setTextColor(error ? colorError : colorStatus);
        statusText.setText(empty ? "" : message);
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

    private static boolean isTailscaleHost(String url) {
        try {
            String host = new java.net.URI(url).getHost();
            if (host == null) return false;
            String[] parts = host.split("\\.");
            if (parts.length != 4) return false;
            int a = Integer.parseInt(parts[0]);
            int b = Integer.parseInt(parts[1]);
            return a == 100 && b >= 64 && b <= 127;
        } catch (Exception e) {
            return false;
        }
    }

    private String buildErrorText(String url, String reason) {
        String tip;
        if (isTailscaleHost(url)) {
            tip = "请确认手机 Tailscale 已开启并登录同一账号；不使用 Tailscale 时可填写公网地址或使用「内网搜索」；同时确认服务器已启动、防火墙已放行 8080 端口。";
        } else if (isPrivateHost(url)) {
            tip = "请确认手机与服务器连接在同一 Wi-Fi / 路由器下，且服务器上的 firefly 已启动、电脑防火墙已放行 8080 端口。";
        } else {
            tip = "请确认服务器已启动、公网地址和端口填写正确（记得带 8080），且路由器端口转发 / 防火墙已放行 8080 端口。";
        }
        return "无法连接服务器（" + reason + "）\n" + url + "\n" + tip;
    }

    /** Broadcasts a discovery probe on the current LAN and lists the discovered servers. */
    private void startDiscovery() {
        if (discovering || probing) return;
        discovering = true;
        updateActionButtons();
        setStatus("正在搜索局域网服务器…", false);
        new Thread(() -> {
            final List<Discovery.Server> servers = Discovery.discover(MainActivity.this, 1800);
            runOnUiThread(() -> {
                discovering = false;
                if (isFinishing() || isDestroyed()) return;
                renderLanItems(servers);
                if (servers.isEmpty()) {
                    String ip = Discovery.wifiIpv4(MainActivity.this);
                    String where = TextUtils.isEmpty(ip) ? "请先连接 Wi-Fi" : "手机 Wi-Fi IP " + ip;
                    setStatus("未发现局域网服务器（" + where + "）：请确认手机与电脑在同一 Wi-Fi（不是访客网络），电脑防火墙已放行 UDP 8097；仍不行可在下方填写电脑地址。", true);
                } else {
                    setStatus("发现 " + servers.size() + " 台服务器，点击地址选择后连接。", false);
                }
                updateActionButtons();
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
        updateActionButtons();
        overlay.setVisibility(View.VISIBLE);
        setStatus("正在连接 " + url + " …", false);
        new Thread(() -> {
            final String err = probeServer(url);
            runOnUiThread(() -> {
                probing = false;
                if (isFinishing() || isDestroyed()) return;
                updateActionButtons();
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

    @Override
    protected void onPause() {
        super.onPause();
        if (overlay != null && overlay.getVisibility() == View.VISIBLE) {
            saveTailscaleValue();
            savePublicValue();
        }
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
