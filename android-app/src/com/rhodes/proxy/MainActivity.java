package com.rhodes.proxy;

import android.app.Activity;
import android.content.ContentResolver;
import android.content.Intent;
import android.content.res.AssetManager;
import android.database.Cursor;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.net.Uri;
import android.os.Bundle;
import android.provider.OpenableColumns;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.widget.Toast;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;

public class MainActivity extends Activity {
    private static final String DIR = "/data/local/tmp/rhodes-mitm";
    private static final int REQ_PICK_CONFIG = 1001;
    private static final String BUNDLE_VERSION = "8";
    private static final long MAX_CONFIG_BYTES = 128L * 1024L * 1024L;
    private static final String PID_CMD = "pidof rhodes-proxy 2>/dev/null || true";
    private static final String[] BUNDLE_FILES = new String[] {
        "rhodes-proxy",
        "posts.default.json",
        "install-ca.sh",
        "install-hosts.sh",
        "start-proxy.sh",
        "cleanup.sh"
    };

    private static final int BG = 0xFF0E1A21;
    private static final int CARD = 0xFF16262F;
    private static final int STROKE = 0xFF243B47;
    private static final int ACCENT = 0xFF0098DC;
    private static final int ACCENT_SECONDARY = 0xFF1E3A48;
    private static final int TEXT = 0xFFEAF4F8;
    private static final int MUTED = 0xFF8FA6B0;
    private static final int SUCCESS = 0xFF35C98B;
    private static final int WARN = 0xFFF2A93B;
    private static final int DANGER = 0xFFE05A5A;

    private TextView statusView;
    private TextView rootView;
    private TextView configView;
    private TextView logView;
    private Button toggleButton;
    private Button importButton;
    private Button resetButton;
    private Button refreshButton;
    private boolean busy = false;
    private boolean proxyRunning = false;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        buildUi();
        refreshStatus();
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (!busy) {
            refreshStatus();
        }
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode == REQ_PICK_CONFIG && resultCode == RESULT_OK && data != null) {
            Uri uri = data.getData();
            if (uri != null) {
                importConfig(uri);
            }
        }
    }

    private float dp(float value) {
        float density = getResources().getDisplayMetrics().density;
        if (density <= 0f) {
            density = 1f;
        }
        return value * density;
    }

    private GradientDrawable rounded(int color, float radiusDp) {
        GradientDrawable drawable = new GradientDrawable();
        drawable.setColor(color);
        drawable.setCornerRadius(dp(radiusDp));
        return drawable;
    }

    private GradientDrawable roundedStroke(int color, float radiusDp, int strokeColor) {
        GradientDrawable drawable = rounded(color, radiusDp);
        drawable.setStroke((int) dp(1f), strokeColor);
        return drawable;
    }

    private TextView makeText(String text, float sp, int color, boolean bold) {
        TextView view = new TextView(this);
        view.setText(text);
        view.setTextSize(sp);
        view.setTextColor(color);
        view.setLineSpacing(0f, 1.2f);
        if (bold) {
            view.setTypeface(Typeface.DEFAULT_BOLD);
        }
        return view;
    }

    private Button makeButton(String text, int bgColor, int textColor) {
        Button button = new Button(this);
        button.setText(text);
        button.setTextSize(15f);
        button.setTextColor(textColor);
        button.setAllCaps(false);
        button.setBackground(rounded(bgColor, 10f));
        button.setPadding((int) dp(16f), (int) dp(11f), (int) dp(16f), (int) dp(11f));
        return button;
    }

    private LinearLayout.LayoutParams lp(int width, int height, float topDp) {
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(width, height);
        params.setMargins(0, (int) dp(topDp), 0, 0);
        return params;
    }

    private void addCard(LinearLayout parent, LinearLayout card) {
        parent.addView(card, lp(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, 14f));
    }

    private void buildUi() {
        ScrollView scroll = new ScrollView(this);
        scroll.setBackgroundColor(BG);
        scroll.setFillViewport(true);

        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setPadding((int) dp(18f), (int) dp(26f), (int) dp(18f), (int) dp(34f));
        scroll.addView(root);

        TextView title = makeText("罗德岛代理", 26f, TEXT, true);
        root.addView(title);

        TextView subtitle = makeText("手机端本地 HTTPS 代理 · 新帖配置热加载", 13f, MUTED, false);
        root.addView(subtitle, lp(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, 4f));

        LinearLayout statusCard = new LinearLayout(this);
        statusCard.setOrientation(LinearLayout.VERTICAL);
        statusCard.setBackground(roundedStroke(CARD, 14f, STROKE));
        statusCard.setPadding((int) dp(16f), (int) dp(16f), (int) dp(16f), (int) dp(16f));
        statusCard.addView(makeText("代理状态", 12f, MUTED, false));

        statusView = makeText("读取中…", 24f, WARN, true);
        statusCard.addView(statusView, lp(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, 4f));

        rootView = makeText("Root 权限：检查中…", 12f, MUTED, false);
        statusCard.addView(rootView, lp(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, 6f));

        toggleButton = makeButton("开启代理", ACCENT, 0xFFFFFFFF);
        toggleButton.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                toggleProxy();
            }
        });
        statusCard.addView(toggleButton, lp(ViewGroup.LayoutParams.MATCH_PARENT, (int) dp(50f), 16f));
        addCard(root, statusCard);

        LinearLayout configCard = new LinearLayout(this);
        configCard.setOrientation(LinearLayout.VERTICAL);
        configCard.setBackground(roundedStroke(CARD, 14f, STROKE));
        configCard.setPadding((int) dp(16f), (int) dp(16f), (int) dp(16f), (int) dp(16f));
        configCard.addView(makeText("新帖配置", 12f, MUTED, false));

        configView = makeText("读取中…", 13f, TEXT, false);
        configCard.addView(configView, lp(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, 6f));

        importButton = makeButton("选择 / 导入配置 JSON", ACCENT_SECONDARY, TEXT);
        importButton.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                pickConfigFile();
            }
        });
        configCard.addView(importButton, lp(ViewGroup.LayoutParams.MATCH_PARENT, (int) dp(48f), 14f));

        resetButton = makeButton("恢复默认配置", ACCENT_SECONDARY, TEXT);
        resetButton.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                resetDefaultConfig();
            }
        });
        configCard.addView(resetButton, lp(ViewGroup.LayoutParams.MATCH_PARENT, (int) dp(44f), 8f));

        TextView configHint = makeText(
            "选择文件后校验 JSON 并写入代理目录；代理运行时会热加载，重新进入游戏频道即可生效。",
            11f,
            MUTED,
            false
        );
        configCard.addView(configHint, lp(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, 10f));
        addCard(root, configCard);

        LinearLayout logCard = new LinearLayout(this);
        logCard.setOrientation(LinearLayout.VERTICAL);
        logCard.setBackground(roundedStroke(CARD, 14f, STROKE));
        logCard.setPadding((int) dp(16f), (int) dp(16f), (int) dp(16f), (int) dp(16f));
        logCard.addView(makeText("最近日志", 12f, MUTED, false));

        logView = makeText("暂无日志", 11f, MUTED, false);
        logView.setTypeface(Typeface.MONOSPACE);
        logView.setLineSpacing(0f, 1.25f);
        logCard.addView(logView, lp(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, 6f));

        refreshButton = makeButton("刷新状态", ACCENT_SECONDARY, TEXT);
        refreshButton.setOnClickListener(new View.OnClickListener() {
            public void onClick(View v) {
                refreshStatus();
            }
        });
        logCard.addView(refreshButton, lp(ViewGroup.LayoutParams.MATCH_PARENT, (int) dp(42f), 10f));
        addCard(root, logCard);

        TextView footer = makeText(
            "仅映射 ak-webview.hypergryph.com · 不使用全局代理 · 需要 Root 权限",
            11f,
            MUTED,
            false
        );
        footer.setGravity(Gravity.CENTER);
        root.addView(footer, lp(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, 18f));

        setContentView(scroll);
    }

    private void setBusy(boolean value, String statusText) {
        busy = value;
        toggleButton.setEnabled(!value);
        importButton.setEnabled(!value);
        resetButton.setEnabled(!value);
        refreshButton.setEnabled(!value);
        float alpha = value ? 0.55f : 1f;
        toggleButton.setAlpha(alpha);
        importButton.setAlpha(alpha);
        resetButton.setAlpha(alpha);
        refreshButton.setAlpha(alpha);
        if (statusText != null) {
            statusView.setText(statusText);
            statusView.setTextColor(WARN);
        }
    }

    private void applyStatus(Status status) {
        busy = false;
        proxyRunning = status.running;
        rootView.setText("Root 权限：" + (status.rootAvailable ? "可用" : "不可用（请先授权 KernelSU/Magisk）"));
        statusView.setText(status.running ? "运行中" : "已关闭");
        statusView.setTextColor(status.running ? SUCCESS : MUTED);
        toggleButton.setText(status.running ? "关闭代理" : "开启代理");
        toggleButton.setBackground(rounded(status.running ? DANGER : ACCENT, 10f));
        toggleButton.setEnabled(true);
        toggleButton.setAlpha(1f);
        importButton.setEnabled(true);
        importButton.setAlpha(1f);
        resetButton.setEnabled(true);
        resetButton.setAlpha(1f);
        refreshButton.setEnabled(true);
        refreshButton.setAlpha(1f);
        configView.setText(status.configSummary);
        logView.setText(status.logText);
    }

    private void refreshStatus() {
        if (busy) {
            return;
        }
        setBusy(true, "正在读取状态…");
        new Thread(new Runnable() {
            public void run() {
                Status status;
                try {
                    status = collectStatus();
                } catch (Exception e) {
                    Status failed = new Status();
                    failed.configSummary = "读取失败：" + shortText(String.valueOf(e.getMessage()));
                    failed.logText = "暂无日志";
                    status = failed;
                }
                final Status finalStatus = status;
                runOnUiThread(new Runnable() {
                    public void run() {
                        applyStatus(finalStatus);
                    }
                });
            }
        }).start();
    }

    private void toggleProxy() {
        if (busy) {
            return;
        }
        setBusy(true, "正在切换代理…");
        new Thread(new Runnable() {
            public void run() {
                String message;
                boolean error = false;
                try {
                    ShellResult root = runRoot("id");
                    if (!(root.code == 0 && root.output.contains("uid=0"))) {
                        message = "需要 Root 权限，请在 KernelSU/Magisk 中授权";
                        error = true;
                    } else {
                        ShellResult pid = runRoot(PID_CMD);
                        boolean running = !pid.output.trim().isEmpty();
                        if (running) {
                            ShellResult stop = runRoot("sh " + DIR + "/cleanup.sh");
                            if (stop.code != 0) {
                                message = "关闭失败：" + shortText(stop.output);
                                error = true;
                            } else {
                                message = "代理已关闭";
                            }
                        } else {
                            ensureBundleExtracted();
                            ShellResult install = installBundleToPhone();
                            if (install.code != 0) {
                                message = "部署资源失败：" + shortText(install.output);
                                error = true;
                            } else {
                                ShellResult certs = runRoot(
                                    DIR + "/rhodes-proxy -init-certs -cert-dir " + DIR
                                );
                                if (certs.code != 0) {
                                    message = "初始化证书失败：" + shortText(certs.output);
                                    error = true;
                                } else {
                                    ShellResult ca = runRoot("sh " + DIR + "/install-ca.sh");
                                    ShellResult hosts = runRoot("sh " + DIR + "/install-hosts.sh");
                                    ShellResult start = runRoot("sh " + DIR + "/start-proxy.sh");
                                    ShellResult check = runRoot(PID_CMD);
                                    if (ca.code != 0 || hosts.code != 0 || start.code != 0 || check.output.trim().isEmpty()) {
                                        message = "启动失败：" + shortText(start.output + " " + hosts.output + " " + ca.output);
                                        error = true;
                                    } else {
                                        message = "代理已开启";
                                    }
                                }
                            }
                        }
                    }
                } catch (Exception e) {
                    message = "操作失败：" + shortText(String.valueOf(e.getMessage()));
                    error = true;
                }
                final Status status = collectStatus();
                final String toast = message;
                final boolean isError = error;
                runOnUiThread(new Runnable() {
                    public void run() {
                        applyStatus(status);
                        Toast.makeText(MainActivity.this, toast, Toast.LENGTH_LONG).show();
                    }
                });
            }
        }).start();
    }

    private void pickConfigFile() {
        if (busy) {
            return;
        }
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
        intent.setType("*/*");
        intent.addCategory(Intent.CATEGORY_OPENABLE);
        intent.setFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        startActivityForResult(intent, REQ_PICK_CONFIG);
    }

    private void importConfig(final Uri uri) {
        if (busy) {
            return;
        }
        setBusy(true, "正在读取配置文件…");
        new Thread(new Runnable() {
            public void run() {
                String message;
                boolean error = false;
                try {
                    String name = getDisplayName(uri);
                    byte[] bytes = readUriBytes(uri);
                    File pending = new File(getFilesDir(), "pending-config.json");
                    writeFile(pending, bytes);

                    ShellResult root = runRoot("id");
                    if (!(root.code == 0 && root.output.contains("uid=0"))) {
                        message = "配置已读取，但 Root 不可用，无法写入代理目录";
                        error = true;
                    } else {
                        ensureBundleExtracted();
                        ShellResult install = installBundleToPhone();
                        if (install.code != 0) {
                            message = "部署校验程序失败：" + shortText(install.output);
                            error = true;
                        } else {
                            ShellResult stage = runRoot(
                                "mkdir -p " + DIR + " && cp -f '" + pending.getAbsolutePath() + "' " + DIR + "/.posts.candidate.json" +
                                " && chown root:root " + DIR + "/.posts.candidate.json && chmod 600 " + DIR + "/.posts.candidate.json"
                            );
                            if (stage.code != 0) {
                                message = "写入候选配置失败：" + shortText(stage.output);
                                error = true;
                            } else {
                                ShellResult validation = runRoot(
                                    DIR + "/rhodes-proxy -validate-config " + DIR + "/.posts.candidate.json"
                                );
                                if (validation.code != 0) {
                                    runRoot("rm -f " + DIR + "/.posts.candidate.json");
                                    message = "配置无效：" + shortText(validation.output);
                                    error = true;
                                } else {
                                    ShellResult commit = runRoot(
                                        "mv -f " + DIR + "/.posts.candidate.json " + DIR + "/posts.json" +
                                        " && chown root:root " + DIR + "/posts.json && chmod 600 " + DIR + "/posts.json"
                                    );
                                    if (commit.code != 0) {
                                        runRoot("rm -f " + DIR + "/.posts.candidate.json");
                                        message = "写入配置失败：" + shortText(commit.output);
                                        error = true;
                                    } else {
                                        writeFile(new File(getFilesDir(), "current-config.json"), bytes);
                                        writeFile(new File(getFilesDir(), "current-config.name"), name.getBytes(StandardCharsets.UTF_8));
                                        message = "已导入配置：" + shortText(validation.output) +
                                            " · " + name + "（" + formatSize(bytes.length) + "）";
                                    }
                                }
                            }
                        }
                    }
                } catch (Exception e) {
                    message = "导入失败：" + shortText(String.valueOf(e.getMessage()));
                    error = true;
                }
                final Status status = collectStatus();
                final String toast = message;
                final boolean isError = error;
                runOnUiThread(new Runnable() {
                    public void run() {
                        applyStatus(status);
                        Toast.makeText(MainActivity.this, toast, Toast.LENGTH_LONG).show();
                    }
                });
            }
        }).start();
    }

    private void resetDefaultConfig() {
        if (busy) {
            return;
        }
        setBusy(true, "正在恢复默认配置…");
        new Thread(new Runnable() {
            public void run() {
                String message;
                boolean error = false;
                try {
                    ensureBundleExtracted();
                    File bundle = new File(getFilesDir(), "bundle");
                    File source = new File(bundle, "posts.default.json");
                    File current = new File(getFilesDir(), "current-config.json");
                    copyFile(source, current);
                    writeFile(new File(getFilesDir(), "current-config.name"), "默认配置".getBytes(StandardCharsets.UTF_8));
                    ShellResult root = runRoot("id");
                    if (!(root.code == 0 && root.output.contains("uid=0"))) {
                        message = "需要 Root 权限";
                        error = true;
                    } else {
                        ShellResult cp = runRoot(
                            "mkdir -p " + DIR + " && cp -f '" + current.getAbsolutePath() + "' " + DIR + "/posts.json" +
                            " && chown root:root " + DIR + "/posts.json && chmod 600 " + DIR + "/posts.json"
                        );
                        if (cp.code != 0) {
                            message = "恢复失败：" + shortText(cp.output);
                            error = true;
                        } else {
                            message = "已恢复默认配置";
                        }
                    }
                } catch (Exception e) {
                    message = "恢复失败：" + shortText(String.valueOf(e.getMessage()));
                    error = true;
                }
                final Status status = collectStatus();
                final String toast = message;
                final boolean isError = error;
                runOnUiThread(new Runnable() {
                    public void run() {
                        applyStatus(status);
                        Toast.makeText(MainActivity.this, toast, Toast.LENGTH_LONG).show();
                    }
                });
            }
        }).start();
    }

    private Status collectStatus() {
        Status status = new Status();
        status.configSummary = "尚未读取配置";
        status.logText = "暂无日志";
        try {
            ShellResult root = runRoot("id");
            status.rootAvailable = root.code == 0 && root.output.contains("uid=0");
            if (status.rootAvailable) {
                ShellResult pid = runRoot(PID_CMD);
                status.running = !pid.output.trim().isEmpty();
                ShellResult log = runRoot("tail -n 12 " + DIR + "/proxy.log 2>/dev/null || true");
                status.logText = trimLog(log.output);

                byte[] bytes = readRootFile(DIR + "/posts.json");
                if (bytes != null && bytes.length > 0) {
                    File current = new File(getFilesDir(), "current-config.json");
                    try {
                        writeFile(current, bytes);
                    } catch (Exception ignored) {
                    }
                    String name = readSmallFile(new File(getFilesDir(), "current-config.name"));
                    if (name == null || name.length() == 0) {
                        name = "当前配置";
                    }
                    ShellResult binary = runRoot("test -x " + DIR + "/rhodes-proxy");
                    if (binary.code == 0) {
                        ShellResult validation = runRoot(
                            DIR + "/rhodes-proxy -validate-config " + DIR + "/posts.json"
                        );
                        if (validation.code == 0) {
                            status.configSummary = shortText(validation.output) +
                                "\n文件：" + name + "（" + formatSize(bytes.length) + "）";
                        } else if (validation.output.contains("flag provided")) {
                            status.configSummary = summarizeBytes(bytes, name);
                        } else {
                            status.configSummary = "配置无效：" + shortText(validation.output);
                        }
                    } else {
                        status.configSummary = summarizeBytes(bytes, name);
                    }
                } else {
                    status.configSummary = summarizeDefault();
                }
            } else {
                status.configSummary = summarizeDefault();
            }
        } catch (Exception e) {
            status.logText = "读取状态失败：" + shortText(String.valueOf(e.getMessage()));
        }
        return status;
    }

    private String summarizeDefault() {
        File bundle = new File(getFilesDir(), "bundle");
        File def = new File(bundle, "posts.default.json");
        if (!def.exists()) {
            try {
                ensureBundleExtracted();
            } catch (Exception e) {
                return "未找到配置";
            }
        }
        if (def.exists()) {
            return summarizeFile(def, "默认配置");
        }
        return "未找到配置";
    }

    private String summarizeFile(File file, String name) {
        try {
            return summarizeBytes(readFileBytes(file), name);
        } catch (Exception e) {
            return "配置无效：" + shortText(String.valueOf(e.getMessage()));
        }
    }

    private String summarizeBytes(byte[] bytes, String name) {
        try {
            JSONObject root = new JSONObject(new String(bytes, StandardCharsets.UTF_8));
            JSONArray posts = root.optJSONArray("posts");
            int count = posts == null ? 0 : posts.length();
            return "共 " + count + " 条帖子 · 完整校验由本地代理完成\n文件：" + name + "（" + formatSize(bytes.length) + "）";
        } catch (Exception e) {
            return "配置无效：" + shortText(String.valueOf(e.getMessage()));
        }
    }

    private String getDisplayName(Uri uri) {
        String name = null;
        Cursor cursor = null;
        try {
            cursor = getContentResolver().query(
                uri,
                new String[] { OpenableColumns.DISPLAY_NAME },
                null,
                null,
                null
            );
            if (cursor != null && cursor.moveToFirst()) {
                name = cursor.getString(0);
            }
        } catch (Exception ignored) {
        } finally {
            if (cursor != null) {
                try {
                    cursor.close();
                } catch (Exception ignored) {
                }
            }
        }
        if (name == null || name.length() == 0) {
            name = uri.getLastPathSegment();
        }
        if (name == null || name.length() == 0) {
            name = "rhodes-posts.json";
        }
        return name;
    }

    private byte[] readUriBytes(Uri uri) throws IOException {
        InputStream in = getContentResolver().openInputStream(uri);
        if (in == null) {
            throw new IOException("无法打开文件");
        }
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        try {
            byte[] buffer = new byte[65536];
            int read;
            long total = 0;
            while ((read = in.read(buffer)) > 0) {
                total += read;
                if (total > MAX_CONFIG_BYTES) {
                    throw new IOException("配置文件过大");
                }
                out.write(buffer, 0, read);
            }
        } finally {
            try {
                in.close();
            } catch (Exception ignored) {
            }
        }
        return out.toByteArray();
    }

    private void ensureBundleExtracted() throws IOException {
        File bundle = new File(getFilesDir(), "bundle");
        File marker = new File(bundle, ".bundle-version");
        if (marker.exists() && BUNDLE_VERSION.equals(readSmallFile(marker))) {
            boolean complete = true;
            for (int i = 0; i < BUNDLE_FILES.length; i++) {
                if (!(new File(bundle, BUNDLE_FILES[i])).exists()) {
                    complete = false;
                    break;
                }
            }
            if (complete) {
                return;
            }
        }
        if (!bundle.exists() && !bundle.mkdirs()) {
            throw new IOException("无法创建资源目录");
        }
        AssetManager assets = getAssets();
        for (int i = 0; i < BUNDLE_FILES.length; i++) {
            String name = BUNDLE_FILES[i];
            InputStream in = null;
            FileOutputStream out = null;
            try {
                in = assets.open(name);
                out = new FileOutputStream(new File(bundle, name));
                byte[] buffer = new byte[65536];
                int read;
                while ((read = in.read(buffer)) > 0) {
                    out.write(buffer, 0, read);
                }
            } finally {
                if (in != null) {
                    try {
                        in.close();
                    } catch (Exception ignored) {
                    }
                }
                if (out != null) {
                    try {
                        out.close();
                    } catch (Exception ignored) {
                    }
                }
            }
        }
        writeFile(marker, BUNDLE_VERSION.getBytes(StandardCharsets.UTF_8));
    }

    private ShellResult installBundleToPhone() {
        File bundle = new File(getFilesDir(), "bundle");
        String b = bundle.getAbsolutePath();
        String command =
            "set -e\n" +
            "D=" + DIR + "\n" +
            "B='" + b + "'\n" +
            "mkdir -p \"$D\"\n" +
            "cp -f \"$B/rhodes-proxy\" \"$D/.rhodes-proxy.new\"\n" +
            "chmod 700 \"$D/.rhodes-proxy.new\"\n" +
            "mv -f \"$D/.rhodes-proxy.new\" \"$D/rhodes-proxy\"\n" +
            "for f in install-ca.sh install-hosts.sh start-proxy.sh cleanup.sh; do cp -f \"$B/$f\" \"$D/.$f.new\"; chmod 700 \"$D/.$f.new\"; mv -f \"$D/.$f.new\" \"$D/$f\"; done\n" +
            "rm -f \"$D/page.html\"\n" +
            "if [ ! -f \"$D/posts.json\" ]; then cp -f \"$B/posts.default.json\" \"$D/posts.json\"; chmod 600 \"$D/posts.json\"; fi\n";
        return runRoot(command);
    }

    private ShellResult runRoot(String command) {
        Process process = null;
        try {
            ProcessBuilder builder = new ProcessBuilder("su", "-c", command);
            builder.redirectErrorStream(true);
            process = builder.start();
            InputStream in = process.getInputStream();
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buffer = new byte[8192];
            int read;
            while ((read = in.read(buffer)) > 0) {
                out.write(buffer, 0, read);
            }
            in.close();
            int code = process.waitFor();
            return new ShellResult(code, new String(out.toByteArray(), StandardCharsets.UTF_8));
        } catch (Exception e) {
            return new ShellResult(-1, String.valueOf(e.getMessage()));
        } finally {
            if (process != null) {
                process.destroy();
            }
        }
    }

    private byte[] readRootFile(String path) {
        Process process = null;
        try {
            ProcessBuilder builder = new ProcessBuilder("su", "-c", "cat '" + path + "' 2>/dev/null");
            builder.redirectErrorStream(true);
            process = builder.start();
            InputStream in = process.getInputStream();
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buffer = new byte[65536];
            int read;
            while ((read = in.read(buffer)) > 0) {
                out.write(buffer, 0, read);
            }
            in.close();
            int code = process.waitFor();
            if (code == 0 && out.size() > 0) {
                return out.toByteArray();
            }
            return null;
        } catch (Exception e) {
            return null;
        } finally {
            if (process != null) {
                process.destroy();
            }
        }
    }

    private byte[] readFileBytes(File file) throws IOException {
        FileInputStream in = new FileInputStream(file);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        try {
            byte[] buffer = new byte[65536];
            int read;
            long total = 0;
            while ((read = in.read(buffer)) > 0) {
                total += read;
                if (total > MAX_CONFIG_BYTES) {
                    throw new IOException("文件过大");
                }
                out.write(buffer, 0, read);
            }
        } finally {
            try {
                in.close();
            } catch (Exception ignored) {
            }
        }
        return out.toByteArray();
    }

    private String readSmallFile(File file) {
        if (!file.exists()) {
            return "";
        }
        InputStream in = null;
        try {
            in = new FileInputStream(file);
            byte[] buffer = new byte[4096];
            int read = in.read(buffer);
            if (read <= 0) {
                return "";
            }
            return new String(buffer, 0, read, StandardCharsets.UTF_8).trim();
        } catch (Exception e) {
            return "";
        } finally {
            if (in != null) {
                try {
                    in.close();
                } catch (Exception ignored) {
                }
            }
        }
    }

    private void writeFile(File file, byte[] bytes) throws IOException {
        File parent = file.getParentFile();
        if (parent != null && !parent.exists() && !parent.mkdirs()) {
            throw new IOException("无法创建目录");
        }
        FileOutputStream out = new FileOutputStream(file);
        try {
            out.write(bytes);
        } finally {
            try {
                out.close();
            } catch (Exception ignored) {
            }
        }
    }

    private void copyFile(File source, File target) throws IOException {
        writeFile(target, readFileBytes(source));
    }

    private String formatSize(long bytes) {
        if (bytes < 1024L) {
            return bytes + " B";
        }
        if (bytes < 1024L * 1024L) {
            return (bytes / 1024L) + " KB";
        }
        return String.format(java.util.Locale.US, "%.2f MB", bytes / (1024.0 * 1024.0));
    }

    private String trimLog(String text) {
        if (text == null) {
            return "暂无日志";
        }
        String value = text.trim();
        if (value.length() == 0) {
            return "暂无日志";
        }
        String[] lines = value.split("\n");
        int start = Math.max(0, lines.length - 12);
        StringBuilder builder = new StringBuilder();
        for (int i = start; i < lines.length; i++) {
            if (builder.length() > 0) {
                builder.append('\n');
            }
            builder.append(lines[i]);
        }
        String result = builder.toString();
        if (result.length() > 1600) {
            result = result.substring(result.length() - 1600);
        }
        return result;
    }

    private String shortText(String text) {
        if (text == null) {
            return "";
        }
        String value = text.replace('\n', ' ').replace('\r', ' ').trim();
        if (value.length() > 180) {
            return value.substring(0, 180) + "…";
        }
        return value;
    }

    private static class ShellResult {
        final int code;
        final String output;

        ShellResult(int code, String output) {
            this.code = code;
            this.output = output == null ? "" : output;
        }
    }

    private static class Status {
        boolean rootAvailable = false;
        boolean running = false;
        String configSummary = "";
        String logText = "";
    }
}
