package app.filebridge;

import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.app.usage.StorageStats;
import android.app.usage.StorageStatsManager;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.media.MediaScannerConnection;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.wifi.WifiManager;
import android.os.Build;
import android.os.Environment;
import android.os.IBinder;
import android.os.PowerManager;
import android.os.Process;
import android.os.storage.StorageManager;
import android.os.storage.StorageVolume;
import android.provider.Settings;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.File;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.Inet4Address;
import java.net.InterfaceAddress;
import java.net.NetworkInterface;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.Collections;
import java.util.UUID;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.TimeUnit;

/**
 * Runs the FileBridge engine and keeps it alive while files are moving, even
 * with the screen off. The engine talks to us in tab separated lines on stdout.
 */
public class BridgeService extends Service {
    private static final String TAG = "FileBridge";
    private static final String STOP = "app.filebridge.STOP";

    interface Listener {
        void onReady(String url);
        void onStopped();
        void onFailed();
        void onApps();
    }

    static volatile String url;
    static volatile Listener listener;
    private static volatile BridgeService self;

    private final ScheduledExecutorService work = Executors.newSingleThreadScheduledExecutor();
    private volatile java.lang.Process engine;
    private volatile boolean stopping;
    private String token = "", lastNets = "";
    private long appsAt;
    private boolean appsGranted;
    private int restarts, noteId = 10;
    private WifiManager.MulticastLock multicast;
    private WifiManager.WifiLock wifi;
    private PowerManager.WakeLock wake;
    private ConnectivityManager.NetworkCallback netCallback;

    static void start(Context c) {
        c.startForegroundService(new Intent(c, BridgeService.class));
    }

    @Override public IBinder onBind(Intent i) { return null; }

    @Override public void onCreate() {
        super.onCreate();
        self = this;
        NotificationManager nm = getSystemService(NotificationManager.class);
        nm.createNotificationChannel(new NotificationChannel("run", "Connection", NotificationManager.IMPORTANCE_LOW));
        nm.createNotificationChannel(new NotificationChannel("ask", "Incoming files and pairing", NotificationManager.IMPORTANCE_HIGH));

        WifiManager wm = getApplicationContext().getSystemService(WifiManager.class);
        multicast = wm.createMulticastLock("FileBridge");
        multicast.setReferenceCounted(false);
        multicast.acquire(); // without this, phones ignore other devices' broadcasts
        wifi = wm.createWifiLock(Build.VERSION.SDK_INT >= 29 ? WifiManager.WIFI_MODE_FULL_LOW_LATENCY : WifiManager.WIFI_MODE_FULL_HIGH_PERF, "FileBridge");
        wifi.setReferenceCounted(false);
        wake = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "FileBridge:transfer");
        wake.setReferenceCounted(false);

        netCallback = new ConnectivityManager.NetworkCallback() {
            @Override public void onLinkPropertiesChanged(Network n, LinkProperties p) { later(BridgeService.this::sendNetworks); }
            @Override public void onLost(Network n) { later(BridgeService.this::sendNetworks); }
        };
        getSystemService(ConnectivityManager.class).registerDefaultNetworkCallback(netCallback);
        new Thread(this::runEngine, "engine").start();
        work.scheduleWithFixedDelay(this::sendNetworks, 15, 15, TimeUnit.SECONDS); // also catches hotspot changes
    }

    @Override public int onStartCommand(Intent i, int flags, int id) {
        Notification n = new Notification.Builder(this, "run")
                .setSmallIcon(R.drawable.ic_note)
                .setContentTitle("Space Bridge Link is open")
                .setContentText("Your paired devices can reach this phone.")
                .setContentIntent(openApp())
                .setOngoing(true)
                .addAction(new Notification.Action.Builder(null, "Stop", PendingIntent.getService(this, 1,
                        new Intent(this, BridgeService.class).setAction(STOP), PendingIntent.FLAG_IMMUTABLE)).build())
                .build();
        if (Build.VERSION.SDK_INT >= 29) startForeground(1, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_CONNECTED_DEVICE);
        else startForeground(1, n);
        if (i != null && STOP.equals(i.getAction())) {
            stopSelf();
            Listener l = listener;
            if (l != null) l.onStopped();
        }
        return START_NOT_STICKY;
    }

    @Override public void onDestroy() {
        stopping = true;
        self = null;
        url = null;
        getSystemService(ConnectivityManager.class).unregisterNetworkCallback(netCallback);
        work.shutdownNow();
        java.lang.Process p = engine;
        if (p != null) p.destroy();
        multicast.release();
        if (wifi.isHeld()) wifi.release();
        if (wake.isHeld()) wake.release();
        super.onDestroy();
    }

    private PendingIntent openApp() {
        return PendingIntent.getActivity(this, 0, new Intent(this, MainActivity.class), PendingIntent.FLAG_IMMUTABLE);
    }

    private void later(Runnable r) {
        if (!stopping) try { work.execute(r); } catch (RuntimeException ignored) { }
    }

    private void runEngine() {
        while (!stopping) {
            try {
                byte[] b = new byte[24];
                new SecureRandom().nextBytes(b);
                StringBuilder t = new StringBuilder();
                for (byte x : b) t.append(String.format("%02x", x));
                token = t.toString();
                File shared = Environment.getExternalStorageDirectory();
                String name = Settings.Global.getString(getContentResolver(), "device_name");
                ProcessBuilder pb = new ProcessBuilder(
                        getApplicationInfo().nativeLibraryDir + "/libfilebridge.so", "-android",
                        "-data", dataDir(this).getPath(),
                        "-save", new File(shared, "Download/Space Bridge Link").getPath(),
                        "-name", name == null || name.isEmpty() ? Build.MODEL : name);
                pb.environment().put("FILEBRIDGE_TOKEN", token);
                pb.environment().put("FILEBRIDGE_ROOTS", roots(shared));
                pb.environment().put("HOME", getFilesDir().getPath());
                pb.environment().put("TMPDIR", getCacheDir().getPath());
                engine = pb.start();
                if (stopping) engine.destroy();
                java.lang.Process p = engine;
                new Thread(() -> {
                    try (BufferedReader r = new BufferedReader(new InputStreamReader(p.getErrorStream(), StandardCharsets.UTF_8))) {
                        for (String s; (s = r.readLine()) != null; ) Log.w(TAG, s);
                    } catch (IOException ignored) { }
                }, "engine-log").start();
                try (BufferedReader r = new BufferedReader(new InputStreamReader(p.getInputStream(), StandardCharsets.UTF_8))) {
                    for (String s; (s = r.readLine()) != null; ) handle(s.split("\t", -1));
                }
                Log.w(TAG, "engine ended with " + p.waitFor());
            } catch (IOException | InterruptedException e) {
                Log.e(TAG, "engine", e);
            }
            url = null;
            if (stopping || ++restarts > 5) break;
            try { Thread.sleep(1000L * restarts); } catch (InterruptedException e) { break; }
        }
        if (!stopping) {
            Listener l = listener;
            if (l != null) l.onFailed();
            stopSelf();
        }
    }

    private void handle(String[] m) {
        switch (m[0]) {
            case "READY":
                url = m[1];
                lastNets = "";
                appsAt = 0;
                later(this::sendNetworks);
                later(this::sendApps);
                Listener l = listener;
                if (l != null) l.onReady(url);
                break;
            case "SAVED": // make it show up in the gallery and music apps
                MediaScannerConnection.scanFile(this, new String[]{m[1]}, null, null);
                break;
            case "NOTIFY":
                if (MainActivity.visible) break; // the screen already shows it
                getSystemService(NotificationManager.class).notify(noteId = noteId % 30 + 10, new Notification.Builder(this, "ask")
                        .setSmallIcon(R.drawable.ic_note).setContentTitle(m[1]).setContentText(m[2])
                        .setContentIntent(openApp()).setAutoCancel(true).build());
                break;
            case "BUSY":
                if ("true".equals(m[1])) {
                    wake.acquire(6 * 60 * 60 * 1000L);
                    wifi.acquire();
                } else {
                    if (wake.isHeld()) wake.release();
                    if (wifi.isHeld()) wifi.release();
                }
                break;
            default:
        }
    }

    static File dataDir(Context c) { return new File(c.getFilesDir(), "engine"); }

    private String roots(File shared) {
        JSONArray out = new JSONArray();
        try {
            out.put(new JSONObject().put("name", "Internal storage").put("path", shared.getPath()).put("kind", "fixed"));
            if (Build.VERSION.SDK_INT >= 30) {
                for (StorageVolume v : getSystemService(StorageManager.class).getStorageVolumes()) {
                    File d = v.getDirectory();
                    if (v.isPrimary() || d == null) continue;
                    out.put(new JSONObject().put("name", v.getDescription(this)).put("path", d.getPath()).put("kind", "removable"));
                }
            }
        } catch (org.json.JSONException e) { Log.w(TAG, e); }
        return out.toString();
    }

    /** The engine can't list network interfaces on recent Android versions, so we do. */
    private void sendNetworks() {
        if (url == null) return;
        JSONArray first = new JSONArray(), rest = new JSONArray();
        try {
            for (NetworkInterface n : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                String name = n.getName();
                if (!n.isUp() || n.isLoopback() || name.startsWith("rmnet") || name.startsWith("ccmni") || name.startsWith("dummy")) continue;
                for (InterfaceAddress a : n.getInterfaceAddresses()) {
                    if (!(a.getAddress() instanceof Inet4Address) || a.getAddress().isLinkLocalAddress()) continue;
                    JSONObject o = new JSONObject().put("ip", a.getAddress().getHostAddress()).put("prefix", (int) a.getNetworkPrefixLength());
                    (name.startsWith("wlan") ? first : rest).put(o);
                }
            }
            for (int i = 0; i < rest.length(); i++) first.put(rest.get(i));
            String s = first.toString();
            if (!s.equals(lastNets) && post("net", s)) lastNets = s;
        } catch (Exception e) { Log.w(TAG, "networks", e); }
    }

    static void refreshApps() {
        BridgeService s = self;
        if (s != null) s.later(s::sendApps);
    }

    private void sendApps() {
        if (url == null) return;
        boolean ok = Access.usage(this);
        if (ok == appsGranted && appsAt != 0 && System.currentTimeMillis() - appsAt < 5 * 60_000) return;
        try {
            StorageStatsManager sm = getSystemService(StorageStatsManager.class);
            UUID vol = StorageManager.UUID_DEFAULT;
            JSONObject out = new JSONObject().put("granted", ok).put("total", sm.getTotalBytes(vol)).put("free", sm.getFreeBytes(vol));
            JSONArray apps = new JSONArray();
            if (ok) {
                PackageManager pm = getPackageManager();
                for (ApplicationInfo a : pm.getInstalledApplications(0)) {
                    try {
                        StorageStats st = sm.queryStatsForPackage(a.storageUuid, a.packageName, Process.myUserHandle());
                        long size = st.getAppBytes() + st.getDataBytes(); // data already includes cache
                        if (size > 1_000_000 && vol.equals(a.storageUuid))
                            apps.put(new JSONObject().put("name", String.valueOf(a.loadLabel(pm))).put("pkg", a.packageName)
                                    .put("size", size).put("cache", st.getCacheBytes()));
                    } catch (PackageManager.NameNotFoundException | IOException ignored) { }
                }
            }
            out.put("apps", apps);
            if (post("apps", out.toString())) {
                appsAt = System.currentTimeMillis();
                appsGranted = ok;
                Listener l = listener;
                if (l != null) l.onApps();
            }
        } catch (Exception e) { Log.w(TAG, "apps", e); }
    }

    static boolean share(String json) {
        BridgeService s = self;
        return s != null && s.post("shared", json);
    }

    private boolean post(String what, String json) {
        String u = url;
        if (u == null) return false;
        HttpURLConnection c = null;
        try {
            c = (HttpURLConnection) new URL(u.substring(0, u.indexOf("/?")) + "/api/" + what).openConnection();
            c.setRequestProperty("X-FileBridge-Token", token);
            c.setConnectTimeout(3000);
            c.setReadTimeout(10000);
            c.setDoOutput(true);
            try (OutputStream o = c.getOutputStream()) { o.write(json.getBytes(StandardCharsets.UTF_8)); }
            return c.getResponseCode() == 200;
        } catch (IOException e) {
            Log.w(TAG, what, e);
            return false;
        } finally {
            if (c != null) c.disconnect();
        }
    }
}
