package cn.firefly.launcher;

import org.json.JSONArray;
import org.json.JSONObject;

import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Enumeration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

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

    /** Broadcasts a discovery probe and collects server replies until timeoutMs elapses. */
    static List<Server> discover(int timeoutMs) {
        Map<String, Server> found = new LinkedHashMap<>();
        DatagramSocket sock = null;
        try {
            sock = new DatagramSocket();
            sock.setBroadcast(true);
            byte[] probe = MAGIC.getBytes("UTF-8");
            List<InetAddress> targets = broadcastTargets();
            for (int round = 0; round < 2; round++) {
                for (InetAddress t : targets) {
                    try {
                        sock.send(new DatagramPacket(probe, probe.length, t, PORT));
                    } catch (Exception ignored) { }
                }
                if (round == 0) {
                    try {
                        Thread.sleep(120);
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
        }
        return new ArrayList<>(found.values());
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

    private static List<InetAddress> broadcastTargets() {
        List<InetAddress> out = new ArrayList<>();
        try {
            out.add(InetAddress.getByName("255.255.255.255"));
        } catch (Exception ignored) { }
        try {
            Enumeration<NetworkInterface> ifs = NetworkInterface.getNetworkInterfaces();
            if (ifs != null) {
                for (NetworkInterface nif : Collections.list(ifs)) {
                    if (!nif.isUp() || nif.isLoopback()) continue;
                    for (InterfaceAddress ia : nif.getInterfaceAddresses()) {
                        InetAddress b = ia.getBroadcast();
                        if (b != null && !out.contains(b)) out.add(b);
                    }
                }
            }
        } catch (Exception ignored) { }
        return out;
    }
}
