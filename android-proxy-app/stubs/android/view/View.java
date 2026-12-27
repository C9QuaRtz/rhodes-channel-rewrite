package android.view;

import android.content.Context;
import android.graphics.drawable.Drawable;

public class View {
    public static final int VISIBLE = 0;
    public static final int INVISIBLE = 4;
    public static final int GONE = 8;

    public interface OnClickListener {
        void onClick(View v);
    }

    public View(Context context) {
    }

    public void setBackground(Drawable background) {
    }

    public void setBackgroundColor(int color) {
    }

    public void setPadding(int left, int top, int right, int bottom) {
    }

    public void setOnClickListener(OnClickListener listener) {
    }

    public void setEnabled(boolean enabled) {
    }

    public void setAlpha(float alpha) {
    }

    public void setVisibility(int visibility) {
    }

    public void setLayoutParams(ViewGroup.LayoutParams params) {
    }
}
