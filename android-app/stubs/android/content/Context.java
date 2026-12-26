package android.content;

import android.content.res.AssetManager;
import android.content.res.Resources;
import java.io.File;

public class Context {
    public AssetManager getAssets() {
        throw new UnsupportedOperationException();
    }

    public File getFilesDir() {
        throw new UnsupportedOperationException();
    }

    public ContentResolver getContentResolver() {
        throw new UnsupportedOperationException();
    }

    public Resources getResources() {
        throw new UnsupportedOperationException();
    }
}
