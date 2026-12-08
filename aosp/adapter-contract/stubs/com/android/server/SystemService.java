// SPDX-License-Identifier: Apache-2.0

package com.android.server;

import android.content.Context;

public abstract class SystemService {
    private final Context mContext;
    protected SystemService(Context context) { mContext = context; }
    public abstract void onStart();
    protected final Context getContext() { return mContext; }
    protected final void publishBinderService(String name, Object service) {}
}
