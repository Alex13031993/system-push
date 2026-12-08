// SPDX-License-Identifier: Apache-2.0

package com.android.server;

import android.content.Context;

public abstract class SystemService {
    private final Context mContext;
    private String mPublishedName;
    private Object mPublishedService;

    protected SystemService(Context context) {
        mContext = context;
    }

    public abstract void onStart();

    protected final void publishBinderService(String name, Object service) {
        mPublishedName = name;
        mPublishedService = service;
    }

    protected final Context getContext() {
        return mContext;
    }

    public final String publishedNameForTest() {
        return mPublishedName;
    }

    public final Object publishedServiceForTest() {
        return mPublishedService;
    }
}
