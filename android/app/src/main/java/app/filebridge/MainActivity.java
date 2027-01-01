package app.filebridge;

import android.Manifest;
import android.annotation.SuppressLint;
import android.app.Activity;
import android.app.AlertDialog;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.content.res.Configuration;
import android.database.Cursor;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.Insets;
import android.media.MediaScannerConnection;
import android.media.ThumbnailUtils;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.OpenableColumns;
import android.provider.Settings;
import android.util.Size;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.JavascriptInterface;
import android.webkit.MimeTypeMap;
import android.webkit.RenderProcessGoneDetail;
import android.webkit.WebResourceRequest;
import android.webkit.WebResourceResponse;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.Toast;

import org.json.JSONArray;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.UUID;

/** Shows the shared FileBridge interface and connects it to Android. */
public class MainActivity extends Activity implements BridgeService.Listener {
    static volatile boolean visible;
    private static volatile boolean plain; // the page died in front of the user: reopen it without the live background
    private WebView web;
    private boolean pageLost;
    private String origin = "-";
    private FrameLayout root;
    private volatile String insets = "[0,0,0,0]";
    private final List<Uri> pending = new ArrayList<>();

    @SuppressLint({"SetJavaScriptEnabled", "AddJavascriptInterface"}) // only our own local page is ever loaded
    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        web = new WebView(this);
        web.setBackgroundColor(Color.TRANSPARENT);
        web.getSettings().setJavaScriptEnabled(true);
        web.getSettings().setDomStorageEnabled(true);
        web.getSettings().setAllowFileAccess(false);
        web.getSettings().setAllowContentAccess(false);
        web.addJavascriptInterface(new Js(), "Android");
        web.setWebViewClient(new Client());
        root = new FrameLayout(this);
        root.addView(web);
        setContentView(root);
        look((getResources().getConfiguration().uiMode & Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES);
        if (Build.VERSION.SDK_INT >= 30) {
            getWindow().setDecorFitsSystemWindows(false);
            root.setOnApplyWindowInsetsListener((v, in) -> {
                // The page draws behind the system bars and keeps its controls clear of them; only the keyboard shrinks it.
                Insets i = in.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                int keys = in.getInsets(WindowInsets.Type.ime()).bottom;
                v.setPadding(0, 0, 0, keys);
                float d = getResources().getDisplayMetrics().density;
                insets = "[" + Math.round(i.top / d) + "," + Math.round(i.right / d) + "," + Math.round(Math.max(0, i.bottom - keys) / d) + "," + Math.round(i.left / d) + "]";
                js("window.fbInsets && fbInsets(..." + insets + ")");
                return WindowInsets.CONSUMED;
            });
        }
        if (Build.VERSION.SDK_INT >= 33) requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 2);
        if (state == null) takeShared(getIntent());
        BridgeService.listener = this;
        BridgeService.start(this);
        String u = BridgeService.url;
        if (u != null) onReady(u);
    }

    @Override protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        takeShared(i);
        if (BridgeService.url != null) deliverShared();
    }

    @Override protected void onResume() {
        super.onResume();
        visible = true;
        if (pageLost) {
            recreate();
            return;
        }
        if (BridgeService.url == null) BridgeService.start(this); // it was stopped from the notification
        js("window.fbResume && fbResume()");
        BridgeService.refreshApps();
    }

    @Override protected void onPause() {
        visible = false;
        super.onPause();
    }

    @Override protected void onDestroy() {
        if (BridgeService.listener == this) BridgeService.listener = null;
        web.destroy();
        super.onDestroy();
    }

    @Override public void onReady(String url) {
        runOnUiThread(() -> {
            if (isDestroyed()) return;
            origin = url.substring(0, url.indexOf("/?"));
            web.loadUrl(url);
            deliverShared();
        });
    }

    @Override public void onStopped() { runOnUiThread(this::finishAndRemoveTask); }

    @Override public void onFailed() {
        runOnUiThread(() -> {
            if (isFinishing() || isDestroyed()) return;
            new AlertDialog.Builder(this).setTitle("Space Bridge Link couldn't start")
                    .setMessage("Its engine keeps closing on this phone. Restart the phone and try again. If that doesn't help, reinstall Space Bridge Link.")
                    .setPositiveButton("Close", (d, w) -> finishAndRemoveTask()).setCancelable(false).show();
        });
    }

    @Override public void onApps() { js("window.fbAppsChanged && fbAppsChanged()"); }

    /** Match the system bars to the page, which may be set to light or dark by itself. */
    @SuppressWarnings("deprecation")
    private void look(boolean dark) {
        int light = View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR | (Build.VERSION.SDK_INT >= 27 ? View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR : 0);
        root.setSystemUiVisibility(dark ? 0 : light);
        int c = Build.VERSION.SDK_INT >= 30 ? Color.TRANSPARENT : dark ? 0xFF070E1A : 0xFF7FA8D8;
        getWindow().setStatusBarColor(c);
        getWindow().setNavigationBarColor(Build.VERSION.SDK_INT >= 27 || dark ? c : 0xFF070E1A);
        if (Build.VERSION.SDK_INT >= 29) getWindow().setNavigationBarContrastEnforced(false);
        root.setBackgroundColor(dark ? 0xFF070E1A : 0xFF7FA8D8);
    }

    private void js(String s) {
        runOnUiThread(() -> { if (!isDestroyed()) web.evaluateJavascript(s, null); });
    }

    @SuppressWarnings("deprecation")
    @Override public void onBackPressed() {
        web.evaluateJavascript("!!(window.fbBack && fbBack())", r -> { if (!"true".equals(r)) moveTaskToBack(true); });
    }

    @Override public void onRequestPermissionsResult(int code, String[] p, int[] r) {
        if (code == 1) js("window.fbResume && fbResume()");
    }

    // ---- files shared from other apps ----

    @SuppressWarnings("deprecation")
    private void takeShared(Intent i) {
        if (i == null) return;
        if (Intent.ACTION_SEND.equals(i.getAction())) {
            Uri u = i.getParcelableExtra(Intent.EXTRA_STREAM);
            if (u != null) synchronized (pending) { pending.add(u); }
        } else if (Intent.ACTION_SEND_MULTIPLE.equals(i.getAction())) {
            ArrayList<Uri> us = i.getParcelableArrayListExtra(Intent.EXTRA_STREAM);
            if (us != null) synchronized (pending) { pending.addAll(us); }
        }
    }

    private void deliverShared() {
        List<Uri> us;
        synchronized (pending) { us = new ArrayList<>(pending); pending.clear(); }
        us.removeAll(Collections.singleton(null));
        if (us.isEmpty()) return;
        Toast.makeText(this, "Getting the files ready…", Toast.LENGTH_SHORT).show();
        new Thread(() -> {
            JSONArray out = new JSONArray();
            int lost = 0;
            File batch = new File(BridgeService.dataDir(this), "staging/" + UUID.randomUUID());
            for (Uri u : us) {
                // Never read our own private files on another app's behalf.
                if (!"content".equals(u.getScheme())) { lost++; continue; }
                File dir = new File(batch, String.valueOf(out.length()));
                dir.mkdirs();
                File f = new File(dir, nameOf(u));
                try (InputStream in = getContentResolver().openInputStream(u); OutputStream o = new FileOutputStream(f)) {
                    if (in == null) throw new IOException("empty");
                    byte[] b = new byte[1 << 18];
                    for (int n; (n = in.read(b)) > 0; ) o.write(b, 0, n);
                    out.put(f.getPath());
                } catch (IOException | SecurityException e) {
                    f.delete();
                    lost++;
                }
            }
            if (out.length() > 0) BridgeService.share(out.toString());
            if (lost > 0) {
                int n = lost;
                runOnUiThread(() -> Toast.makeText(this, n + (n == 1 ? " file" : " files") + " couldn't be read from the other app.", Toast.LENGTH_LONG).show());
            }
        }, "share").start();
    }

    private String nameOf(Uri u) {
        String n = null;
        try (Cursor c = getContentResolver().query(u, new String[]{OpenableColumns.DISPLAY_NAME}, null, null, null)) {
            if (c != null && c.moveToFirst()) n = c.getString(0);
        } catch (RuntimeException ignored) { }
        if (n == null) n = u.getLastPathSegment();
        n = n == null ? "file" : n.replaceAll("[\\\\/:*?\"<>|\\p{Cntrl}]", "_");
        return n.isEmpty() || n.equals(".") || n.equals("..") ? "file" : n;
    }

    // ---- what the page can ask for ----

    private final class Js {
        @JavascriptInterface public boolean hasFiles() { return Access.files(MainActivity.this); }

        @JavascriptInterface public boolean plain() { return plain; }

        @JavascriptInterface public String insets() { return insets; }

        @JavascriptInterface public void look(boolean dark) {
            runOnUiThread(() -> { if (!isDestroyed()) MainActivity.this.look(dark); });
        }

        @JavascriptInterface public void requestFiles() {
            runOnUiThread(() -> {
                if (Build.VERSION.SDK_INT < 30) {
                    requestPermissions(new String[]{Manifest.permission.READ_EXTERNAL_STORAGE, Manifest.permission.WRITE_EXTERNAL_STORAGE}, 1);
                    return;
                }
                try {
                    startActivity(new Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION, Uri.parse("package:" + getPackageName())));
                } catch (ActivityNotFoundException e) {
                    startActivity(new Intent(Settings.ACTION_MANAGE_ALL_FILES_ACCESS_PERMISSION));
                }
            });
        }

        @JavascriptInterface public void openUsageAccess() {
            runOnUiThread(() -> {
                try {
                    startActivity(new Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS, Uri.parse("package:" + getPackageName())));
                } catch (ActivityNotFoundException e) {
                    startActivity(new Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS));
                }
            });
        }

        @JavascriptInterface public void open(String path) {
            String ext = path.substring(path.lastIndexOf('.') + 1).toLowerCase(Locale.ROOT);
            String mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext);
            MediaScannerConnection.scanFile(MainActivity.this, new String[]{path}, null, (p, uri) -> runOnUiThread(() -> {
                try {
                    if (uri == null) throw new ActivityNotFoundException();
                    startActivity(new Intent(Intent.ACTION_VIEW).setDataAndType(uri, mime == null ? "*/*" : mime)
                            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION));
                } catch (ActivityNotFoundException | SecurityException e) {
                    Toast.makeText(MainActivity.this, "No app on this phone can open that file.", Toast.LENGTH_LONG).show();
                }
            }));
        }
    }

    private final class Client extends WebViewClient {
        @Override public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest r) {
            return !r.getUrl().toString().startsWith(origin + "/"); // never leave our own page
        }

        /** Android may end the page's process when memory is short. Transfers run elsewhere, so just reopen the page. */
        @Override public boolean onRenderProcessGone(WebView v, RenderProcessGoneDetail d) {
            pageLost = true;
            if (visible) {
                plain = true;
                recreate();
            }
            return true;
        }

        /** Android makes better previews than we can: HEIC photos and video frames too. */
        @Override public WebResourceResponse shouldInterceptRequest(WebView v, WebResourceRequest r) {
            Uri u = r.getUrl();
            if (Build.VERSION.SDK_INT < 29 || !"/api/thumb".equals(u.getPath()) || !u.toString().startsWith(origin + "/")) return null;
            String p = u.getQueryParameter("path");
            if (p == null) return null;
            try {
                File f = new File(p);
                String mime = MimeTypeMap.getSingleton().getMimeTypeFromExtension(p.substring(p.lastIndexOf('.') + 1).toLowerCase(Locale.ROOT));
                Size s = new Size(320, 320);
                Bitmap b = mime != null && mime.startsWith("video/") ? ThumbnailUtils.createVideoThumbnail(f, s, null) : ThumbnailUtils.createImageThumbnail(f, s, null);
                ByteArrayOutputStream o = new ByteArrayOutputStream(32 << 10);
                b.compress(Bitmap.CompressFormat.JPEG, 80, o);
                return new WebResourceResponse("image/jpeg", null, 200, "OK", Collections.singletonMap("Cache-Control", "private, max-age=86400"), new ByteArrayInputStream(o.toByteArray()));
            } catch (IOException | RuntimeException e) {
                return null; // let the engine try
            }
        }
    }
}
