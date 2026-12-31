package cn.firefly.launcher;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.wifi.WifiManager;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.HttpURLConnection;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.net.URL;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Enumeration;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ExecutorCompletionService;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;

/**
 * LAN discovery client for Firefly servers (UDP broadcast).
 * The server listens on UDP 8097, answers FIREFLY_DISCOVER_V1 with
 * {"app":"firefly","name":"...","port":8080}, and the client builds http://<reply-ip>:<port>.
 */
final class Discovery {
    static final int PORT = 8097;
    static final String MAGIC = "FIREFLY_DISCOVER_V1";

    static final class Server {
        final String name;
        final String url;

        Server(String name, String url) {
            this.name = name;
            this.url = url;
        }
    }

    private Discovery() { }

    static List<Server> discover(int timeoutMs) {
        return discover(null, timeoutMs);
    }

    /**
     * Broadcasts a discovery probe on the active Wi-Fi network and collects replies until
     * timeoutMs elapses. Holds a Wi-Fi multicast lock and pins the socket to Wi-Fi when
     * possible so mobile data or Wi-Fi power saving does not swallow LAN broadcasts.
     */
    static List<Server> discover(Context ctx, int timeoutMs) {
        Map<String, Server> found = new LinkedHashMap<>();
        DatagramSocket sock = null;
        WifiManager.MulticastLock multicastLock = null;
        try {
            if (ctx != null) {
                try {
                    WifiManager wm = (WifiManager) ctx.getApplicationContext()
                            .getSystemService(Context.WIFI_SERVICE);
                    if (wm != null) {
                        multicastLock = wm.createMulticastLock("firefly-discovery");
                        multicastLock.setReferenceCounted(false);
                        multicastLock.acquire();
                    }
                } catch (Exception ignored) { }
            }
            sock = new DatagramSocket();
            sock.setBroadcast(true);
            Network wifi = pickWifiNetwork(ctx);
            if (wifi != null) {
                try {
                    wifi.bindSocket(sock);
                } catch (Exception ignored) { }
            }
            byte[] probe = MAGIC.getBytes("UTF-8");
            List<InetAddress> targets = broadcastTargets(ctx);
            for (int round = 0; round < 3; round++) {
                for (InetAddress t : targets) {
                    try {
                        sock.send(new DatagramPacket(probe, probe.length, t, PORT));
                    } catch (Exception ignored) { }
                }
                if (round < 2) {
                    try {
                        Thread.sleep(130);
                    } catch (InterruptedException ignored) { }
                }
            }
            long deadline = System.currentTimeMillis() + Math.max(500, timeoutMs);
            byte[] buf = new byte[512];
            while (System.currentTimeMillis() < deadline && found.size() < 16) {
                int remain = (int) Math.max(1, deadline - System.currentTimeMillis());
                sock.setSoTimeout(Math.min(remain, 400));
                DatagramPacket pkt = new DatagramPacket(buf, buf.length);
                try {
                    sock.receive(pkt);
                } catch (java.net.SocketTimeoutException e) {
                    continue;
                }
                try {
                    String text = new String(pkt.getData(), pkt.getOffset(), pkt.getLength(), "UTF-8");
                    JSONObject o = new JSONObject(text);
                    if (!"firefly".equals(o.optString("app"))) continue;
                    int port = o.optInt("port", 8080);
                    if (port <= 0 || port > 65535) port = 8080;
                    String name = o.optString("name", "").trim();
                    if (name.isEmpty()) name = "Firefly 服务器";
                    String ip = pkt.getAddress().getHostAddress();
                    String url = "http://" + (ip.contains(":") ? "[" + ip + "]" : ip) + ":" + port;
                    String key = name + "|" + port;
                    if (!found.containsKey(key)) {
                        found.put(key, new Server(name, url));
                    }
                } catch (Exception ignored) { }
            }
        } catch (Exception ignored) {
        } finally {
            if (sock != null) sock.close();
            if (multicastLock != null) {
                try {
                    multicastLock.release();
                } catch (Exception ignored) { }
            }
        }
        // UDP broadcast can be filtered between Wi-Fi and wired LAN on some routers.
        // Fall back to a quick HTTP probe of the phone's Wi-Fi subnet.
        if (found.isEmpty()) {
            scanSubnetHttp(ctx, found);
        }
        return new ArrayList<>(found.values());
    }

    private static void scanSubnetHttp(Context ctx, Map<String, Server> found) {
        List<String> ips = subnetIps(ctx);
        if (ips.isEmpty()) return;
        ExecutorService pool = Executors.newFixedThreadPool(32);
        try {
            ExecutorCompletionService<String> ecs = new ExecutorCompletionService<>(pool);
            for (String ip : ips) {
                ecs.submit(() -> probeHttp(ip));
            }
            long deadline = System.currentTimeMillis() + 2500;
            int remaining = ips.size();
            while (remaining > 0) {
                long left = deadline - System.currentTimeMillis();
                if (left <= 0) break;
                Future<String> f = ecs.poll(left, TimeUnit.MILLISECONDS);
                if (f == null) break;
                remaining--;
                try {
                    String url = f.get();
                    if (url != null) {
                        String key = "http|" + url;
                        if (!found.containsKey(key)) {
                            found.put(key, new Server("Firefly 服务器", url));
                        }
                    }
                } catch (Exception ignored) { }
            }
        } catch (Exception ignored) {
        } finally {
            pool.shutdownNow();
        }
    }

    private static String probeHttp(String ip) {
        HttpURLConnection conn = null;
        try {
            URL u = new URL("http://" + ip + ":8080/healthz");
            conn = (HttpURLConnection) u.openConnection();
            conn.setConnectTimeout(220);
            conn.setReadTimeout(350);
            conn.setRequestMethod("GET");
            conn.setUseCaches(false);
            conn.setInstanceFollowRedirects(false);
            conn.setRequestProperty("Connection", "close");
            if (conn.getResponseCode() != 200) return null;
            InputStream in = conn.getInputStream();
            BufferedReader br = new BufferedReader(new InputStreamReader(in, "UTF-8"));
            StringBuilder sb = new StringBuilder();
            String line;
            int total = 0;
            while ((line = br.readLine()) != null && total < 2048) {
                sb.append(line);
                total += line.length();
            }
            br.close();
            String body = sb.toString();
            if (body.contains("\"status\":\"ok\"") && body.contains("\"checks\"")
                    && body.contains("\"webdav\"")) {
                return "http://" + ip + ":8080";
            }
        } catch (Exception ignored) {
        } finally {
            if (conn != null) conn.disconnect();
        }
        return null;
    }

    private static List<String> subnetIps(Context ctx) {
        List<String> out = new ArrayList<>();
        try {
            if (ctx == null) return out;
            ConnectivityManager cm = (ConnectivityManager) ctx.getApplicationContext()
                    .getSystemService(Context.CONNECTIVITY_SERVICE);
            Network wifi = pickWifiNetwork(ctx);
            if (cm == null || wifi == null) return out;
            LinkProperties lp = cm.getLinkProperties(wifi);
            if (lp == null) return out;
            for (LinkAddress la : lp.getLinkAddresses()) {
                InetAddress a = la.getAddress();
                if (!(a instanceof Inet4Address) || a.isLoopbackAddress()) continue;
                int prefix = la.getPrefixLength();
                int scanPrefix = (prefix >= 31 || prefix <= 0) ? 24 : Math.max(prefix, 24);
                byte[] b = a.getAddress();
                int ip = ((b[0] & 255) << 24) | ((b[1] & 255) << 16)
                        | ((b[2] & 255) << 8) | (b[3] & 255);
                int mask = 0xFFFFFFFF << (32 - scanPrefix);
                int network = ip & mask;
                int count = (1 << (32 - scanPrefix)) - 2;
                for (int i = 1; i <= count && out.size() < 254; i++) {
                    int cur = network + i;
                    out.add(((cur >>> 24) & 255) + "." + ((cur >>> 16) & 255)
                            + "." + ((cur >>> 8) & 255) + "." + (cur & 255));
                }
                break;
            }
        } catch (Exception ignored) { }
        return out;
    }

    static String toJson(List<Server> servers) {
        try {
            JSONObject root = new JSONObject();
            JSONArray arr = new JSONArray();
            for (Server s : servers) {
                JSONObject o = new JSONObject();
                o.put("name", s.name);
                o.put("url", s.url);
                arr.put(o);
            }
            root.put("servers", arr);
            return root.toString();
        } catch (Exception e) {
            return "{\"servers\":[]}";
        }
    }

    /** Returns the phone's current Wi-Fi IPv4 address for diagnostics, or empty string. */
    static String wifiIpv4(Context ctx) {
        try {
            if (ctx == null) return "";
            ConnectivityManager cm = (ConnectivityManager) ctx.getApplicationContext()
                    .getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm == null) return "";
            Network wifi = pickWifiNetwork(ctx);
            if (wifi == null) return "";
            LinkProperties lp = cm.getLinkProperties(wifi);
            if (lp == null) return "";
            for (LinkAddress la : lp.getLinkAddresses()) {
                InetAddress a = la.getAddress();
                if (a instanceof Inet4Address && !a.isLoopbackAddress()) {
                    return a.getHostAddress();
                }
            }
        } catch (Exception ignored) { }
        return "";
    }

    private static Network pickWifiNetwork(Context ctx) {
        if (ctx == null) return null;
        try {
            ConnectivityManager cm = (ConnectivityManager) ctx.getApplicationContext()
                    .getSystemService(Context.CONNECTIVITY_SERVICE);
            if (cm == null) return null;
            Network active = cm.getActiveNetwork();
            NetworkCapabilities ac = active == null ? null : cm.getNetworkCapabilities(active);
            if (ac != null && ac.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) {
                return active;
            }
            for (Network n : cm.getAllNetworks()) {
                NetworkCapabilities caps = cm.getNetworkCapabilities(n);
                if (caps != null && caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) {
                    return n;
                }
            }
        } catch (Exception ignored) { }
        return null;
    }

    private static void addTarget(List<InetAddress> out, Set<String> seen, InetAddress a) {
        if (a == null) return;
        String key = a.getHostAddress();
        if (key != null && seen.add(key)) out.add(a);
    }

    private static List<InetAddress> broadcastTargets(Context ctx) {
        List<InetAddress> out = new ArrayList<>();
        Set<String> seen = new HashSet<>();
        try {
            addTarget(out, seen, InetAddress.getByName("255.255.255.255"));
        } catch (Exception ignored) { }
        try {
            Enumeration<NetworkInterface> ifs = NetworkInterface.getNetworkInterfaces();
            if (ifs != null) {
                for (NetworkInterface nif : Collections.list(ifs)) {
                    if (!nif.isUp() || nif.isLoopback()) continue;
                    for (InterfaceAddress ia : nif.getInterfaceAddresses()) {
                        InetAddress b = ia.getBroadcast();
                        if (b != null) addTarget(out, seen, b);
                    }
                }
            }
        } catch (Exception ignored) { }
        try {
            if (ctx != null) {
                ConnectivityManager cm = (ConnectivityManager) ctx.getApplicationContext()
                        .getSystemService(Context.CONNECTIVITY_SERVICE);
                Network wifi = pickWifiNetwork(ctx);
                if (cm != null && wifi != null) {
                    LinkProperties lp = cm.getLinkProperties(wifi);
                    if (lp != null) {
                        for (LinkAddress la : lp.getLinkAddresses()) {
                            InetAddress a = la.getAddress();
                            int prefix = la.getPrefixLength();
                            if (!(a instanceof Inet4Address) || prefix <= 0 || prefix >= 31) continue;
                            byte[] ip = a.getAddress();
                            int v = ((ip[0] & 255) << 24) | ((ip[1] & 255) << 16)
                                    | ((ip[2] & 255) << 8) | (ip[3] & 255);
                            int mask = 0xFFFFFFFF << (32 - prefix);
                            int bc = v | ~mask;
                            byte[] bb = new byte[] {
                                    (byte) (bc >>> 24), (byte) (bc >>> 16),
                                    (byte) (bc >>> 8), (byte) bc
                            };
                            addTarget(out, seen, InetAddress.getByAddress(bb));
                        }
                    }
                }
            }
        } catch (Exception ignored) { }
        return out;
    }
}
