// SPDX-License-Identifier: Apache-2.0

package android.app.push;

import android.os.RemoteException;

public interface IPushListener {
    void onMessageAvailable(String messageId) throws RemoteException;
}
