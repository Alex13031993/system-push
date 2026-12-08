// SPDX-License-Identifier: Apache-2.0

package android.app.push;

/** @hide */
oneway interface IPushListener {
    void onMessageAvailable(String messageId);
}
