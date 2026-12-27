package android.content;

import android.net.Uri;

public class Intent {
    public static final String ACTION_OPEN_DOCUMENT = "android.intent.action.OPEN_DOCUMENT";
    public static final String CATEGORY_OPENABLE = "android.intent.category.OPENABLE";
    public static final int FLAG_GRANT_READ_URI_PERMISSION = 1;

    public Intent(String action) {
        throw new UnsupportedOperationException();
    }

    public Intent setType(String type) {
        throw new UnsupportedOperationException();
    }

    public Intent addCategory(String category) {
        throw new UnsupportedOperationException();
    }

    public Intent setFlags(int flags) {
        throw new UnsupportedOperationException();
    }

    public int getFlags() {
        throw new UnsupportedOperationException();
    }

    public Uri getData() {
        throw new UnsupportedOperationException();
    }
}
